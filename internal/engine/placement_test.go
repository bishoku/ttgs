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
	if rec.WorstEndpointP95 > 20 || rec.ReductionPct <= 70 {
		t.Fatalf("recommended WorstEndpointP95=%g (%s) ReductionPct=%g, want <=20 and >70%% reduction", rec.WorstEndpointP95, rec.WorstEndpoint, rec.ReductionPct)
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
	if blocker.Kind != "db" || blocker.ReductionPct <= 70 || blocker.UnlockWorstEP >= 25 {
		t.Fatalf("unexpected blocker metrics: %+v", *blocker)
	}
}

func TestMockTopologyRealismAndSharedDBColocation(t *testing.T) {
	var cases []TraceCase
	edgeMap := map[EdgeKey]*Edge{}
	nodeSet := map[string]bool{}
	multiRPCTraces := 0
	multiDBTraces := 0

	for i := 0; i < len(fixture.Cases); i++ {
		r := Normalize(fixture.Make(i))
		d := Compile(r)
		Catalog(edgeMap, r)
		for _, s := range r.Spans {
			nodeSet[s.Service] = true
		}
		edgeCounts := map[EdgeKey]int{}
		for _, c := range r.Calls {
			edgeCounts[Key(c)]++
		}
		hasMultiRPC, hasMultiDB := false, false
		for k, cnt := range edgeCounts {
			if cnt >= 2 && k.Type == "rpc" {
				hasMultiRPC = true
			}
			if cnt >= 2 && k.Type == "db" {
				hasMultiDB = true
			}
		}
		if hasMultiRPC {
			multiRPCTraces++
		}
		if hasMultiDB {
			multiDBTraces++
		}
		if d.Reason == "" {
			cases = append(cases, TraceCase{Record: r, DAG: d, Weight: 1})
		}
	}
	if multiRPCTraces < 4 {
		t.Fatalf("expected >=4 traces with n>=2 calls on the same RPC edge, got %d", multiRPCTraces)
	}
	if multiDBTraces < 10 {
		t.Fatalf("expected >=10 traces with n>=2 calls on the same DB edge, got %d", multiDBTraces)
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

	dbCallers := map[string]map[string]bool{}
	svcDBCount := map[string]int{}
	auditCallers := map[string]bool{}
	for _, e := range edges {
		if e.Type == "db" {
			if e.Source == "test/shop/gateway" && e.Target != "db/test/shop/pg-gateway/gateway-db" {
				t.Fatalf("gateway must only access gateway-db, got edge %+v", e)
			}
			if e.Target == "db/test/shop//orders-main" && e.Source != "test/shop/orders" {
				t.Fatalf("orders-main must only be accessed by orders, got edge %+v", e)
			}
			if dbCallers[e.Target] == nil {
				dbCallers[e.Target] = map[string]bool{}
			}
			dbCallers[e.Target][e.Source] = true
			svcDBCount[e.Source]++
		}
		if e.Type == "rpc" && e.Target == "test/shop/audit" && e.Source != "unknown" {
			auditCallers[e.Source] = true
		}
	}

	for _, svc := range fixture.Services {
		full := "test/shop/" + svc
		if svcDBCount[full] == 0 {
			t.Fatalf("service %s has no DB access", full)
		}
	}
	if len(auditCallers) < 5 {
		t.Fatalf("expected >=5 caller services to test/shop/audit, got %v", auditCallers)
	}

	assertCallers := func(db string, want ...string) {
		got := dbCallers[db]
		if len(got) != len(want) {
			t.Fatalf("%s callers = %v, want %v", db, got, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Fatalf("%s missing caller %s in %v", db, w, got)
			}
		}
	}
	assertCallers("db/test/shop/pg-gateway/gateway-db", "test/shop/gateway")
	assertCallers("db/test/shop//orders-main", "test/shop/orders")
	assertCallers("db/test/shop/pg-identity/identity-db", "test/shop/identity")
	assertCallers("db/test/shop/pg-shipping/shipping-db", "test/shop/shipping")
	assertCallers("db/test/shop/ch-audit/audit-db", "test/shop/audit")
	assertCallers("db/test/shop/redis-cache/catalog-cache", "test/shop/catalog")
	assertCallers("db/test/shop/pg-inventory/inventory-db", "test/shop/catalog", "test/shop/stock")
	assertCallers("db/test/shop/pg-finance/ledger-db", "test/shop/payment", "test/shop/ledger", "test/shop/risk")

	// Shared inventory-db co-location should move stock with PinOtherDBs=true,
	// and flag catalog/cache balance cleanly; with PinOtherDBs=false or higher invDB calls, check exact group.
	invPlan, err := RecommendColocation(ColocationRequest{
		Anchors:         []string{"db/test/shop/pg-inventory/inventory-db"},
		AdditionalRTTMS: 3,
		MaxAdditions:    5,
		PinEntries:      true,
		PinOtherDBs:     false,
	}, edges, nodes, cases)
	if err != nil {
		t.Fatal(err)
	}
	invMoved := map[string]bool{}
	for _, id := range invPlan.Steps[invPlan.RecommendedStep].Moved {
		invMoved[id] = true
	}
	t.Logf("invPlan rec moved=%v red=%.2f%%", invPlan.Steps[invPlan.RecommendedStep].Moved, invPlan.Steps[invPlan.RecommendedStep].ReductionPct)
	if !invMoved["test/shop/stock"] {
		t.Fatalf("expected stock to co-move with inventory-db, got %v", invPlan.Steps[invPlan.RecommendedStep].Moved)
	}

	// Shared ledger-db co-location should recommend moving finance services.
	finPlan, err := RecommendColocation(ColocationRequest{
		Anchors:         []string{"db/test/shop/pg-finance/ledger-db"},
		AdditionalRTTMS: 3,
		MaxAdditions:    5,
		PinEntries:      true,
		PinOtherDBs:     true,
	}, edges, nodes, cases)
	if err != nil {
		t.Fatal(err)
	}
	finMoved := map[string]bool{}
	for _, id := range finPlan.Steps[finPlan.RecommendedStep].Moved {
		finMoved[id] = true
	}
	t.Logf("finPlan rec moved=%v red=%.2f%%", finPlan.Steps[finPlan.RecommendedStep].Moved, finPlan.Steps[finPlan.RecommendedStep].ReductionPct)
	if !finMoved["test/shop/payment"] || !finMoved["test/shop/ledger"] {
		t.Fatalf("expected payment and ledger to co-move with ledger-db, got %v", finPlan.Steps[finPlan.RecommendedStep].Moved)
	}
}
