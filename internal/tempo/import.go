package tempo

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"ttgs/internal/model"
	"ttgs/internal/store"
)

const importShardCount = 64

type shardRecord struct {
	TraceID string      `json:"t"`
	Batch   model.Batch `json:"b"`
}

type jaegerTag struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type jaegerRef struct {
	RefType string `json:"refType"`
	TraceID string `json:"traceID"`
	SpanID  string `json:"spanID"`
}

type jaegerSpan struct {
	TraceID       string      `json:"traceID"`
	SpanID        string      `json:"spanID"`
	OperationName string      `json:"operationName"`
	References    []jaegerRef `json:"references"`
	StartTime     int64       `json:"startTime"`
	Duration      int64       `json:"duration"`
	Tags          []jaegerTag `json:"tags"`
	ProcessID     string      `json:"processID"`
}

type jaegerProcess struct {
	ServiceName string      `json:"serviceName"`
	Tags        []jaegerTag `json:"tags"`
}

type jaegerTrace struct {
	TraceID   string                   `json:"traceID"`
	Spans     []jaegerSpan             `json:"spans"`
	Processes map[string]jaegerProcess `json:"processes"`
}

func jaegerKind(tags []jaegerTag) string {
	for _, t := range tags {
		if t.Key == "span.kind" {
			switch strings.ToLower(fmt.Sprint(t.Value)) {
			case "client":
				return "SPAN_KIND_CLIENT"
			case "server":
				return "SPAN_KIND_SERVER"
			case "producer":
				return "SPAN_KIND_PRODUCER"
			case "consumer":
				return "SPAN_KIND_CONSUMER"
			case "internal":
				return "SPAN_KIND_INTERNAL"
			}
		}
	}
	return "SPAN_KIND_INTERNAL"
}

func convertJaegerTrace(jt jaegerTrace) model.Trace {
	byProcess := map[string][]model.WireSpan{}
	for _, s := range jt.Spans {
		tid := s.TraceID
		if tid == "" {
			tid = jt.TraceID
		}
		w := model.WireSpan{
			Trace: tid,
			ID:    s.SpanID,
			Name:  s.OperationName,
			Kind:  jaegerKind(s.Tags),
			Start: s.StartTime * 1000,
			End:   (s.StartTime + s.Duration) * 1000,
		}
		for _, ref := range s.References {
			switch ref.RefType {
			case "CHILD_OF":
				if w.Parent == "" && (ref.TraceID == "" || ref.TraceID == tid) {
					w.Parent = ref.SpanID
				}
			case "FOLLOWS_FROM":
				rt := ref.TraceID
				if rt == "" {
					rt = tid
				}
				w.Links = append(w.Links, struct {
					Trace string `json:"traceId"`
					Span  string `json:"spanId"`
				}{Trace: rt, Span: ref.SpanID})
			}
		}
		for _, t := range s.Tags {
			if t.Key == "error" && (t.Value == true || strings.EqualFold(fmt.Sprint(t.Value), "true")) {
				w.Status.Code = "STATUS_CODE_ERROR"
			} else if t.Key == "otel.status_code" && strings.EqualFold(fmt.Sprint(t.Value), "ERROR") {
				w.Status.Code = "STATUS_CODE_ERROR"
			}
			w.Attributes = append(w.Attributes, model.A(t.Key, fmt.Sprint(t.Value)))
		}
		byProcess[s.ProcessID] = append(byProcess[s.ProcessID], w)
	}
	var out model.Trace
	for pid, spans := range byProcess {
		p := jt.Processes[pid]
		attrs := []model.Attr{}
		if p.ServiceName != "" {
			attrs = append(attrs, model.A("service.name", p.ServiceName))
		}
		for _, t := range p.Tags {
			attrs = append(attrs, model.A(t.Key, fmt.Sprint(t.Value)))
		}
		out.Batches = append(out.Batches, model.Batch{
			Resource: model.Resource{Attributes: attrs},
			Scopes:   []model.Scope{{Spans: spans}},
		})
	}
	return out
}

type shardWriter struct {
	dir     string
	files   [importShardCount]*os.File
	writers [importShardCount]*bufio.Writer
}

func newShardWriter(dir string) (*shardWriter, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	sw := &shardWriter{dir: dir}
	for i := 0; i < importShardCount; i++ {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("shard-%02d.ndjson", i)))
		if err != nil {
			sw.Close()
			return nil, err
		}
		sw.files[i] = f
		sw.writers[i] = bufio.NewWriterSize(f, 64*1024)
	}
	return sw, nil
}

func (sw *shardWriter) writeTrace(t model.Trace) (int, error) {
	spans := 0
	for bi := range t.Batches {
		b := t.Batches[bi]
		CleanResourceAttributes(&b.Resource)
		b.Scopes = append(b.Scopes, b.Old...)
		b.Old = nil
		grouped := map[string][]model.WireSpan{}
		for _, sc := range b.Scopes {
			for _, w := range sc.Spans {
				if err := SanitizeSpan(&w, ""); err != nil {
					continue
				}
				grouped[w.Trace] = append(grouped[w.Trace], w)
				spans++
			}
		}
		for tid, group := range grouped {
			rawBytes, err := hex.DecodeString(tid[:2])
			if err != nil || len(rawBytes) == 0 {
				continue
			}
			shard := int(rawBytes[0]) % importShardCount
			rec := shardRecord{
				TraceID: tid,
				Batch: model.Batch{
					Resource: b.Resource,
					Scopes:   []model.Scope{{Spans: group}},
				},
			}
			line, err := json.Marshal(rec)
			if err != nil {
				return spans, err
			}
			if _, err := sw.writers[shard].Write(append(line, '\n')); err != nil {
				return spans, err
			}
		}
	}
	return spans, nil
}

func (sw *shardWriter) Close() error {
	var first error
	for i := 0; i < importShardCount; i++ {
		if sw.writers[i] != nil {
			if err := sw.writers[i].Flush(); err != nil && first == nil {
				first = err
			}
		}
		if sw.files[i] != nil {
			if err := sw.files[i].Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

func decodeTraceElement(raw json.RawMessage, sw *shardWriter) (int, error) {
	var env struct {
		ResourceSpans []model.Batch   `json:"resourceSpans"`
		Batches       []model.Batch   `json:"batches"`
		Trace         json.RawMessage `json:"trace"`
		Data          []jaegerTrace   `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, err
	}
	total := 0
	if len(env.Trace) > 0 {
		var t model.Trace
		if err := json.Unmarshal(env.Trace, &t); err != nil {
			return 0, err
		}
		return sw.writeTrace(t)
	}
	if len(env.ResourceSpans) > 0 || len(env.Batches) > 0 {
		batches := env.ResourceSpans
		if len(batches) == 0 {
			batches = env.Batches
		}
		return sw.writeTrace(model.Trace{Batches: batches})
	}
	for _, jt := range env.Data {
		n, err := sw.writeTrace(convertJaegerTrace(jt))
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func ingestJSONStream(ctx context.Context, r io.Reader, sw *shardWriter) error {
	br := bufio.NewReaderSize(r, 256*1024)
	// Peek past whitespace and optional UTF-8 BOM to detect JSON array vs NDJSON/single object.
	for {
		b, err := br.Peek(1)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if b[0] == ' ' || b[0] == '\t' || b[0] == '\r' || b[0] == '\n' {
			_, _ = br.ReadByte()
			continue
		}
		if b[0] == 0xEF {
			bom, _ := br.Peek(3)
			if len(bom) == 3 && bom[0] == 0xEF && bom[1] == 0xBB && bom[2] == 0xBF {
				_, _ = br.Discard(3)
				continue
			}
		}
		break
	}
	dec := json.NewDecoder(br)
	first, _ := br.Peek(1)
	if len(first) == 1 && first[0] == '[' {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := tok.(json.Delim); !ok || d != '[' {
			return fmt.Errorf("expected JSON array")
		}
		for dec.More() {
			if err := ctx.Err(); err != nil {
				return err
			}
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return err
			}
			if _, err := decodeTraceElement(raw, sw); err != nil {
				return err
			}
		}
		_, _ = dec.Token()
		return nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var raw json.RawMessage
		err := dec.Decode(&raw)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := decodeTraceElement(raw, sw); err != nil {
			return err
		}
	}
}

func ingestReader(ctx context.Context, name string, r io.Reader, sw *shardWriter) error {
	lower := strings.ToLower(name)
	br := bufio.NewReaderSize(r, 64*1024)
	hdr, _ := br.Peek(4)
	isGzip := len(hdr) >= 2 && hdr[0] == 0x1f && hdr[1] == 0x8b
	if isGzip {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		defer gz.Close()
		if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
			return ingestTar(ctx, gz, sw)
		}
		return ingestJSONStream(ctx, gz, sw)
	}
	if strings.HasSuffix(lower, ".tar") {
		return ingestTar(ctx, br, sw)
	}
	return ingestJSONStream(ctx, br, sw)
}

func ingestTar(ctx context.Context, r io.Reader, sw *shardWriter) error {
	tr := tar.NewReader(r)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if strings.HasPrefix(base, ".") || strings.HasPrefix(hdr.Name, "__MACOSX/") {
			continue
		}
		if err := ingestReader(ctx, hdr.Name, tr, sw); err != nil {
			return fmt.Errorf("%s: %w", hdr.Name, err)
		}
	}
}

func ingestFile(ctx context.Context, path string, sw *shardWriter) error {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".zip") {
		zr, err := zip.OpenReader(path)
		if err != nil {
			return err
		}
		defer zr.Close()
		for _, f := range zr.File {
			if err := ctx.Err(); err != nil {
				return err
			}
			if f.FileInfo().IsDir() {
				continue
			}
			base := filepath.Base(f.Name)
			if strings.HasPrefix(base, ".") || strings.HasPrefix(f.Name, "__MACOSX/") {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return err
			}
			err = ingestReader(ctx, f.Name, rc, sw)
			rc.Close()
			if err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
		}
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := ingestReader(ctx, path, f, sw); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

// ImportSnapshot ingests one or more OTLP/Tempo/Jaeger JSON/NDJSON/archive files into dir,
// merging fragmented resourceSpans by traceId across 64 disk shards before producing the canonical manifest.
func ImportSnapshot(ctx context.Context, dir string, paths []string, tenant string, p Spec, progress func(int, int)) (Manifest, error) {
	m := Manifest{Version: "1", Source: "import", Tenant: tenant, Spec: p}
	manifestPath := filepath.Join(dir, "manifest.json")
	if err := store.Read(manifestPath, &m); err == nil && len(m.Entries) > 0 {
		return m, nil
	}
	if len(paths) == 0 {
		return m, fmt.Errorf("no import files provided")
	}
	shardDir := filepath.Join(dir, "import-shards")
	_ = os.RemoveAll(shardDir)
	sw, err := newShardWriter(shardDir)
	if err != nil {
		return m, err
	}
	defer func() { _ = os.RemoveAll(shardDir) }()

	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			_ = sw.Close()
			return m, err
		}
		if progress != nil {
			progress(i, len(paths)+importShardCount)
		}
		if err := ingestFile(ctx, path, sw); err != nil {
			_ = sw.Close()
			return m, err
		}
	}
	if err := sw.Close(); err != nil {
		return m, err
	}

	var entries []Entry
	var okIndices []int
	var minStartNS, maxStartNS int64
	hasBounds := false

	for shard := 0; shard < importShardCount; shard++ {
		if err := ctx.Err(); err != nil {
			return m, err
		}
		if progress != nil {
			progress(len(paths)+shard, len(paths)+importShardCount)
		}
		f, err := os.Open(filepath.Join(shardDir, fmt.Sprintf("shard-%02d.ndjson", shard)))
		if err != nil {
			return m, err
		}
		grouped := map[string][]model.Batch{}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
		for sc.Scan() {
			var rec shardRecord
			if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
				f.Close()
				return m, err
			}
			grouped[rec.TraceID] = append(grouped[rec.TraceID], rec.Batch)
		}
		if err := sc.Err(); err != nil {
			f.Close()
			return m, err
		}
		f.Close()

		ids := make([]string, 0, len(grouped))
		for tid := range grouped {
			ids = append(ids, tid)
		}
		sortIDs(ids)

		for _, tid := range ids {
			t := model.Trace{Batches: grouped[tid]}
			hasRoot, inWindow, rootStart := false, false, int64(0)
			var traceMinNS int64
			hasSpan := false
			for _, b := range t.Batches {
				for _, scope := range b.Scopes {
					for _, span := range scope.Spans {
						if !hasSpan || span.Start < traceMinNS {
							traceMinNS = span.Start
							hasSpan = true
						}
						if span.Parent == "" {
							hasRoot = true
							rootStart = span.Start
							if (p.Start == 0 && p.End == 0) || (span.Start/1e9 >= p.Start && span.Start/1e9 < p.End) {
								inWindow = true
							}
						}
					}
				}
			}
			if !hasSpan {
				continue
			}
			if !hasRoot {
				rootStart = traceMinNS
				if (p.Start == 0 && p.End == 0) || (traceMinNS/1e9 >= p.Start && traceMinNS/1e9 < p.End) {
					inWindow = true
				}
			}
			if !hasBounds || rootStart < minStartNS {
				minStartNS = rootStart
			}
			if !hasBounds || rootStart > maxStartNS {
				maxStartNS = rootStart
			}
			hasBounds = true

			e := Entry{ID: tid, State: "ok"}
			if (p.Start != 0 || p.End != 0) && !inWindow {
				e.State = "out-of-range"
			}
			if e.State == "ok" {
				tracePath := filepath.Join(dir, "traces", tid+".json.gz")
				if err := store.Write(tracePath, &t); err != nil {
					return m, err
				}
				e.SHA256, err = store.Sum(tracePath)
				if err != nil {
					return m, err
				}
				okIndices = append(okIndices, len(entries))
			}
			if err := store.Write(filepath.Join(dir, "checkpoint", tid+".json"), e); err != nil {
				return m, err
			}
			entries = append(entries, e)
		}
	}

	if len(entries) == 0 {
		return m, fmt.Errorf("no valid traces found in import payload")
	}

	if p.MaxTraces > 0 && len(okIndices) > p.MaxTraces {
		type candidate struct {
			idx  int
			hash [sha256.Size]byte
		}
		ranked := make([]candidate, len(okIndices))
		for i, idx := range okIndices {
			ranked[i] = candidate{idx: idx, hash: sha256.Sum256([]byte(entries[idx].ID))}
		}
		slices.SortFunc(ranked, func(a, b candidate) int { return bytes.Compare(a.hash[:], b.hash[:]) })
		keep := map[int]bool{}
		for _, c := range ranked[:p.MaxTraces] {
			keep[c.idx] = true
		}
		var trimmed []Entry
		for i, e := range entries {
			if e.State == "ok" && !keep[i] {
				m.SkippedByLimit++
				_ = os.Remove(filepath.Join(dir, "traces", e.ID+".json.gz"))
				_ = os.Remove(filepath.Join(dir, "checkpoint", e.ID+".json"))
				continue
			}
			trimmed = append(trimmed, e)
		}
		entries = trimmed
	}

	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	if p.Start == 0 && p.End == 0 && hasBounds {
		m.Spec.Start = minStartNS / 1e9
		m.Spec.End = maxStartNS/1e9 + 1
	}
	m.Entries = entries
	if progress != nil {
		progress(len(paths)+importShardCount, len(paths)+importShardCount)
	}
	return m, store.Write(manifestPath, m)
}
