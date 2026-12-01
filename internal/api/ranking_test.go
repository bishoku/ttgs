package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"ttgs/internal/fixture"
	"ttgs/internal/model"
	"ttgs/internal/tempo"
)

func TestEndpointPercentileRanking(t *testing.T) {
	checkEndpointRanking(t, 40, fixture.RankingTrace, "/tail")
}

func TestRarePathP95Threshold(t *testing.T) {
	for _, tc := range []struct {
		rare  int
		first string
	}{
		{4, "/steady"}, {5, "/steady"}, {6, "/tail"},
	} {
		t.Run(fmt.Sprintf("%d_percent", tc.rare), func(t *testing.T) {
			makeTrace := func(i int) model.Trace {
				// Alternate endpoints; replace one more paired slot at each step.
				return fixture.RankingTraceWithRarePath(i, i/2 >= 100-tc.rare)
			}
			checkEndpointRanking(t, 200, makeTrace, tc.first)
		})
	}
}

// The reference reads only raw root and DB span timestamps. In this cohort,
// each wait is either one serial call or a group of calls starting together.
func checkEndpointRanking(t *testing.T, count int, makeTrace func(int) model.Trace, first string) {
	t.Helper()
	const rttMS = 3
	type observations struct{ baseline, scenario, delta []int64 }
	groups := map[string]*observations{}
	for i := 0; i < count; i++ {
		trace := makeTrace(i)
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
	source := &tempo.Source{URL: "http://fixture", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.TraceHandler(count, makeTrace)}}}
	app := New(t.TempDir(), "", source, 4)
	call, wait := workflowRequests(t, app)
	var job struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + int64(count), Query: "{}", Limit: 5}, 202, &job)
	wait(job.ID)
	call("POST", "/api/runs", map[string]any{"Dataset": job.ID, "Scenario": map[string]any{"Rules": []any{map[string]any{"Target": "db/test/shop//orders-main", "AdditionalRTTMS": rttMS}}}}, 202, &job)
	wait(job.ID)
	var report Report
	call("GET", "/api/jobs/"+job.ID+"/report", nil, 200, &report)
	if report.Overall.N != count || len(report.Endpoints) != 2 {
		t.Fatal("unexpected cohort", report.Overall.N, len(report.Endpoints))
	}
	names := []string{"/tail", "/steady"}
	if first == "/steady" {
		names[0], names[1] = names[1], names[0]
	}
	for i, row := range report.Endpoints {
		if row.Name != "test/shop/gateway · "+names[i] || row.Stats.N != count/2 {
			t.Fatalf("rank %d: %s (n=%d)", i+1, row.Name, row.Stats.N)
		}
		raw := groups[row.Name]
		// Nearest rank for equally weighted observations, converted to ms.
		quantiles := func(v []int64) [2]float64 {
			slices.Sort(v)
			return [2]float64{float64(v[(50*len(v)+99)/100-1]) / 1e6, float64(v[(95*len(v)+99)/100-1]) / 1e6}
		}
		b, s, d := quantiles(raw.baseline), quantiles(raw.scenario), quantiles(raw.delta)
		stats := row.Stats
		if [2]float64{stats.Baseline.P50, stats.Baseline.P95} != b ||
			[2]float64{stats.Simulated.P50, stats.Simulated.P95} != s ||
			[2]float64{stats.Delta.P50, stats.Delta.P95} != d || stats.P95Change != s[1]-b[1] {
			t.Fatalf("%s: raw quantiles %v %v %v, API %+v", row.Name, b, s, d, stats)
		}
		change := [2]float64{s[0] - b[0], stats.P95Change}
		wantMedian := 3.0
		if names[i] == "/steady" {
			wantMedian = 120
		}
		wantP95 := 3.0
		if i == 0 {
			wantP95 = 120
		}
		golden := [2]float64{wantMedian, wantP95}
		if change != golden {
			t.Fatalf("%s: got %v, want %v", row.Name, change, golden)
		}
		t.Logf("%s baseline %v ms, scenario %v ms, individual deltas %v ms", row.Name, b, s, d)
	}
}
