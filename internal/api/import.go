package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"ttgs/internal/tempo"
)

func (a *App) maxImportBytes() int64 {
	if a.MaxImportBytes > 0 {
		return a.MaxImportBytes
	}
	return 2 << 30 // 2 GiB default
}

func safeBaseName(name, fallback string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return fallback
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	if out == "" {
		return fallback
	}
	return out
}

func isSupportedImportExt(name string) bool {
	lower := strings.ToLower(name)
	for _, ext := range []string{".json", ".ndjson", ".jsonl", ".gz", ".tar", ".tgz", ".zip"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func (a *App) safeImportPath(name string) (string, error) {
	if a.ImportDir == "" {
		return "", fail(400, "local import directory is not configured")
	}
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") || name == "." || name == ".." {
		return "", fail(400, "invalid import file name")
	}
	root, err := filepath.Abs(a.ImportDir)
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(root, name)
	info, err := os.Lstat(candidate)
	if err != nil {
		return "", fail(404, "import file not found")
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return "", fail(400, "invalid import file")
	}
	return candidate, nil
}

func validateImportSpec(s *tempo.Spec) error {
	if (s.Start != 0 || s.End != 0) && (s.Start < 0 || s.End <= s.Start || s.End > s.Start+366*86400) {
		return fail(400, "invalid UTC window")
	}
	if s.PerStratum < 0 || s.MaxTraces < 0 || s.MaxTraces > 250000 {
		return fail(400, "invalid trace limit or stratum quota")
	}
	return nil
}

func (a *App) newJobID() (string, error) {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return hex.EncodeToString(b[:]), nil
}

func parseOptionalInt64(v string) (int64, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, nil
	}
	return strconv.ParseInt(v, 10, 64)
}

func parseOptionalInt(v string) (int, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, nil
	}
	return strconv.Atoi(v)
}

func (a *App) importDataset(w http.ResponseWriter, r *http.Request) (any, error) {
	r.Body = http.MaxBytesReader(w, r.Body, a.maxImportBytes())
	jobID, err := a.newJobID()
	if err != nil {
		return nil, err
	}
	jobDir := a.dir(jobID)
	staging := filepath.Join(jobDir, "staging")
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(jobDir)
		}
	}()
	if err := os.MkdirAll(staging, 0700); err != nil {
		return nil, err
	}

	q := r.URL.Query()
	spec := tempo.Spec{
		SourceType:  "import",
		ImportLabel: strings.TrimSpace(q.Get("label")),
	}
	if spec.Start, err = parseOptionalInt64(q.Get("start")); err != nil {
		return nil, fail(400, "invalid start timestamp")
	}
	if spec.End, err = parseOptionalInt64(q.Get("end")); err != nil {
		return nil, fail(400, "invalid end timestamp")
	}
	if spec.MaxTraces, err = parseOptionalInt(q.Get("maxTraces")); err != nil {
		return nil, fail(400, "invalid maxTraces")
	}
	if spec.PerStratum, err = parseOptionalInt(q.Get("perStratum")); err != nil {
		return nil, fail(400, "invalid perStratum")
	}

	mediaType, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if strings.HasPrefix(mediaType, "multipart/") {
		mr, err := r.MultipartReader()
		if err != nil {
			return nil, fail(400, err.Error())
		}
		usedNames := map[string]int{}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, fail(400, err.Error())
			}
			if part.FileName() == "" {
				rawVal, readErr := io.ReadAll(io.LimitReader(part, 4096))
				part.Close()
				if readErr != nil {
					return nil, fail(400, readErr.Error())
				}
				val := strings.TrimSpace(string(rawVal))
				switch part.FormName() {
				case "label":
					spec.ImportLabel = val
				case "start":
					if spec.Start, err = parseOptionalInt64(val); err != nil {
						return nil, fail(400, "invalid start timestamp")
					}
				case "end":
					if spec.End, err = parseOptionalInt64(val); err != nil {
						return nil, fail(400, "invalid end timestamp")
					}
				case "maxTraces":
					if spec.MaxTraces, err = parseOptionalInt(val); err != nil {
						return nil, fail(400, "invalid maxTraces")
					}
				case "perStratum":
					if spec.PerStratum, err = parseOptionalInt(val); err != nil {
						return nil, fail(400, "invalid perStratum")
					}
				}
				continue
			}
			name := safeBaseName(part.FileName(), fmt.Sprintf("trace-%d.ndjson", len(spec.ImportFiles)+1))
			if n := usedNames[name]; n > 0 {
				name = fmt.Sprintf("%d-%s", n+1, name)
			}
			usedNames[name]++
			dstPath := filepath.Join(staging, name)
			dst, err := os.Create(dstPath)
			if err != nil {
				part.Close()
				return nil, err
			}
			written, copyErr := io.Copy(dst, part)
			closeErr := dst.Close()
			part.Close()
			if copyErr != nil {
				return nil, fail(400, copyErr.Error())
			}
			if closeErr != nil {
				return nil, closeErr
			}
			if written == 0 {
				return nil, fail(400, "empty import file: "+name)
			}
			spec.ImportFiles = append(spec.ImportFiles, name)
		}
		_ = params
	} else {
		fallback := "import.ndjson"
		if strings.Contains(mediaType, "gzip") {
			fallback = "import.ndjson.gz"
		} else if strings.Contains(mediaType, "zip") {
			fallback = "import.zip"
		}
		name := safeBaseName(r.Header.Get("X-Filename"), fallback)
		dstPath := filepath.Join(staging, name)
		dst, err := os.Create(dstPath)
		if err != nil {
			return nil, err
		}
		written, copyErr := io.Copy(dst, r.Body)
		closeErr := dst.Close()
		if copyErr != nil {
			return nil, fail(400, copyErr.Error())
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if written == 0 {
			return nil, fail(400, "empty import payload")
		}
		spec.ImportFiles = append(spec.ImportFiles, name)
	}

	if len(spec.ImportFiles) == 0 {
		return nil, fail(400, "at least one trace file is required")
	}
	if err := validateImportSpec(&spec); err != nil {
		return nil, err
	}
	if spec.ImportLabel == "" {
		spec.ImportLabel = strings.Join(spec.ImportFiles, ", ")
		if len(spec.ImportLabel) > 80 {
			spec.ImportLabel = fmt.Sprintf("%d dosya (%s…)", len(spec.ImportFiles), spec.ImportFiles[0])
		}
	}

	j := Job{
		ID:      jobID,
		Kind:    "dataset",
		State:   "queued",
		Engine:  Version,
		Tenant:  a.Source.Tenant,
		Spec:    spec,
		Started: time.Now().UTC(),
	}
	if err := a.save(j); err != nil {
		return nil, err
	}
	if err := a.launch(j.ID); err != nil {
		return nil, err
	}
	cleanup = false
	return map[string]string{"id": j.ID}, nil
}

type localImportFile struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

func (a *App) listLocalImports(r *http.Request) (any, error) {
	if a.ImportDir == "" {
		return map[string]any{"enabled": false, "files": []localImportFile{}}, nil
	}
	entries, err := os.ReadDir(a.ImportDir)
	if err != nil {
		return nil, fail(500, "cannot read import directory")
	}
	files := []localImportFile{}
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !isSupportedImportExt(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		files = append(files, localImportFile{
			Name:    entry.Name(),
			Size:    info.Size(),
			ModTime: info.ModTime().UTC(),
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return map[string]any{"enabled": true, "files": files}, nil
}

func (a *App) startLocalImport(r *http.Request) (any, error) {
	var p struct {
		Files      []string
		Label      string
		Start, End int64
		MaxTraces  int
		PerStratum int
	}
	if err := decode(r, &p); err != nil {
		return nil, err
	}
	if len(p.Files) == 0 {
		return nil, fail(400, "at least one file is required")
	}
	for _, name := range p.Files {
		if _, err := a.safeImportPath(name); err != nil {
			return nil, err
		}
	}
	spec := tempo.Spec{
		Start:       p.Start,
		End:         p.End,
		MaxTraces:   p.MaxTraces,
		PerStratum:  p.PerStratum,
		SourceType:  "import",
		ImportLabel: strings.TrimSpace(p.Label),
		ImportFiles: p.Files,
		LocalImport: true,
	}
	if err := validateImportSpec(&spec); err != nil {
		return nil, err
	}
	if spec.ImportLabel == "" {
		spec.ImportLabel = strings.Join(p.Files, ", ")
	}
	id, err := a.Start(Job{Kind: "dataset", Spec: spec})
	return map[string]string{"id": id}, err
}
