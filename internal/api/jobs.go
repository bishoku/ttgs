package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
	"ttgs/internal/engine"
	"ttgs/internal/model"
	"ttgs/internal/store"
	"ttgs/internal/tempo"
)

const Version = "ttgs-1"

type Job struct {
	ID, Kind, State, Error, Dataset, Engine, Tenant string
	Spec                                            tempo.Spec
	Scenario                                        engine.Scenario
	Done, Total                                     int
	Started, Updated                                time.Time
}
type App struct {
	Dir, UI string
	Source  *tempo.Source
	Workers int
	mu      sync.Mutex
	active  map[string]context.CancelFunc
	slots   chan struct{}
	Export  func(context.Context, string, Job) error
}

var ident = regexp.MustCompile("^[a-f0-9]{32}$")

func New(dir, ui string, s *tempo.Source, workers int) *App {
	return &App{Dir: dir, UI: ui, Source: s, Workers: workers, active: map[string]context.CancelFunc{}, slots: make(chan struct{}, 2)}
}
func nodeKey(s string) string       { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func (a *App) dir(id string) string { return filepath.Join(a.Dir, id) }
func (a *App) load(id string) (Job, error) {
	var j Job
	if !ident.MatchString(id) {
		return j, os.ErrNotExist
	}
	e := store.Read(filepath.Join(a.dir(id), "job.json"), &j)
	return j, e
}
func (a *App) save(j Job) error { return store.Write(filepath.Join(a.dir(j.ID), "job.json"), j) }
func (a *App) List() []Job {
	dirs, _ := os.ReadDir(a.Dir)
	out := []Job{}
	for _, d := range dirs {
		if j, e := a.load(d.Name()); e == nil {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out
}
func (a *App) Start(j Job) (string, error) {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	j.ID = hex.EncodeToString(b[:])
	j.Started = time.Now().UTC()
	j.Engine = Version
	j.Tenant = a.Source.Tenant
	j.State = "queued"
	if e := a.save(j); e != nil {
		return "", e
	}
	return j.ID, a.launch(j.ID)
}
func (a *App) Recover() {
	for _, j := range a.List() {
		if j.State == "running" || j.State == "queued" {
			_ = a.launch(j.ID)
		}
	}
}
func (a *App) launch(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	j, e := a.load(id)
	if e != nil {
		return e
	}
	if _, ok := a.active[id]; ok || j.State == "complete" {
		return fmt.Errorf("job already active or complete")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.active[id] = cancel
	go func() {
		defer func() { a.mu.Lock(); delete(a.active, id); a.mu.Unlock(); cancel() }()
		select {
		case a.slots <- struct{}{}:
			defer func() { <-a.slots }()
		case <-ctx.Done():
			j.State = "canceled"
			_ = a.save(j)
			return
		}
		j.State = "running"
		j.Error = ""
		j.Updated = time.Now().UTC()
		err := a.save(j)
		progress := func(n, total int) {
			j.Done = n
			j.Total = total
			if n == total || time.Since(j.Updated) > time.Second {
				j.Updated = time.Now().UTC()
				_ = a.save(j)
			}
		}
		if err == nil {
			if j.Kind == "dataset" {
				err = a.dataset(ctx, j, progress)
			} else {
				err = a.run(ctx, j, progress)
			}
		}
		if err == nil && a.Export != nil {
			err = a.Export(ctx, a.dir(j.ID), j)
		}
		j.State = "complete"
		if err != nil {
			j.State = "failed"
			j.Error = err.Error()
			if errors.Is(err, context.Canceled) {
				j.State = "canceled"
			}
		}
		j.Updated = time.Now().UTC()
		_ = a.save(j)
	}()
	return nil
}
func (a *App) cancel(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.active[id]; f != nil {
		f()
		return true
	}
	return false
}

type Artifact struct {
	Record engine.Record
	DAG    engine.DAG
}
type Index struct {
	Edges     []engine.Edge
	Quality   map[string]int
	Coverage  map[string]int
	Endpoints map[string]map[string]int
	Examples  map[string]string
}

func (a *App) dataset(ctx context.Context, j Job, progress func(int, int)) error {
	dir := a.dir(j.ID)
	m, e := a.Source.Snapshot(ctx, dir, j.Spec, a.Workers, progress)
	if e != nil {
		return e
	}
	index := Index{Quality: map[string]int{}, Coverage: map[string]int{}, Endpoints: map[string]map[string]int{}, Examples: map[string]string{}}
	edges := map[engine.EdgeKey]*engine.Edge{}
	for i, entry := range m.Entries {
		if e := ctx.Err(); e != nil {
			return e
		}
		index.Coverage[entry.State]++
		if entry.State != "ok" {
			continue
		}
		var x model.Trace
		if e := store.Read(filepath.Join(dir, "traces", entry.ID+".json.gz"), &x); e != nil {
			return e
		}
		r := engine.Normalize(x)
		d := engine.Compile(r)
		for k, n := range r.Quality {
			index.Quality[k] += n
		}
		state := d.Reason
		if state == "" {
			state = "eligible"
		}
		if index.Endpoints[r.Endpoint] == nil {
			index.Endpoints[r.Endpoint] = map[string]int{}
		}
		index.Endpoints[r.Endpoint][state]++
		if _, ok := index.Examples[r.Endpoint]; !ok {
			index.Examples[r.Endpoint] = entry.ID
		}
		engine.Catalog(edges, r)
		if e = store.Write(filepath.Join(dir, "compiled", entry.ID+".json.gz"), Artifact{r, d}); e != nil {
			return e
		}
		progress(i+1, len(m.Entries))
	}
	index.Edges = engine.Edges(edges)
	if e := writeNeighbors(dir, index.Edges); e != nil {
		return e
	}
	return store.Write(filepath.Join(dir, "index.json"), index)
}

type Row struct {
	Sample   engine.Sample
	Internal map[string][]engine.Sample
	Hits     map[int]int
	DB       map[string]DB
	Reason   string
}
type DB struct{ Calls, Matched, Critical int }
type Report struct {
	Dataset, ManifestHash, Engine, ScenarioHash, Scope string
	ElapsedMS                                          int64
	Overall                                            engine.Stats
	Endpoints, Services, Entries                       []engine.Ranking
	DB                                                 map[string]DB
	Hits                                               map[int]int
	Excluded                                           map[string]int
	Matched                                            int
	Blocks                                             map[string]int
}

func (a *App) run(ctx context.Context, j Job, progress func(int, int)) error {
	start := time.Now()
	dir := a.dir(j.Dataset)
	var index Index
	var m tempo.Manifest
	if e := store.Read(filepath.Join(dir, "index.json"), &index); e != nil {
		return e
	}
	manifest := filepath.Join(dir, "manifest.json")
	if e := store.Read(manifest, &m); e != nil {
		return e
	}
	rules, e := engine.CompileRules(j.Scenario, index.Edges)
	if e != nil {
		return e
	}
	hash, e := store.Sum(manifest)
	if e != nil {
		return e
	}
	b, _ := json.Marshal(j.Scenario)
	rep := Report{Dataset: j.Dataset, ManifestHash: hash, Engine: Version, ScenarioHash: fmt.Sprintf("%x", sha256.Sum256(b)), Scope: "observed cohort, unit weights", Hits: map[int]int{}, Excluded: map[string]int{}, DB: map[string]DB{}, Blocks: map[string]int{}}
	for i := range j.Scenario.Rules {
		rep.Hits[i] = 0
	}
	var samples []engine.Sample
	endpoints := map[string][]engine.Sample{}
	entries := map[string][]engine.Sample{}
	services := map[string][]engine.Sample{}
	for i, entry := range m.Entries {
		if e := ctx.Err(); e != nil {
			return e
		}
		if entry.State != "ok" {
			rep.Excluded[entry.State]++
			continue
		}
		path := filepath.Join(a.dir(j.ID), "results", entry.ID+".json.gz")
		var row Row
		if e = store.Read(path, &row); e != nil {
			var x Artifact
			if e = store.Read(filepath.Join(dir, "compiled", entry.ID+".json.gz"), &x); e != nil {
				return e
			}
			row = analyze(x, rules)
			if e = store.Write(path, row); e != nil {
				return e
			}
		}
		if row.Reason != "" {
			rep.Excluded[row.Reason]++
		} else {
			p := row.Sample
			samples = append(samples, p)
			endpoints[p.Endpoint] = append(endpoints[p.Endpoint], p)
			entries[p.Service] = append(entries[p.Service], p)
			rep.Blocks[fmt.Sprintf("%s@%d", p.Endpoint, p.Block)]++
			for k, v := range row.Internal {
				services[k] = append(services[k], v...)
			}
			for k, v := range row.Hits {
				rep.Hits[k] += v
				rep.Matched += v
			}
			for k, v := range row.DB {
				d := rep.DB[k]
				d.Calls += v.Calls
				d.Matched += v.Matched
				d.Critical += v.Critical
				rep.DB[k] = d
			}
		}
		progress(i+1, len(m.Entries))
	}
	rep.Overall = engine.Summarize(samples, true)
	rep.Endpoints = engine.Rank(endpoints, true)
	rep.Services = engine.Rank(services, false)
	rep.Entries = engine.Rank(entries, true)
	rep.ElapsedMS = time.Since(start).Milliseconds()
	return store.Write(filepath.Join(a.dir(j.ID), "summary.json"), rep)
}
func analyze(x Artifact, rules map[engine.EdgeKey]engine.Match) Row {
	r, d := x.Record, x.DAG
	v := Row{Reason: d.Reason}
	if v.Reason != "" {
		return v
	}
	o := engine.Simulate(r, d, rules)
	root := r.Spans[r.Root]
	p := engine.Sample{ID: r.Trace, Service: root.Service, Endpoint: r.Endpoint, Block: root.Start / 3_600_000_000_000, B: float64(o.Baseline.NS) / 1e6, S: float64(o.Simulated.NS) / 1e6, W: 1}
	v.Sample = p
	v.Hits = o.Hits
	v.Internal = map[string][]engine.Sample{}
	v.DB = map[string]DB{}
	critical := map[string]bool{}
	for _, n := range o.Simulated.Path {
		critical[d.Nodes[n].Charge] = true
	}
	for _, c := range r.Calls {
		if c.Type == "db" {
			db := v.DB[c.Target]
			db.Calls++
			if _, ok := o.Applied[c.ID]; ok {
				db.Matched++
			}
			if critical[c.ID] {
				db.Critical++
			}
			v.DB[c.Target] = db
		}
		if c.Server != "" {
			if b, ok := d.Bounds[c.Server]; ok {
				a := p
				a.B = float64(o.Baseline.Finish[b.Last]-o.Baseline.Finish[b.First]) / 1e6
				a.S = float64(o.Simulated.Finish[b.Last]-o.Simulated.Finish[b.First]) / 1e6
				v.Internal[c.Target] = append(v.Internal[c.Target], a)
			}
		}
	}
	return v
}
