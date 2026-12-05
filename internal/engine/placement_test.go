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

func TestRecommendColocationOrdersServiceAndUnknownExclusion(t *testing.T) {
	var cases []TraceCase
	edgeMap := map[EdgeKey]*Edge{}
	nodeSet := map[string]bool{}
	for i := 0; i < len(fixture.Cases); i++ {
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
		nodeSet[e.Source] = true
		nodeSet[e.Target] = true
	}
	var nodes []string
	for n := range nodeSet {
		nodes = append(nodes, n)
	}

	assertNoUnknown := func(p ColocationPlan) {
		for _, st := range p.Steps {
			for _, id := range append(append([]string{}, st.Moved...), st.Added...) {
				if id == "unknown" {
					t.Fatalf("synthetic 'unknown' must never be moved/added: %+v", st)
				}
			}
		}
	}

	// 1. Anchor = orders microservice, DB co-location allowed: orders-main should co-move.
	planOpen, err := RecommendColocation(ColocationRequest{
		Anchors:         []string{"test/shop/orders"},
		AdditionalRTTMS: 3,
		MaxAdditions:    5,
		PinEntries:      true,
		PinOtherDBs:     false,
	}, edges, nodes, cases)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUnknown(planOpen)
	step0 := planOpen.Steps[0]
	if step0.WorstEndpointP95 != 123 {
		t.Fatalf("step 0 WorstEndpointP95 = %g (%s), want 123", step0.WorstEndpointP95, step0.WorstEndpoint)
	}
	rec := planOpen.Steps[planOpen.RecommendedStep]
	t.Logf("planOpen rec step=%d moved=%v P95Change=%g WorstEP=%s (%g) Red=%.2f%%",
		planOpen.RecommendedStep, rec.Moved, rec.Stats.P95Change, rec.WorstEndpoint, rec.WorstEndpointP95, rec.ReductionPct)
	if rec.WorstEndpointP95 > 6 || rec.ReductionPct <= 80 {
		t.Fatalf("recommended WorstEndpointP95=%g (%s) ReductionPct=%g, want <=6 and >80%% reduction", rec.WorstEndpointP95, rec.WorstEndpoint, rec.ReductionPct)
	}
	foundDB := false
	for _, id := range rec.Moved {
		if id == "db/test/shop//orders-main" {
			foundDB = true
		}
	}
	if !foundDB {
		t.Fatalf("expected db/test/shop//orders-main in moved set: %v", rec.Moved)
	}

	// 2. Anchor = orders microservice, PinOtherDBs = true: unknown must NOT be suggested,
	//    and orders-main must appear as a pinned blocker with unlock metrics.
	planLocked, err := RecommendColocation(ColocationRequest{
		Anchors:         []string{"test/shop/orders"},
		AdditionalRTTMS: 3,
		MaxAdditions:    5,
		PinEntries:      true,
		PinOtherDBs:     true,
	}, edges, nodes, cases)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUnknown(planLocked)
	if planLocked.RecommendedStep != 0 {
		t.Fatalf("expected RecommendedStep=0 when orders-main is pinned, got %d (%+v)", planLocked.RecommendedStep, planLocked.Steps)
	}
	var blocker *PinnedBlocker
	for i := range planLocked.Blockers {
		if planLocked.Blockers[i].Service == "db/test/shop//orders-main" {
			blocker = &planLocked.Blockers[i]
			break
		}
	}
	if blocker == nil {
		t.Fatalf("expected db/test/shop//orders-main in planLocked.Blockers, got %+v", planLocked.Blockers)
	}
	t.Logf("planLocked recStep=%d blocker=%+v", planLocked.RecommendedStep, *blocker)
	if blocker.Kind != "db" || blocker.ReductionPct <= 80 || blocker.UnlockWorstEP >= 15 {
		t.Fatalf("unexpected blocker metrics: %+v", *blocker)
	}
}
