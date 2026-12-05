package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
	"ttgs/internal/batch"
	"ttgs/internal/engine"
	"ttgs/internal/model"
	"ttgs/internal/store"
	"ttgs/internal/tempo"
)

const Version = "ttgs-9"

type Job struct {
	ID, Kind, State, Error, Dataset, Engine, Tenant string
	Spec                                            tempo.Spec
	Scenario                                        engine.Scenario
	Done, Total                                     int
	Started, Updated                                time.Time
}
type App struct {
	Dir, UI                       string
	Source                        *tempo.Source
	Workers                       int
	CompileWorkers, ReplayWorkers int
	MaxImportBytes                int64
	ImportDir                     string
	mu                            sync.Mutex
	active                        map[string]context.CancelFunc
	slots                         chan struct{}
	Export                        func(context.Context, string, Job) error
	Purge                         func(context.Context, string) error
}

var ident = regexp.MustCompile("^[a-f0-9]{32}$")

func New(dir, ui string, s *tempo.Source, workers int) *App {
	return &App{Dir: dir, UI: ui, Source: s, Workers: workers, CompileWorkers: 4, ReplayWorkers: 4, active: map[string]context.CancelFunc{}, slots: make(chan struct{}, 2)}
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
	if j.Engine != Version || j.Tenant != a.Source.Tenant {
		return fmt.Errorf("incompatible job engine or tenant")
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
				err = a.datasetJob(ctx, &j, progress)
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
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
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
	Engine string `json:",omitempty"`
}

// Older snapshots retain the normalized record. Re-evaluate stale engine revisions
// or previously excluded branches under ttgs-9 without altering published runs.
func (x *Artifact) refreshResponseModel(version string) {
	switch version {
	case Version:
		if x.Engine != Version || x.DAG.ClockBoundary != nil || len(x.DAG.OmittedBranches) > 0 || len(x.DAG.Overrunning) > 0 || x.DAG.Reason != "" {
			x.DAG = engine.Compile(x.Record)
			x.Engine = Version
		}
	case "ttgs-8":
		if x.Engine != "ttgs-8" || x.DAG.ClockBoundary != nil || len(x.DAG.OmittedBranches) > 0 || len(x.DAG.Overrunning) > 0 || x.DAG.Reason != "" {
			x.DAG = engine.CompileRevision(x.Record, 8)
			x.Engine = "ttgs-8"
		}
	case "ttgs-7":
		if x.Engine != "ttgs-7" || x.DAG.ClockBoundary != nil || len(x.DAG.OmittedBranches) > 0 || len(x.DAG.Overrunning) > 0 || x.DAG.Reason != "" {
			x.DAG = engine.CompileRevision(x.Record, 7)
			x.Engine = "ttgs-7"
		}
	case "ttgs-6":
		if x.Engine != "ttgs-6" || x.DAG.ClockBoundary != nil || len(x.DAG.OmittedBranches) > 0 || len(x.DAG.Overrunning) > 0 {
			x.DAG = engine.CompileRevision(x.Record, 6)
			x.Engine = "ttgs-6"
			return
		}
		switch x.DAG.Reason {
		case "clock-boundary", "unresolved-async", "unresolved-join", "multiple-roots", "missing-root", "orphan":
			x.DAG = engine.CompileRevision(x.Record, 6)
			x.Engine = "ttgs-6"
		}
	case "ttgs-5":
		if x.DAG.ClockBoundary != nil {
			x.DAG = engine.CompileRevision(x.Record, 5)
			return
		}
		switch x.DAG.Reason {
		case "clock-boundary", "unresolved-async", "orphan":
			x.DAG = engine.CompileRevision(x.Record, 5)
		}
	case "ttgs-4":
		switch x.DAG.Reason {
		case "clock-boundary", "unresolved-async", "orphan":
			x.DAG = engine.CompileRevision(x.Record, 4)
		}
	case "ttgs-3":
		switch x.DAG.Reason {
		case "clock-boundary", "unresolved-async", "orphan":
			x.DAG = engine.CompileRevision(x.Record, 3)
		}
	case "ttgs-2":
		if x.DAG.Reason == "clock-boundary" || x.DAG.Reason == "unresolved-async" {
			x.DAG = engine.CompileRevision(x.Record, 2)
		}
	}
}

type IngestionStats struct {
	Fetched, Spans, CompressedBytes int64
	ElapsedMS                       int64
	TracesPerSecond, BytesPerSpan   float64
	SaturatedWindows                int
	SkippedByLimit                  int `json:",omitempty"`
}
type Index struct {
	Nodes           []string
	Ingestion       IngestionStats
	Strata          map[string]*Stratum
	Edges           []engine.Edge
	Quality         map[string]int
	Coverage        map[string]int
	CausalStats     map[string]int `json:",omitempty"`
	Endpoints       map[string]map[string]int
	Examples        map[string]string
	EndpointsByNode map[string]map[string]string
}

func (a *App) dataset(ctx context.Context, j Job, progress func(int, int)) error {
	return a.datasetJob(ctx, &j, progress)
}

func (a *App) datasetJob(ctx context.Context, j *Job, progress func(int, int)) error {
	dir := a.dir(j.ID)
	start := time.Now()
	var m tempo.Manifest
	var e error
	if j.Spec.SourceType == "import" {
		paths := make([]string, 0, len(j.Spec.ImportFiles))
		for _, name := range j.Spec.ImportFiles {
			if j.Spec.LocalImport {
				p, err := a.safeImportPath(name)
				if err != nil {
					return err
				}
				paths = append(paths, p)
			} else {
				paths = append(paths, filepath.Join(dir, "staging", name))
			}
		}
		m, e = tempo.ImportSnapshot(ctx, dir, paths, a.Source.Tenant, j.Spec, progress)
		if e == nil {
			j.Spec = m.Spec
			if !j.Spec.LocalImport {
				_ = os.RemoveAll(filepath.Join(dir, "staging"))
			}
		}
	} else if j.Spec.SourceType == "rebuild" {
		m, e = rebuildManifestAndTraces(ctx, a.dir(j.Spec.SourceDataset), dir, j.Spec, progress)
	} else {
		m, e = a.Source.Snapshot(ctx, dir, j.Spec, a.Workers, progress)
	}
	if e != nil {
		return e
	}
	index := Index{Quality: map[string]int{}, Coverage: map[string]int{}, CausalStats: map[string]int{}, Endpoints: map[string]map[string]int{}, Examples: map[string]string{}}
	index.Ingestion.ElapsedMS = time.Since(start).Milliseconds()
	index.Ingestion.SaturatedWindows = m.Saturated
	index.Ingestion.SkippedByLimit = m.SkippedByLimit
	for _, entry := range m.Entries {
		if entry.State == "ok" {
			index.Ingestion.Fetched++
		}
	}
	if index.Ingestion.ElapsedMS > 0 {
		index.Ingestion.TracesPerSecond = 1000 * float64(index.Ingestion.Fetched) / float64(index.Ingestion.ElapsedMS)
	}
	index.EndpointsByNode = map[string]map[string]string{}
	index.Strata, e = selectCohort(ctx, dir, &m)
	if e != nil {
		return e
	}
	if e = store.Write(filepath.Join(dir, "manifest.json"), m); e != nil {
		return e
	}
	nodes := map[string]bool{}
	edges := map[engine.EdgeKey]*engine.Edge{}
	work := func(entry tempo.Entry) (Artifact, error) {
		if entry.State != "ok" {
			return Artifact{}, nil
		}
		var x model.Trace
		if err := store.Read(filepath.Join(dir, "traces", entry.ID+".json.gz"), &x); err != nil {
			return Artifact{}, err
		}
		r := engine.Normalize(x)
		v := Artifact{Record: r, DAG: engine.Compile(r), Engine: Version}
		return v, store.Write(filepath.Join(dir, "compiled", entry.ID+".json.gz"), v)
	}
	e = batch.Ordered(ctx, m.Entries, a.CompileWorkers, work, func(i int, entry tempo.Entry, v Artifact) {
		progress(i+1, len(m.Entries))
		index.Coverage[entry.State]++
		if entry.State != "ok" {
			return
		}
		r, d := v.Record, v.DAG
		for _, s := range r.Spans {
			nodes[s.Service] = true
		}
		index.Ingestion.Spans += int64(len(r.Spans))
		if st, err := os.Stat(filepath.Join(dir, "traces", entry.ID+".json.gz")); err == nil {
			index.Ingestion.CompressedBytes += st.Size()
		}
		for k, n := range r.Quality {
			index.Quality[k] += n
		}
		state := d.Reason
		if state == "" {
			state = "eligible"
			if d.Partial() {
				state = "eligible-partial"
			}
			if len(d.AlignedServers) > 0 {
				index.CausalStats["aligned-rpc"]++
			}
			if len(d.ReconciledSpans) > 0 {
				index.CausalStats["reconciled-sync"]++
			}
			if d.CollapsedInternal > 0 {
				index.CausalStats["collapsed-internal"]++
			}
			if len(d.ReattachedOrphans) > 0 {
				index.CausalStats["reattached-orphan"]++
			}
			if len(d.InferredJoins) > 0 {
				index.CausalStats["inferred-join"]++
			}
			if len(d.AsyncBranches) > 0 {
				index.CausalStats["async-isolated"]++
			}
			if d.RecoveredRoot {
				index.CausalStats["recovered-root"]++
			}
			index.Strata[entry.Stratum].Eligible++
		} else {
			index.Strata[entry.Stratum].Excluded++
		}
		if index.Endpoints[r.Endpoint] == nil {
			index.Endpoints[r.Endpoint] = map[string]int{}
		}
		index.Endpoints[r.Endpoint][state]++
		if _, ok := index.Examples[r.Endpoint]; !ok {
			index.Examples[r.Endpoint] = entry.ID
		}
		for _, call := range r.Calls {
			for _, key := range []string{call.Source, call.Target} {
				if index.EndpointsByNode[key] == nil {
					index.EndpointsByNode[key] = map[string]string{}
				}
				if index.EndpointsByNode[key][r.Endpoint] == "" {
					index.EndpointsByNode[key][r.Endpoint] = entry.ID
				}
			}
		}
		engine.Catalog(edges, r)
	})
	if e != nil {
		return e
	}
	if index.Ingestion.Spans > 0 {
		index.Ingestion.BytesPerSpan = float64(index.Ingestion.CompressedBytes) / float64(index.Ingestion.Spans)
	}
	index.Edges = engine.Edges(edges)
	for _, e := range index.Edges {
		nodes[e.Target] = true
	}
	for n := range nodes {
		index.Nodes = append(index.Nodes, n)
	}
	sort.Strings(index.Nodes)
	if e := writeNeighbors(dir, index.Edges); e != nil {
		return e
	}
	return writeIndex(dir, index)
}

type Row struct {
	ExcludedHits  map[int]int `json:",omitempty"`
	AsyncHits     map[int]int `json:",omitempty"`
	PartialModel  bool        `json:",omitempty"`
	AsyncIsolated bool        `json:",omitempty"`
	Sample        engine.Sample
	Internal      map[string][]engine.Sample
	Hits          map[int]int
	DB            map[string]DB
	Reason        string
}
type DB struct{ Calls, Matched, Critical int }
type EdgeImpact struct {
	Source, Target string
	AdditionalMS   float64
	Rule           int
}
type Report struct {
	SlowedTraces                                       int
	ExcludedHits                                       map[int]int `json:",omitempty"`
	AsyncHits                                          map[int]int `json:",omitempty"`
	AsyncTraces                                        int         `json:",omitempty"`
	PartialModels                                      int         `json:",omitempty"`
	EdgeImpacts                                        []EdgeImpact
	WeightedEndpoints                                  []engine.Ranking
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
	rules, e := engine.CompileRules(j.Scenario, index.Edges, index.Nodes...)
	if e != nil {
		return e
	}
	hash, e := store.Sum(manifest)
	if e != nil {
		return e
	}
	b, _ := json.Marshal(j.Scenario)
	rep := Report{Dataset: j.Dataset, ManifestHash: hash, Engine: Version, ScenarioHash: fmt.Sprintf("%x", sha256.Sum256(b)), Scope: "observed cohort, unit weights", Hits: map[int]int{}, Excluded: map[string]int{}, DB: map[string]DB{}, Blocks: map[string]int{}}
	for _, edge := range index.Edges {
		if rule, ok := rules[engine.EdgeKey{Source: edge.Source, Target: edge.Target, Type: edge.Type}]; ok {
			rep.EdgeImpacts = append(rep.EdgeImpacts, EdgeImpact{edge.Source, edge.Target, float64(rule.NS) / 1e6, rule.Rule})
		}
	}
	if m.Spec.PerStratum > 0 {
		rep.Scope = "observed cohort, stratum N/n weights"
	}
	for i := range j.Scenario.Rules {
		rep.Hits[i] = 0
	}
	var samples []engine.Sample
	endpoints := map[string][]engine.Sample{}
	entries := map[string][]engine.Sample{}
	services := map[string][]engine.Sample{}
	work := func(entry tempo.Entry) (Row, error) {
		var e error
		if entry.State != "ok" {
			return Row{Reason: entry.State}, nil
		}
		path := filepath.Join(a.dir(j.ID), "results", entry.ID+".json.gz")
		var row Row
		if e = store.Read(path, &row); e != nil {
			var x Artifact
			if e = store.Read(filepath.Join(dir, "compiled", entry.ID+".json.gz"), &x); e != nil {
				return Row{}, e
			}
			x.refreshResponseModel(Version)
			row = analyze(x, rules, j.Scenario.StrictAsync, j.Scenario.BestEffort)
			if entry.Weight > 0 {
				row.Sample.W = entry.Weight
				for k, rows := range row.Internal {
					for i := range rows {
						rows[i].W = entry.Weight
					}
					row.Internal[k] = rows
				}
			}
			if e = store.Write(path, row); e != nil {
				return Row{}, e
			}
		}
		return row, nil
	}
	e = batch.Ordered(ctx, m.Entries, a.ReplayWorkers, work, func(i int, entry tempo.Entry, row Row) {
		if row.Reason != "" {
			rep.Excluded[row.Reason]++
			for rule, n := range row.ExcludedHits {
				if rep.ExcludedHits == nil {
					rep.ExcludedHits = map[int]int{}
				}
				rep.ExcludedHits[rule] += n
			}
		} else {
			if row.PartialModel {
				rep.PartialModels++
			}
			if row.AsyncIsolated {
				rep.AsyncTraces++
			}
			for rule, n := range row.AsyncHits {
				if rep.AsyncHits == nil {
					rep.AsyncHits = map[int]int{}
				}
				rep.AsyncHits[rule] += n
			}
			p := row.Sample
			if p.S > p.B {
				rep.SlowedTraces++
			}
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
	})
	if e != nil {
		return e
	}
	rep.Overall = engine.Summarize(samples, true)
	rep.Endpoints = engine.Rank(endpoints, true)
	rep.WeightedEndpoints = append([]engine.Ranking{}, rep.Endpoints...)
	sort.SliceStable(rep.WeightedEndpoints, func(i, j int) bool {
		return rep.WeightedEndpoints[i].Stats.WeightedTotal > rep.WeightedEndpoints[j].Stats.WeightedTotal
	})
	rep.Services = engine.Rank(services, false)
	rep.Entries = engine.Rank(entries, true)
	rep.ElapsedMS = time.Since(start).Milliseconds()
	return store.Write(filepath.Join(a.dir(j.ID), "summary.json"), rep)
}
func linkOrCopyFile(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func rebuildManifestAndTraces(ctx context.Context, srcDir, dstDir string, spec tempo.Spec, progress func(int, int)) (tempo.Manifest, error) {
	var src tempo.Manifest
	if err := store.Read(filepath.Join(srcDir, "manifest.json"), &src); err != nil {
		return tempo.Manifest{}, err
	}
	tracesDir := filepath.Join(dstDir, "traces")
	if err := os.MkdirAll(tracesDir, 0700); err != nil {
		return tempo.Manifest{}, err
	}
	entries := make([]tempo.Entry, 0, len(src.Entries))
	for i, entry := range src.Entries {
		if err := ctx.Err(); err != nil {
			return tempo.Manifest{}, err
		}
		srcTrace := filepath.Join(srcDir, "traces", entry.ID+".json.gz")
		if _, err := os.Stat(srcTrace); err == nil {
			if err := linkOrCopyFile(srcTrace, filepath.Join(tracesDir, entry.ID+".json.gz")); err != nil {
				return tempo.Manifest{}, err
			}
			entry.State = "ok"
			entry.Weight = 0
			entry.Stratum = ""
		} else if !errors.Is(err, os.ErrNotExist) {
			return tempo.Manifest{}, err
		} else {
			entry.State = "missing"
		}
		entries = append(entries, entry)
		progress(i+1, len(src.Entries))
	}
	return tempo.Manifest{
		Version:        Version,
		Source:         "rebuild",
		Tenant:         src.Tenant,
		Spec:           spec,
		Saturated:      src.Saturated,
		SkippedByLimit: src.SkippedByLimit,
		Entries:        entries,
	}, nil
}

// Delete removes a completed/failed/canceled run or dataset (plus dependent runs).
func (a *App) Delete(ctx context.Context, id string) ([]string, error) {
	if !ident.MatchString(id) {
		return nil, os.ErrNotExist
	}
	a.mu.Lock()
	target, err := a.load(id)
	if err != nil {
		a.mu.Unlock()
		return nil, err
	}
	if target.Tenant != a.Source.Tenant {
		a.mu.Unlock()
		return nil, fail(403, "tenant mismatch")
	}
	var toDelete []string
	if target.Kind == "dataset" {
		for _, item := range a.List() {
			if item.Kind == "run" && item.Dataset == id {
				toDelete = append(toDelete, item.ID)
			}
		}
	}
	toDelete = append(toDelete, id)
	for _, jid := range toDelete {
		if a.active[jid] != nil {
			a.mu.Unlock()
			return nil, fail(409, "aktif çalışan iş silinemez; önce iptal edin")
		}
	}
	a.mu.Unlock()

	if a.Purge != nil {
		if err := a.Purge(ctx, id); err != nil {
			return nil, err
		}
	}
	for _, jid := range toDelete {
		if err := os.RemoveAll(a.dir(jid)); err != nil {
			return nil, err
		}
	}
	return toDelete, nil
}

func analyze(x Artifact, rules map[engine.EdgeKey]engine.Match, strictAsync, bestEffort bool) Row {
	r, d := x.Record, x.DAG
	v := Row{
		Reason:        d.ScenarioReasonWithMode(r, rules, strictAsync, bestEffort),
		PartialModel:  d.Partial(),
		AsyncIsolated: len(d.AsyncBranches) > 0,
	}
	if v.Reason != "" {
		v.ExcludedHits = map[int]int{}
		for _, call := range r.Calls {
			if match, ok := rules[engine.Key(call)]; ok {
				v.ExcludedHits[match.Rule]++
			}
		}
		return v
	}
	o := engine.Simulate(r, d, rules)
	root := r.Spans[r.Root]
	p := engine.Sample{ID: r.Trace, Service: root.Service, Endpoint: r.Endpoint, Block: root.Start / 3_600_000_000_000, B: float64(o.Baseline.NS) / 1e6, S: float64(o.Simulated.NS) / 1e6, W: 1}
	v.Sample = p
	v.Hits = o.Hits
	v.AsyncHits = o.AsyncHits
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
