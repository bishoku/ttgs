package api

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"time"
	"ttgs/internal/engine"
	"ttgs/internal/store"
	"ttgs/internal/tempo"
)

// BenchmarkTopology builds a reproducible isolated dataset for API and browser measurements.
func BenchmarkTopology(dir string) error {
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	a := New(dir, "", &tempo.Source{}, 1)
	p := a.dir(id)
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		return fmt.Errorf("benchmark directory already exists")
	}
	node := func(n int) string { return fmt.Sprintf("bench/team-%02d/service-%04d", n%24, n) }
	seen := map[[2]int]bool{}
	edges := []engine.Edge{}
	add := func(i, j int) {
		key := [2]int{i, j}
		if i == j || seen[key] {
			return
		}
		seen[key] = true
		edges = append(edges, engine.Edge{Source: node(i), Target: node(j), Type: "rpc", Count: int64(1 + (i+j)%87), Traces: 1, DurationNS: 1000000})
	}
	for j := 1; j < 2000; j++ {
		add(0, j)
	}
	for k := 1; len(edges) < 50000; k++ {
		for i := 1; i < 2000 && len(edges) < 50000; i++ {
			add(i, (i+k*71)%2000)
		}
	}
	if e := writeNeighbors(p, edges); e != nil {
		return e
	}
	if e := store.Write(filepath.Join(p, "index.json"), Index{Edges: edges, Endpoints: map[string]map[string]int{}}); e != nil {
		return e
	}
	if e := a.save(Job{ID: id, Kind: "dataset", State: "complete", Engine: Version, Started: time.Now()}); e != nil {
		return e
	}
	h := a.Handler()
	for _, route := range []string{"index", "neighbors?service=" + node(0)} {
		samples := []time.Duration{}
		for i := 0; i < 101; i++ {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/api/jobs/"+id+"/"+route, nil)
			start := time.Now()
			h.ServeHTTP(w, r)
			elapsed := time.Since(start)
			if w.Code != 200 {
				return fmt.Errorf("HTTP %d", w.Code)
			}
			if i > 0 {
				samples = append(samples, elapsed)
			}
		}
		sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
		fmt.Printf("%s n=100 P95=%v\n", route, samples[94])
	}
	return nil
}
