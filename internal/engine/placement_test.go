package engine

import (
	"math"
	"testing"
	"ttgs/internal/fixture"
)

func TestNetworkNegativeDeltaAndPartialPlacement(t *testing.T) {
	edges := []Edge{
		{Source: "test/shop/gateway", Target: "test/shop/orders", Type: "rpc", Count: 1},
		{Source: "test/shop/orders", Target: "db/test/shop//orders-main", Type: "db", Count: 40},
	}
	// Scenario: orders was already in dc2 while gateway and orders-main were in dc1;
	// moving orders to dc1 eliminates RTT between gateway<->orders and orders<->orders-main.
	sc := Scenario{
		Name: "Co-locate back to dc1",
		Network: &Network{
			DefaultDC: "dc1",
			Before:    map[string]string{"test/shop/orders": "dc2"},
			After:     map[string]string{"test/shop/orders": "dc1"},
			RTT: map[string]map[string]float64{
				"dc1": {"dc1": 0, "dc2": 3},
				"dc2": {"dc1": 3, "dc2": 0},
			},
		},
	}
	rules, err := CompileRules(sc, edges)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range edges {
		if got := rules[EdgeKey{e.Source, e.Target, e.Type}].NS; got != -3e6 {
			t.Fatalf("%s -> %s: got %d ns, want -3000000", e.Source, e.Target, got)
		}
	}
	r := Normalize(fixture.Make(0)) // serial-db: 1 rpc + 40 db (each db 3ms, root 180ms)
	d := Compile(r)
	o := Simulate(r, d, rules)
	// 1 RPC (-3ms) + 40 DB (each 3ms reduced by 3ms -> 0ms = -120ms) => 180 - 123 = 57ms
	if o.Baseline.NS != 180e6 || o.Simulated.NS != 57e6 {
		t.Fatalf("expected 180ms -> 57ms with negative RTT delta, got %d -> %d", o.Baseline.NS, o.Simulated.NS)
	}
}

func TestRecommendColocation(t *testing.T) {
	var cases []TraceCase
	edgeMap := map[EdgeKey]*Edge{}
	nodeSet := map[string]bool{}
	for i := 0; i < 12; i++ {
		r := Normalize(fixture.Make(i))
		d := Compile(r)
		Catalog(edgeMap, r)
		for _, s := range r.Spans {
			nodeSet[s.Service] = true
		}
		if d.Reason == "" {
			cases = append(cases, TraceCase{Record: r, DAG: d, Weight: 1})
		}
	}
	edges := Edges(edgeMap)
	for _, e := range edges {
		nodeSet[e.Target] = true
	}
	var nodes []string
	for n := range nodeSet {
		nodes = append(nodes, n)
	}

	plan, err := RecommendColocation(ColocationRequest{
		Anchors:         []string{"db/test/shop//orders-main"},
		AdditionalRTTMS: 3,
		MaxAdditions:    4,
		PinEntries:      true,
		PinOtherDBs:     true,
	}, edges, nodes, cases)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) < 2 {
		t.Fatalf("expected at least 2 colocation steps, got %+v", plan.Steps)
	}
	step0 := plan.Steps[0]
	rec := plan.Steps[plan.RecommendedStep]
	if step0.Stats.P95Change != 120 {
		t.Fatalf("step 0 (DB only) P95Change = %g, want 120", step0.Stats.P95Change)
	}
	if rec.Stats.P95Change != 3 || rec.ReductionPct <= 80 {
		t.Fatalf("recommended step P95Change=%g ReductionPct=%g, want P95Change=3 and >80%% reduction", rec.Stats.P95Change, rec.ReductionPct)
	}
	foundOrders := false
	for _, id := range rec.Moved {
		if id == "test/shop/orders" {
			foundOrders = true
		}
	}
	if !foundOrders {
		t.Fatalf("expected test/shop/orders in recommended moved set: %v", rec.Moved)
	}
	// Ensure recommended Scenario compiles cleanly for full run execution.
	if _, err := CompileRules(rec.Scenario, edges, nodes...); err != nil || math.IsNaN(rec.ReductionPct) {
		t.Fatalf("recommended scenario invalid: %v", err)
	}
}
