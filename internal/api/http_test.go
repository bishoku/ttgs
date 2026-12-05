package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
	"ttgs/internal/engine"
	"ttgs/internal/fixture"
	"ttgs/internal/store"
	"ttgs/internal/tempo"
)

type localTransport struct{ handler http.Handler }

func (t localTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, r)
	return w.Result(), nil
}
func TestPilotWorkflow(t *testing.T) {
	dir := t.TempDir()
	if parent := os.Getenv("TTGS_PILOT_OUTPUT"); parent != "" {
		var err error
		dir, err = os.MkdirTemp(parent, "ttgs-pilot-")
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("pilot artifacts %s", dir)
	}
	a := New(dir, "", &tempo.Source{URL: "http://fixture", Tenant: "pilot", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.Handler(12)}}}, 4)
	call, wait := workflowRequests(t, a)
	var created struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 12, Query: "{}", Limit: 3}, 202, &created)
	ds := created.ID
	wait(ds)
	var idx Index
	call("GET", "/api/jobs/"+ds+"/index", nil, 200, &idx)
	var target string
	for _, e := range idx.Edges {
		if e.Type == "db" {
			target = e.Target
		}
	}
	if target == "" {
		t.Fatal("missing DB")
	}
	call("GET", "/api/jobs/"+ds+"/neighbors?service="+target, nil, 200, nil)
	var ids []string
	for _, ms := range []int{0, 3} {
		call("POST", "/api/runs", map[string]any{"Dataset": ds, "Scenario": map[string]any{"Rules": []any{map[string]any{"Target": target, "AdditionalRTTMS": ms}}}}, 202, &created)
		ids = append(ids, created.ID)
	}
	for i, id := range ids {
		wait(id)
		var rep Report
		call("GET", "/api/jobs/"+id+"/report", nil, 200, &rep)
		if rep.Overall.N != 11 || rep.Excluded["orphan"] != 1 || rep.Overall.Delta.P95 != float64(i)*120 {
			t.Fatal(rep.Overall, rep.Excluded)
		}
		if i == 1 {
			expected := map[string]float64{"test/shop/gateway · /serial-db": 120, "test/shop/gateway · /barriers": 24, "test/shop/gateway · /parallel-db": 3, "test/shop/gateway · /control": 0}
			for _, v := range rep.Endpoints {
				if want, ok := expected[v.Name]; ok {
					if v.Stats.P95Change != want {
						t.Fatal(v.Name, v.Stats.P95Change, want)
					}
					delete(expected, v.Name)
				}
			}
			if len(expected) != 0 {
				t.Fatal("missing endpoint", expected)
			}
		}
		var detail struct {
			PathImpact *struct{ RootDeltaNS, PathAddedNS, PathHeadroomNS int64 }
		}
		call("GET", "/api/jobs/"+id+"/trace/"+rep.Overall.Example, nil, 200, &detail)
		impact := detail.PathImpact
		if impact == nil || impact.RootDeltaNS != impact.PathAddedNS-impact.PathHeadroomNS {
			t.Fatal("missing or inconsistent path impact", impact)
		}
	}
	call("GET", "/api/compare?a="+ids[0]+"&b="+ids[1], nil, 200, nil)
	r := httptest.NewRequest("GET", "/api/jobs", nil)
	r.Header.Set("X-Scope-OrgID", "other")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("tenant boundary")
	}
}

func workflowRequests(t *testing.T, a *App) (func(string, string, any, int, any), func(string)) {
	h := a.Handler()
	call := func(method, path string, body any, want int, out any) {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if out != nil {
			if e := json.Unmarshal(w.Body.Bytes(), out); e != nil {
				t.Fatal(e)
			}
		}
	}
	wait := func(id string) {
		t.Helper()
		end := time.Now().Add(10 * time.Second)
		for time.Now().Before(end) {
			j, e := a.load(id)
			if e != nil {
				t.Fatal(e)
			}
			if j.State == "complete" {
				return
			}
			if j.State == "failed" {
				t.Fatal(j.Error)
			}
			time.Sleep(time.Millisecond * 10)
		}
		t.Fatal("job deadline")
	}
	return call, wait
}

func TestResponseBoundaryReplayFromExistingSnapshot(t *testing.T) {
	source := &tempo.Source{URL: "http://fixture", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.TraceHandler(1, fixture.CrossServiceBoundaryTrace)}}}
	app := New(t.TempDir(), "", source, 4)
	call, wait := workflowRequests(t, app)
	var job struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 1, Query: "{}", Limit: 2}, 202, &job)
	wait(job.ID)
	dataset := job.ID
	const traceID = "00000000000000000000000000000001"
	path := filepath.Join(app.dir(dataset), "compiled", traceID+".json.gz")
	var artifact Artifact
	if err := store.Read(path, &artifact); err != nil {
		t.Fatal(err)
	}
	artifact.DAG = engine.DAG{Reason: "clock-boundary", Observed: 180e6}
	if err := store.Write(path, artifact); err != nil {
		t.Fatal(err)
	}
	var historical struct {
		Trace                 Artifact
		ClockBoundaryResolved bool
	}
	call("GET", "/api/jobs/"+dataset+"/trace/"+traceID, nil, 200, &historical)
	if historical.Trace.DAG.Reason != "clock-boundary" || !historical.ClockBoundaryResolved {
		t.Fatalf("unexpected historical response: %+v", historical)
	}
	for _, tc := range []struct {
		target   string
		eligible int
	}{
		{"db/test/shop//orders-main", 1}, {"test/shop/audit", 0},
	} {
		call("POST", "/api/runs", struct {
			Dataset  string
			Scenario engine.Scenario
		}{dataset, engine.Scenario{Rules: []engine.Rule{{Target: tc.target, AdditionalRTTMS: 3}}}}, 202, &job)
		wait(job.ID)
		var report Report
		call("GET", "/api/jobs/"+job.ID+"/report", nil, 200, &report)
		var detail struct {
			Outcome        *engine.Outcome
			ScenarioReason string
			Contexts       []engine.ContextNode
		}
		call("GET", "/api/jobs/"+job.ID+"/trace/"+traceID, nil, 200, &detail)
		observed := make(map[string]engine.ContextNode)
		for _, context := range detail.Contexts {
			observed[context.Span] = context
			if context.Parent != artifact.Record.Spans[context.Span].Parent {
				t.Fatalf("parent changed for span %s", context.Span)
			}
		}
		if len(observed) != len(artifact.Record.Spans) {
			t.Fatalf("got %d contexts for %d recorded spans", len(observed), len(artifact.Record.Spans))
		}
		branch := "0000000000000003"
		child := "0000000000000004"
		if observed[branch].Parent != artifact.Record.Root || observed[child].Parent != branch ||
			observed[branch].Modeled || observed[child].Modeled || observed[branch].BaselineNS != 0 || observed[child].SimulatedNS != 0 {
			t.Fatalf("unexpected context for omitted branch: %+v, %+v", observed[branch], observed[child])
		}
		if report.Overall.N != tc.eligible {
			t.Fatal(tc.target, report.Excluded)
		}
		if tc.eligible == 1 {
			if report.PartialModels != 1 || report.Overall.Baseline.P95 != 180 || report.Overall.Simulated.P95 != 183 || detail.Outcome == nil || detail.Outcome.Simulated.NS != 183e6 {
				t.Fatal(report.Overall, detail)
			}
		} else if report.ExcludedHits[0] == 0 || report.Matched != 0 || detail.Outcome != nil || detail.ScenarioReason != "uncertain-response-dependency" || report.Excluded[detail.ScenarioReason] != 1 {
			t.Fatal(report.Excluded, detail)
		}
	}
}

func TestSnapshotTraceLimit(t *testing.T) {
	fixtureHandler := fixture.Handler(12)
	var searches, fetches atomic.Int64
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/search" {
			searches.Add(1)
			if got := r.URL.Query().Get("limit"); got != "3" {
				t.Errorf("Tempo limit = %q, want 3", got)
			}
		} else {
			fetches.Add(1)
		}
		fixtureHandler.ServeHTTP(w, r)
	})
	source := &tempo.Source{URL: "http://fixture", Rate: 100000, Client: &http.Client{Transport: localTransport{handler}}}
	call, wait := workflowRequests(t, New(t.TempDir(), "", source, 4))
	spec := tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 12, Query: "{}", Limit: 3, MaxTraces: 3}
	var job struct{ ID string }
	call("POST", "/api/datasets", spec, 202, &job)
	wait(job.ID)
	var manifest tempo.Manifest
	call("GET", "/api/jobs/"+job.ID+"/manifest", nil, 200, &manifest)
	if searches.Load() <= 1 || fetches.Load() != 3 || len(manifest.Entries) != 3 || manifest.SkippedByLimit != 9 {
		t.Fatalf("searches=%d fetches=%d entries=%d skipped=%d", searches.Load(), fetches.Load(), len(manifest.Entries), manifest.SkippedByLimit)
	}
	spec.MaxTraces = 250001
	call("POST", "/api/datasets", spec, 400, nil)
}

func TestPartialReplayFromExistingSnapshot(t *testing.T) {
	source := &tempo.Source{URL: "http://fixture", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.TraceHandler(1, fixture.PartialResponseTrace)}}}
	app := New(t.TempDir(), "", source, 4)
	call, wait := workflowRequests(t, app)
	var job struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 1, Query: "{}", Limit: 2}, 202, &job)
	wait(job.ID)
	dataset := job.ID
	const traceID = "00000000000000000000000000000001"
	path := filepath.Join(app.dir(dataset), "compiled", traceID+".json.gz")
	var artifact Artifact
	if err := store.Read(path, &artifact); err != nil {
		t.Fatal(err)
	}
	artifact.DAG = engine.DAG{Reason: "orphan", Observed: 180e6}
	if err := store.Write(path, artifact); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target   string
		eligible int
	}{
		{"db/test/shop//orders-main", 1},
		{"test/shop/audit", 1},
		{"test/shop/catalog", 0},
	} {
		call("POST", "/api/runs", struct {
			Dataset  string
			Scenario engine.Scenario
		}{dataset, engine.Scenario{Rules: []engine.Rule{{Target: tc.target, AdditionalRTTMS: 3}}}}, 202, &job)
		wait(job.ID)
		var report Report
		call("GET", "/api/jobs/"+job.ID+"/report", nil, 200, &report)
		var detail struct {
			Outcome        *engine.Outcome
			ScenarioReason string
		}
		call("GET", "/api/jobs/"+job.ID+"/trace/"+traceID, nil, 200, &detail)
		if report.Overall.N != tc.eligible {
			t.Fatal(tc.target, report.Excluded)
		}
		if tc.eligible == 1 {
			if report.PartialModels != 1 || report.Overall.Baseline.P95 != 180 || report.Overall.Simulated.P95 != 183 || detail.Outcome == nil || detail.Outcome.Simulated.NS != 183e6 {
				t.Fatal(report.Overall, detail)
			}
		} else if report.ExcludedHits[0] == 0 || report.Matched != 0 || detail.Outcome != nil || detail.ScenarioReason != "uncertain-response-dependency" || report.Excluded[detail.ScenarioReason] != 1 {
			t.Fatal(report.Excluded, detail)
		}
	}
}

func TestRTTThroughSkewedServer(t *testing.T) {
	source := &tempo.Source{URL: "http://fixture", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.TraceHandler(1, fixture.SkewedRPCTrace)}}}
	app := New(t.TempDir(), "", source, 4)
	call, wait := workflowRequests(t, app)
	var job struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 1, Query: "{}", Limit: 2}, 202, &job)
	wait(job.ID)
	dataset := job.ID
	traceID := "00000000000000000000000000000001"
	path := filepath.Join(app.dir(dataset), "compiled", traceID+".json.gz")
	var artifact Artifact
	if err := store.Read(path, &artifact); err != nil {
		t.Fatal(err)
	}
	artifact.DAG = engine.CompileRevision(artifact.Record, 4)
	if artifact.DAG.Reason != "clock-boundary" && !artifact.DAG.Partial() {
		t.Fatal("expected version 4 to omit or fail the server")
	}
	if err := store.Write(path, artifact); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target    string
		hits      int
		simulated float64
	}{
		{"test/shop/orders", 1, 183}, {"db/test/shop//orders-main", 2, 186},
	} {
		call("POST", "/api/runs", struct {
			Dataset  string
			Scenario engine.Scenario
		}{dataset, engine.Scenario{Rules: []engine.Rule{{Target: tc.target, AdditionalRTTMS: 3}}}}, 202, &job)
		wait(job.ID)
		var report Report
		call("GET", "/api/jobs/"+job.ID+"/report", nil, 200, &report)
		var detail struct {
			Trace   Artifact
			Outcome *engine.Outcome
		}
		call("GET", "/api/jobs/"+job.ID+"/trace/"+traceID, nil, 200, &detail)
		if report.Overall.N != 1 || report.Matched != tc.hits || report.SlowedTraces != 1 || report.Overall.Baseline.P95 != 180 || report.Overall.Simulated.P95 != tc.simulated ||
			detail.Outcome == nil || detail.Outcome.Simulated.NS != int64(tc.simulated*1e6) || len(detail.Trace.DAG.AlignedServers) != 1 ||
			!reflect.DeepEqual(detail.Trace.Record, artifact.Record) {
			t.Fatalf("%s: report=%+v detail=%+v", tc.target, report, detail)
		}
	}
}

func TestBulkImportMatchesPilotWorkflow(t *testing.T) {
	pilotPath := filepath.Join("..", "..", "testdata", "pilot-traces.ndjson.gz")
	f, err := os.Open(pilotPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("label", "Pilot NDJSON Import")
	fw, err := mw.CreateFormFile("files", "pilot-traces.ndjson.gz")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(fw, f); err != nil {
		t.Fatal(err)
	}
	mw.Close()

	app := New(t.TempDir(), "", &tempo.Source{URL: "http://unused", Tenant: "pilot", Rate: 10}, 4)
	call, wait := workflowRequests(t, app)
	req := httptest.NewRequest("POST", "/api/datasets/import", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != 202 {
		t.Fatalf("import status %d: %s", rec.Code, rec.Body.String())
	}
	var created struct{ ID string }
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	wait(created.ID)

	var idx Index
	call("GET", "/api/jobs/"+created.ID+"/index", nil, 200, &idx)
	if idx.Ingestion.Fetched != 24 {
		t.Fatalf("expected 24 imported traces, got %+v", idx.Ingestion)
	}

	call("POST", "/api/runs", map[string]any{
		"Dataset": created.ID,
		"Scenario": map[string]any{
			"Rules": []any{map[string]any{"Target": "db/test/shop//orders-main", "AdditionalRTTMS": 3}},
		},
	}, 202, &created)
	wait(created.ID)

	var rep Report
	call("GET", "/api/jobs/"+created.ID+"/report", nil, 200, &rep)
	if rep.Overall.N != 23 || rep.Excluded["orphan"] != 1 || rep.AsyncTraces < 3 {
		t.Fatalf("unexpected imported report: %+v %+v async=%d", rep.Overall, rep.Excluded, rep.AsyncTraces)
	}
	expected := map[string]float64{
		"test/shop/gateway · /serial-db":               120,
		"test/shop/gateway · /barriers":                24,
		"test/shop/gateway · /parallel-db":             3,
		"test/shop/gateway · /control":                 0,
		"test/shop/gateway · /orders/checkout":         9,
		"test/shop/gateway · /orders/batch-confirm":    6,
		"test/shop/gateway · /orders/submit-async":     9,
		"test/shop/orders · /orders/partner-webhook":   9,
	}
	for _, v := range rep.Endpoints {
		if want, ok := expected[v.Name]; ok {
			if v.Stats.P95Change != want {
				t.Fatalf("%s: got %g, want %g", v.Name, v.Stats.P95Change, want)
			}
			delete(expected, v.Name)
		}
	}
	if len(expected) != 0 {
		t.Fatalf("missing endpoints: %v", expected)
	}
}

func TestLocalImportDirAndPathSafety(t *testing.T) {
	importDir := t.TempDir()
	pilotData, err := os.ReadFile(filepath.Join("..", "..", "testdata", "pilot-traces.ndjson.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(importDir, "pilot-traces.ndjson.gz"), pilotData, 0600); err != nil {
		t.Fatal(err)
	}
	app := New(t.TempDir(), "", &tempo.Source{URL: "http://unused", Rate: 10}, 4)
	app.ImportDir = importDir
	call, wait := workflowRequests(t, app)

	var listed struct {
		Enabled bool
		Files   []localImportFile
	}
	call("GET", "/api/imports", nil, 200, &listed)
	if !listed.Enabled || len(listed.Files) != 1 || listed.Files[0].Name != "pilot-traces.ndjson.gz" {
		t.Fatalf("unexpected local import list: %+v", listed)
	}
	call("POST", "/api/datasets/import-local", map[string]any{"Files": []string{"../etc/passwd"}}, 400, nil)

	var created struct{ ID string }
	call("POST", "/api/datasets/import-local", map[string]any{"Files": []string{"pilot-traces.ndjson.gz"}, "Label": "Local dir"}, 202, &created)
	wait(created.ID)
	var manifest tempo.Manifest
	call("GET", "/api/jobs/"+created.ID+"/manifest", nil, 200, &manifest)
	if manifest.Source != "import" || len(manifest.Entries) != 24 {
		t.Fatalf("unexpected local import manifest: %+v", manifest)
	}
}

func TestColocationAPIAndFullRunExecution(t *testing.T) {
	source := &tempo.Source{URL: "http://fixture", Tenant: "pilot", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.Handler(12)}}}
	app := New(t.TempDir(), "", source, 4)
	call, wait := workflowRequests(t, app)
	var job struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 12, Query: "{}", Limit: 3}, 202, &job)
	wait(job.ID)
	ds := job.ID

	var plan engine.ColocationPlan
	call("POST", "/api/jobs/"+ds+"/colocation", engine.ColocationRequest{
		Anchors:         []string{"db/test/shop//orders-main"},
		AdditionalRTTMS: 3,
		MaxAdditions:    4,
		PinEntries:      true,
		PinOtherDBs:     true,
	}, 200, &plan)
	if len(plan.Steps) < 2 || plan.Steps[0].Stats.P95Change != 120 || plan.Steps[plan.RecommendedStep].Stats.P95Change != 3 {
		t.Fatalf("unexpected colocation plan: %+v", plan)
	}

	// Execute the recommended Scenario through the full run pipeline.
	call("POST", "/api/runs", map[string]any{
		"Dataset":  ds,
		"Scenario": plan.Steps[plan.RecommendedStep].Scenario,
	}, 202, &job)
	wait(job.ID)
	var rep Report
	call("GET", "/api/jobs/"+job.ID+"/report", nil, 200, &rep)
	if rep.Overall.N != 11 || rep.Overall.P95Change != 3 {
		t.Fatalf("expected P95Change=3 on recommended co-location run, got %+v", rep.Overall)
	}
}

func TestDatasetRebuildAndJobDeletion(t *testing.T) {
	source := &tempo.Source{URL: "http://fixture", Tenant: "pilot", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.Handler(12)}}}
	app := New(t.TempDir(), "", source, 4)
	call, wait := workflowRequests(t, app)

	// 1. Create initial dataset ds1 and downgrade its stored Engine to simulate legacy snapshot.
	var job struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 12, Query: "{}", Limit: 3}, 202, &job)
	wait(job.ID)
	ds1 := job.ID

	var stored Job
	if err := store.Read(filepath.Join(app.dir(ds1), "job.json"), &stored); err != nil {
		t.Fatal(err)
	}
	stored.Engine = "ttgs-5"
	if err := store.Write(filepath.Join(app.dir(ds1), "job.json"), stored); err != nil {
		t.Fatal(err)
	}

	// 2. Rebuild snapshot from saved traces without touching Tempo.
	call("POST", "/api/jobs/"+ds1+"/rebuild", map[string]any{"Label": "Rebuilt Pilot"}, 202, &job)
	wait(job.ID)
	ds2 := job.ID

	var rebuilt Job
	call("GET", "/api/jobs/"+ds2, nil, 200, &rebuilt)
	if rebuilt.State != "complete" || rebuilt.Engine != Version || rebuilt.Spec.SourceType != "rebuild" || rebuilt.Spec.SourceDataset != ds1 || rebuilt.Spec.ImportLabel != "Rebuilt Pilot" {
		t.Fatalf("unexpected rebuilt dataset job: %+v", rebuilt)
	}
	var idx2 Index
	call("GET", "/api/jobs/"+ds2+"/index", nil, 200, &idx2)
	if idx2.Ingestion.Fetched != 12 {
		t.Fatalf("expected 12 rebuilt traces, got %+v", idx2.Ingestion)
	}

	// 3. Create two simulation runs on ds1, delete one individually, then cascade-delete ds1.
	var runA, runB string
	for _, ms := range []int{2, 5} {
		call("POST", "/api/runs", map[string]any{
			"Dataset": ds1,
			"Scenario": map[string]any{
				"Name":  "Run",
				"Rules": []any{map[string]any{"Target": "db/test/shop//orders-main", "AdditionalRTTMS": ms}},
			},
		}, 202, &job)
		wait(job.ID)
		if runA == "" {
			runA = job.ID
		} else {
			runB = job.ID
		}
	}

	var delRes struct{ Deleted []string }
	call("DELETE", "/api/jobs/"+runA, nil, 200, &delRes)
	if len(delRes.Deleted) != 1 || delRes.Deleted[0] != runA {
		t.Fatalf("unexpected single run delete result: %+v", delRes)
	}
	call("GET", "/api/jobs/"+runA, nil, 404, nil)
	call("GET", "/api/jobs/"+runB, nil, 200, nil)

	call("DELETE", "/api/jobs/"+ds1, nil, 200, &delRes)
	if len(delRes.Deleted) != 2 {
		t.Fatalf("expected ds1 and dependent runB deleted, got %+v", delRes)
	}
	call("GET", "/api/jobs/"+ds1, nil, 404, nil)
	call("GET", "/api/jobs/"+runB, nil, 404, nil)

	// 4. Rebuilt snapshot ds2 and a new run on ds2 remain fully functional after ds1 is purged.
	call("POST", "/api/runs", map[string]any{
		"Dataset": ds2,
		"Scenario": map[string]any{
			"Name":  "Post-delete Run",
			"Rules": []any{map[string]any{"Target": "db/test/shop//orders-main", "AdditionalRTTMS": 3}},
		},
	}, 202, &job)
	wait(job.ID)
	var rep Report
	call("GET", "/api/jobs/"+job.ID+"/report", nil, 200, &rep)
	if rep.Overall.N != 11 || rep.Overall.P95Change != 120 {
		t.Fatalf("unexpected report on rebuilt snapshot after source deletion: %+v", rep.Overall)
	}
}
