package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"bytes"
	"ttgs/internal/engine"
	"ttgs/internal/store"
	"ttgs/internal/tempo"
)

type apiError struct {
	status  int
	message string
}

func (e apiError) Error() string          { return e.message }
func fail(code int, message string) error { return apiError{code, message} }

type endpoint func(*http.Request) (any, error)

func respond(code int, h endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := h(r)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			var e apiError
			status := 500
			msg := "internal error"
			if errors.As(err, &e) {
				status = e.status
				msg = e.message
			} else if errors.Is(err, os.ErrNotExist) {
				status = 404
				msg = "not found"
			}
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"error": msg})
			return
		}
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
}
func decode(r *http.Request, v any) error {
	d := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fail(400, err.Error())
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return fail(400, "invalid trailing JSON")
	}
	return nil
}
func (a *App) complete(id, kind string) (Job, error) {
	j, e := a.load(id)
	if e != nil {
		return j, e
	}
	if j.State != "complete" || (kind != "" && j.Kind != kind) {
		return j, fail(409, "job is not ready")
	}
	return j, nil
}
func (a *App) startDataset(r *http.Request) (any, error) {
	var s tempo.Spec
	if e := decode(r, &s); e != nil {
		return nil, e
	}
	if s.Limit == 0 {
		s.Limit = 1000
	}
	if s.Start < 0 || s.End > s.Start+366*86400 || s.End <= s.Start || s.Limit < 1 || s.Limit > 10000 || s.PerStratum < 0 || s.MaxTraces < 0 || s.MaxTraces > 250000 {
		return nil, fail(400, "invalid UTC window or trace limit")
	}
	id, e := a.Start(Job{Kind: "dataset", Spec: s})
	return map[string]string{"id": id}, e
}
func (a *App) rebuildDataset(r *http.Request) (any, error) {
	src, e := a.complete(r.PathValue("id"), "dataset")
	if e != nil {
		return nil, e
	}
	var body struct {
		Label      string
		PerStratum *int
		MaxTraces  *int
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if err != nil {
			return nil, fail(400, err.Error())
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			r.Body = io.NopCloser(bytes.NewReader(raw))
			if err := decode(r, &body); err != nil {
				return nil, err
			}
		}
	}
	spec := src.Spec
	spec.SourceType = "rebuild"
	spec.SourceDataset = src.ID
	spec.ImportFiles = nil
	spec.LocalImport = false
	label := strings.TrimSpace(body.Label)
	if label == "" {
		base := strings.TrimSpace(src.Spec.ImportLabel)
		if base == "" {
			if src.Spec.SourceType == "import" {
				base = "İçe Aktarım " + src.ID[:8]
			} else {
				base = "Tempo " + src.ID[:8]
			}
		}
		label = base + " · " + Version
	}
	spec.ImportLabel = label
	if body.PerStratum != nil {
		if *body.PerStratum < 0 || *body.PerStratum > 10000 {
			return nil, fail(400, "invalid PerStratum")
		}
		spec.PerStratum = *body.PerStratum
	}
	if body.MaxTraces != nil {
		if *body.MaxTraces < 0 || *body.MaxTraces > 250000 {
			return nil, fail(400, "invalid MaxTraces")
		}
		spec.MaxTraces = *body.MaxTraces
	}
	id, e := a.Start(Job{Kind: "dataset", Spec: spec})
	if e != nil {
		return nil, e
	}
	return map[string]string{"id": id}, nil
}

func (a *App) deleteJob(r *http.Request) (any, error) {
	deleted, err := a.Delete(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted": deleted}, nil
}

func (a *App) startRun(r *http.Request) (any, error) {
	var p struct {
		Dataset  string
		Scenario engine.Scenario
	}
	if e := decode(r, &p); e != nil {
		return nil, e
	}
	if _, e := a.complete(p.Dataset, "dataset"); e != nil {
		return nil, e
	}
	var x Index
	if e := store.Read(filepath.Join(a.dir(p.Dataset), "index.json"), &x); e != nil {
		return nil, e
	}
	if _, e := engine.CompileRules(p.Scenario, x.Edges, x.Nodes...); e != nil {
		return nil, fail(400, e.Error())
	}
	id, e := a.Start(Job{Kind: "run", Dataset: p.Dataset, Scenario: p.Scenario})
	return map[string]string{"id": id}, e
}
func (a *App) trace(r *http.Request) (any, error) {
	j, e := a.complete(r.PathValue("id"), "")
	if e != nil {
		return nil, e
	}
	id := r.PathValue("trace")
	if !ident.MatchString(id) {
		return nil, os.ErrNotExist
	}
	ds := j.ID
	if j.Kind == "run" {
		ds = j.Dataset
	}
	var x Artifact
	if e = store.Read(filepath.Join(a.dir(ds), "compiled", id+".json.gz"), &x); e != nil {
		return nil, e
	}
	if j.Kind == "run" {
		x.refreshResponseModel(j.Engine)
	}
	// Older artifacts contain timestamps but no diagnostic. Keep the
	// published result and use the current compiler only to recover evidence.
	out := map[string]any{}
	if x.DAG.Reason == "clock-boundary" && x.DAG.ClockBoundary == nil {
		current := engine.Compile(x.Record)
		x.DAG.ClockBoundary = current.ClockBoundary
		if current.Reason == "" {
			out["clockBoundaryResolved"] = true
		}
	}
	out["trace"] = x
	var outcome *engine.Outcome
	if x.DAG.Reason == "" {
		var idx Index
		if e = store.Read(filepath.Join(a.dir(ds), "index.json"), &idx); e != nil {
			return nil, e
		}
		rules, e := engine.CompileRules(j.Scenario, idx.Edges, idx.Nodes...)
		if e != nil {
			return nil, e
		}
		if reason := x.DAG.ScenarioReasonWithMode(x.Record, rules, j.Scenario.StrictAsync, j.Scenario.BestEffort); reason != "" {
			out["scenarioReason"] = reason
		} else {
			o := engine.Simulate(x.Record, x.DAG, rules)
			outcome = &o
			out["outcome"] = o
			out["pathImpact"] = engine.ExplainPathImpact(x.DAG, o)
		}
	}
	out["contexts"] = engine.Contexts(x.Record, x.DAG, outcome)
	return out, nil
}
func (a *App) compare(r *http.Request) (any, error) {
	var reports [2]Report
	for i, k := range []string{"a", "b"} {
		j, e := a.complete(r.URL.Query().Get(k), "run")
		if e != nil {
			return nil, e
		}
		if e = store.Read(filepath.Join(a.dir(j.ID), "summary.json"), &reports[i]); e != nil {
			return nil, e
		}
	}
	x, y := reports[0], reports[1]
	if x.Dataset != y.Dataset || x.ManifestHash != y.ManifestHash || x.Engine != y.Engine || x.Scope != y.Scope {
		return nil, fail(409, "incompatible dataset, cohort or engine")
	}
	return reports, nil
}
func (a *App) events(w http.ResponseWriter, r *http.Request) {
	f, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "stream unavailable", 500)
		return
	}
	for {
		j, e := a.load(r.PathValue("id"))
		if e != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		b, _ := json.Marshal(j)
		fmt.Fprintf(w, "data: %s\n\n", b)
		f.Flush()
		if j.State != "running" && j.State != "queued" {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Second):
		}
	}
}
func (a *App) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	m.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		fmt.Fprintf(w, "ttgs_heap_bytes %d\nttgs_tempo_requests_total %d\nttgs_tempo_retries_total %d\nttgs_tempo_errors_total %d\nttgs_tempo_request_seconds_sum %g\n", memory.Alloc, a.Source.Requests.Load(), a.Source.Retries.Load(), a.Source.Errors.Load(), float64(a.Source.LatencyNS.Load())/1e9)
		counts := map[string]int{}
		for _, j := range a.List() {
			counts[j.State]++
		}
		for k, n := range counts {
			fmt.Fprintf(w, "ttgs_jobs{state=%q} %d\n", k, n)
		}
	})
	m.HandleFunc("GET /api/config", respond(200, func(r *http.Request) (any, error) {
		return map[string]string{"source": a.Source.URL, "tenant": a.Source.Tenant, "engine": Version}, nil
	}))
	m.HandleFunc("GET /api/connection", respond(200, func(r *http.Request) (any, error) {
		now := time.Now().Unix()
		_, e := a.Source.Discover(r.Context(), tempo.Spec{Start: now - 2, End: now, Limit: 1})
		if e != nil {
			return nil, fail(502, e.Error())
		}
		return map[string]bool{"connected": true}, nil
	}))
	m.HandleFunc("POST /api/datasets", respond(202, a.startDataset))
	m.HandleFunc("POST /api/datasets/import", func(w http.ResponseWriter, r *http.Request) {
		respond(202, func(req *http.Request) (any, error) {
			return a.importDataset(w, req)
		})(w, r)
	})
	m.HandleFunc("GET /api/imports", respond(200, a.listLocalImports))
	m.HandleFunc("POST /api/datasets/import-local", respond(202, a.startLocalImport))
	m.HandleFunc("POST /api/runs", respond(202, a.startRun))
	m.HandleFunc("GET /api/jobs", respond(200, func(r *http.Request) (any, error) { return a.List(), nil }))
	m.HandleFunc("GET /api/jobs/{id}", respond(200, func(r *http.Request) (any, error) { return a.load(r.PathValue("id")) }))
	m.HandleFunc("DELETE /api/jobs/{id}", respond(200, a.deleteJob))
	m.HandleFunc("POST /api/jobs/{id}/rebuild", respond(202, a.rebuildDataset))
	m.HandleFunc("GET /api/jobs/{id}/events", a.events)
	m.HandleFunc("POST /api/jobs/{id}/cancel", respond(202, func(r *http.Request) (any, error) {
		if !a.cancel(r.PathValue("id")) {
			return nil, fail(409, "job inactive")
		}
		return true, nil
	}))
	m.HandleFunc("POST /api/jobs/{id}/resume", respond(202, func(r *http.Request) (any, error) {
		if e := a.launch(r.PathValue("id")); e != nil {
			return nil, fail(409, e.Error())
		}
		return true, nil
	}))
	for route, file := range map[string]string{"index": "index.json", "manifest": "manifest.json", "report": "summary.json"} {
		m.HandleFunc("GET /api/jobs/{id}/"+route, func(w http.ResponseWriter, r *http.Request) {
			kind := "dataset"
			if route == "report" {
				kind = "run"
			}
			j, e := a.complete(r.PathValue("id"), kind)
			if e != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if route == "index" && r.URL.Query().Get("format") == "compact-v1" {
				serveCompactIndex(w, r, a.dir(j.ID))
				return
			}
			http.ServeFile(w, r, filepath.Join(a.dir(j.ID), file))
		})
	}
	m.HandleFunc("GET /api/jobs/{id}/neighbors", respond(200, func(r *http.Request) (any, error) {
		j, e := a.complete(r.PathValue("id"), "dataset")
		if e != nil {
			return nil, e
		}
		key := r.URL.Query().Get("service")
		var rows []engine.Edge
		e = store.Read(filepath.Join(a.dir(j.ID), "neighbors", nodeKey(key)+".json.gz"), &rows)
		if e != nil {
			return nil, e
		}
		return map[string]any{"edges": rows[:min(100, len(rows))], "hidden": max(0, len(rows)-100)}, nil
	}))
	m.HandleFunc("GET /api/jobs/{id}/trace/{trace}", respond(200, a.trace))
	m.HandleFunc("POST /api/jobs/{id}/colocation", respond(200, a.colocation))
	m.HandleFunc("GET /api/compare", respond(200, a.compare))
	m.Handle("/", http.FileServer(http.Dir(a.UI)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if t := r.Header.Get("X-Scope-OrgID"); t != "" && t != a.Source.Tenant {
			http.Error(w, "tenant mismatch", 403)
			return
		}
		if r.Method == "POST" {
			o := r.Header.Get("Origin")
			u, e := url.Parse(o)
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || o != "" && (e != nil || u.Host != r.Host) {
				http.Error(w, "origin mismatch", 403)
				return
			}
		}
		m.ServeHTTP(w, r)
	})
}
func writeNeighbors(dir string, edges []engine.Edge) error {
	adj := map[string][]engine.Edge{}
	for _, e := range edges {
		adj[e.Source] = append(adj[e.Source], e)
		if e.Target != e.Source {
			adj[e.Target] = append(adj[e.Target], e)
		}
	}
	for k, v := range adj {
		sort.SliceStable(v, func(i, j int) bool { return v[i].Count > v[j].Count })
		if e := store.Write(filepath.Join(dir, "neighbors", nodeKey(k)+".json.gz"), v); e != nil {
			return e
		}
	}
	return nil
}
