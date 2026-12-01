package api

import (
	"net/http"
	"slices"
	"testing"

	"ttgs/internal/fixture"
	"ttgs/internal/model"
	"ttgs/internal/tempo"
)

// The reference reads only raw root and DB span timestamps. In this cohort,
// each wait is either one serial call or a group of calls starting together.
func TestEndpointPercentileRanking(t *testing.T) {
	const count = 40
	const rttMS = 3
	type observations struct{ baseline, scenario, delta []int64 }
	groups := map[string]*observations{}
	for i := 0; i < count; i++ {
		trace := fixture.RankingTrace(i)
		var endpoint string
		var rootNS int64
		waits := map[int64]bool{}
		for _, batch := range trace.Batches {
			for _, scope := range batch.Scopes {
				for _, s := range scope.Spans {
					if s.Parent == "" {
						endpoint = model.Get(s.Attributes, "http.route")
						rootNS = s.End - s.Start
					}
					if model.Get(s.Attributes, "db.namespace") == "orders-main" {
						waits[s.Start] = true
					}
				}
			}
		}
		key := "test/shop/gateway · " + endpoint
		if groups[key] == nil {
			groups[key] = new(observations)
		}
		data := groups[key]
		delta := int64(len(waits)) * rttMS * 1_000_000
		data.baseline = append(data.baseline, rootNS)
		data.scenario = append(data.scenario, rootNS+delta)
		data.delta = append(data.delta, delta)
	}
	source := &tempo.Source{URL: "http://fixture", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.TraceHandler(count, fixture.RankingTrace)}}}
	app := New(t.TempDir(), "", source, 4)
	call, wait := workflowRequests(t, app)
	var job struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + count, Query: "{}", Limit: 5}, 202, &job)
	wait(job.ID)
	call("POST", "/api/runs", map[string]any{"Dataset": job.ID, "Scenario": map[string]any{"Rules": []any{map[string]any{"Target": "db/test/shop//orders-main", "AdditionalRTTMS": rttMS}}}}, 202, &job)
	wait(job.ID)
	var report Report
	call("GET", "/api/jobs/"+job.ID+"/report", nil, 200, &report)
	if report.Overall.N != count || len(report.Endpoints) != 2 {
		t.Fatal("unexpected cohort", report.Overall.N, len(report.Endpoints))
	}
	names := []string{"test/shop/gateway · /tail", "test/shop/gateway · /steady"}
	for i, row := range report.Endpoints {
		if row.Name != names[i] || row.Stats.N != 20 {
			t.Fatalf("rank %d: %s (n=%d)", i+1, row.Name, row.Stats.N)
		}
		raw := groups[row.Name]
		// For twenty equally weighted traces, nearest-rank p50 and p95 are
		// the tenth and nineteenth observations of each sorted distribution.
		quantiles := func(v []int64) [2]float64 {
			slices.Sort(v)
			return [2]float64{float64(v[9]) / 1e6, float64(v[18]) / 1e6}
		}
		b, s, d := quantiles(raw.baseline), quantiles(raw.scenario), quantiles(raw.delta)
		stats := row.Stats
		if [2]float64{stats.Baseline.P50, stats.Baseline.P95} != b ||
			[2]float64{stats.Simulated.P50, stats.Simulated.P95} != s ||
			[2]float64{stats.Delta.P50, stats.Delta.P95} != d || stats.P95Change != s[1]-b[1] {
			t.Fatalf("%s: raw quantiles %v %v %v, API %+v", row.Name, b, s, d, stats)
		}
		change := [2]float64{s[0] - b[0], stats.P95Change}
		golden := [][2]float64{{3, 120}, {120, 3}}
		if change != golden[i] {
			t.Fatalf("%s: got %v, want %v", row.Name, change, golden[i])
		}
		t.Logf("%s baseline %v ms, scenario %v ms, individual deltas %v ms", row.Name, b, s, d)
	}
}
