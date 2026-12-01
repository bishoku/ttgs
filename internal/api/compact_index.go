package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"ttgs/internal/store"
)

// The compact representation changes only Edges. Each column uses the same
// order as the canonical edge slice. IDs index the accompanying dictionaries.
type numericColumn[T ~int | ~int64] []T

// A uniform column needs just one JSON number; Length records its row count.
func (column numericColumn[T]) MarshalJSON() ([]byte, error) {
	if len(column) == 0 {
		return []byte("[]"), nil
	}
	for _, value := range column[1:] {
		if value != column[0] {
			return json.Marshal([]T(column))
		}
	}
	return json.Marshal(column[0])
}

type edgeColumns struct {
	Length                                int
	Strings                               []string
	Buckets                               [][9]int64
	Source, Target, Type, DurationBuckets numericColumn[int]
	Count, Errors, Traces, DurationNS     numericColumn[int64]
}

type compactIndex struct {
	*Index
	Edges *edgeColumns
}

func intern[T comparable](ids map[T]int, values *[]T, value T) int {
	if id, ok := ids[value]; ok {
		return id
	}
	id := len(*values)
	ids[value] = id
	*values = append(*values, value)
	return id
}

func compact(index *Index) compactIndex {
	out := compactIndex{Index: index}
	if index.Edges == nil {
		return out
	}
	c := &edgeColumns{Length: len(index.Edges)}
	strings := make(map[string]int)
	buckets := make(map[[9]int64]int)
	for _, edge := range index.Edges {
		c.Source = append(c.Source, intern(strings, &c.Strings, edge.Source))
		c.Target = append(c.Target, intern(strings, &c.Strings, edge.Target))
		c.Type = append(c.Type, intern(strings, &c.Strings, edge.Type))
		c.DurationBuckets = append(c.DurationBuckets, intern(buckets, &c.Buckets, edge.DurationBuckets))
		c.Count = append(c.Count, edge.Count)
		c.Errors = append(c.Errors, edge.Errors)
		c.Traces = append(c.Traces, edge.Traces)
		c.DurationNS = append(c.DurationNS, edge.DurationNS)
	}
	out.Edges = c
	return out
}

const compactIndexFile = "index-compact-v1.json"

func writeIndex(dir string, index Index) error {
	if err := store.Write(filepath.Join(dir, compactIndexFile), compact(&index)); err != nil {
		return err
	}
	return store.Write(filepath.Join(dir, "index.json"), index)
}

func serveCompactIndex(w http.ResponseWriter, r *http.Request, dir string) {
	file, err := os.Open(filepath.Join(dir, compactIndexFile))
	if errors.Is(err, os.ErrNotExist) {
		// Older completed snapshots have only the canonical index.
		var index Index
		if err = store.Read(filepath.Join(dir, "index.json"), &index); err == nil {
			json.NewEncoder(w).Encode(compact(&index))
			return
		}
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "index unavailable", http.StatusInternalServerError)
		}
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		http.Error(w, "index unavailable", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, compactIndexFile, info.ModTime(), file)
}
