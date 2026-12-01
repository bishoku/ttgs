package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ttgs/internal/engine"
	"ttgs/internal/store"
)

// Snapshots from earlier releases are immutable. Their on-demand encoding
// must match the new sidecar without creating files on a read request.
func TestCompactIndexPublication(t *testing.T) {
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	app := New(t.TempDir(), "", nil, 1)
	dir := app.dir(id)
	index := Index{
		Examples: map[string]string{"endpoint": "trace"},
		Edges: []engine.Edge{
			{Source: "app", Target: "db", Type: "db", Count: 3, Errors: 1, Traces: 2, DurationNS: 1<<54 + 1, DurationBuckets: [9]int64{2, 1}},
			{Source: "db", Target: "app", Type: "rpc", Count: 3, Traces: 1, DurationNS: 19, DurationBuckets: [9]int64{2, 1}},
		},
	}
	if err := writeIndex(dir, index); err != nil {
		t.Fatal(err)
	}
	encoded := compact(&index).Edges
	for i, edge := range index.Edges {
		got := engine.Edge{
			Source: encoded.Strings[encoded.Source[i]],
			Target: encoded.Strings[encoded.Target[i]],
			Type:   encoded.Strings[encoded.Type[i]],
			Count:  encoded.Count[i], Errors: encoded.Errors[i], Traces: encoded.Traces[i],
			DurationNS: encoded.DurationNS[i], DurationBuckets: encoded.Buckets[encoded.DurationBuckets[i]],
		}
		if got != edge {
			t.Fatalf("edge %d: got %+v, want %+v", i, got, edge)
		}
	}
	if len(encoded.Buckets) != 1 || len(encoded.Strings) != 3 {
		t.Fatal("expected shared dictionary entries")
	}
	if err := app.save(Job{ID: id, Kind: "dataset", State: "running"}); err != nil {
		t.Fatal(err)
	}
	handler := app.Handler()
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/jobs/"+id+"/index?format=compact-v1", nil))
		return w
	}
	if w := get(); w.Code != 404 {
		t.Fatalf("unfinished job: HTTP %d", w.Code)
	}
	if err := app.save(Job{ID: id, Kind: "dataset", State: "complete"}); err != nil {
		t.Fatal(err)
	}
	current := get()
	if current.Code != 200 {
		t.Fatal(current.Code)
	}
	path := filepath.Join(dir, compactIndexFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	legacy := get()
	if legacy.Code != 200 || legacy.Body.String() != current.Body.String() {
		t.Fatal("legacy response differs from sidecar")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("read modified snapshot")
	}
	var canonical Index
	if err := store.Read(filepath.Join(dir, "index.json"), &canonical); err != nil || !reflect.DeepEqual(canonical, index) {
		t.Fatal("canonical index mismatch", err)
	}
}

func TestNumericColumnJSON(t *testing.T) {
	for _, tc := range []struct {
		values numericColumn[int64]
		want   string
	}{
		{nil, "[]"},
		{numericColumn[int64]{0, 0}, "0"},
		{numericColumn[int64]{1<<54 + 1, 1<<54 + 1}, "18014398509481985"},
		{numericColumn[int64]{3, 2}, "[3,2]"},
	} {
		got, err := json.Marshal(tc.values)
		if err != nil || string(got) != tc.want {
			t.Fatalf("marshal %v: got %s, want %s (error %v)", tc.values, got, tc.want, err)
		}
	}
}
