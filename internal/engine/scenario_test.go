package engine

import (
	"testing"
	"ttgs/internal/fixture"
)

func TestGoldenRTT(t *testing.T) {
	cases := []struct {
		i           int
		typ, target string
		ms, want    int64
	}{
		{0, "db", "", 3, 120}, {1, "db", "", 3, 3}, {2, "db", "", 3, 24},
		{3, "rpc", "", 5, 15}, {4, "rpc", "", 5, 5}, {5, "rpc", "", 5, 10},
		{6, "rpc", "", 5, 5}, {7, "rpc", "test/shop/stock", 5, 0},
		{8, "rpc", "test/shop/stock", 30, 20}, {9, "rpc", "", 5, 0},
		{10, "rpc", "", 5, 0}, {0, "db", "", 0, 0},
		// New ttgs-6 realistic clock-skew, unannotated parallel, async isolation, and recovered root shapes:
		{12, "db", "db/test/shop//orders-main", 3, 9},
		{13, "db", "db/test/shop/pg-finance/ledger-db", 3, 21},
		{14, "db", "db/test/shop//orders-main", 3, 6},
		{15, "db", "db/test/shop//orders-main", 3, 9},
		{16, "db", "db/test/shop/pg-inventory/inventory-db", 3, 9},
		{17, "db", "db/test/shop/pg-inventory/inventory-db", 3, 0},
		{17, "db", "db/test/shop/pg-inventory/inventory-db", 5, 10},
		{18, "db", "db/test/shop//orders-main", 3, 9},
		{19, "db", "db/test/shop/pg-finance/ledger-db", 3, 12},
		{20, "db", "db/test/shop//orders-main", 3, 6},
		{21, "db", "db/test/shop//orders-main", 3, 3},
		{22, "db", "db/test/shop//orders-main", 3, 9},
		{23, "db", "db/test/shop/pg-gateway/gateway-db", 3, 6},
		{23, "db", "db/test/shop/pg-identity/identity-db", 3, 9},
	}
	for _, c := range cases {
		r := Normalize(fixture.Make(c.i))
		d := Compile(r)
		rules := map[EdgeKey]Match{}
		for _, v := range r.Calls {
			if v.Type == c.typ && (c.target == "" || v.Target == c.target) {
				rules[Key(v)] = Match{0, c.ms * 1e6}
			}
		}
		o := Simulate(r, d, rules)
		if v := o.Simulated.NS - o.Baseline.NS; v != c.want*1e6 {
			t.Fatal(c, v)
		}
	}
}
func TestRulePrecedence(t *testing.T) {
	edges := []Edge{{Source: "a", Target: "b", Type: "db"}}
	r := Rule{Target: "b", AdditionalRTTMS: 3}
	s := Scenario{Rules: []Rule{r, {Source: "a", Target: "b", AdditionalRTTMS: 5}}}
	m, e := CompileRules(s, edges)
	if e != nil || m[EdgeKey{"a", "b", "db"}].NS != 5e6 {
		t.Fatal(m, e)
	}
	s.Rules = append(s.Rules, r)
	if _, e = CompileRules(s, edges); e == nil {
		t.Fatal("overlap")
	}
}

func TestServiceRuleIncludesOutboundDBAndPrecedence(t *testing.T) {
	r := Normalize(fixture.Make(0)) // serial-db: gateway -> orders (rpc) + 40x orders -> orders-main (db), baseline 180ms
	d := Compile(r)
	m := map[EdgeKey]*Edge{}
	Catalog(m, r)
	edges := Edges(m)

	cases := []struct {
		name  string
		rules []Rule
		want  int64
	}{
		{
			name:  "both includes inbound rpc and outbound db",
			rules: []Rule{{Service: "test/shop/orders", Direction: "both", AdditionalRTTMS: 3}},
			want:  123e6,
		},
		{
			name:  "outbound hits 40 db calls",
			rules: []Rule{{Service: "test/shop/orders", Direction: "outbound", AdditionalRTTMS: 3}},
			want:  120e6,
		},
		{
			name:  "inbound hits 1 rpc call",
			rules: []Rule{{Service: "test/shop/orders", Direction: "inbound", AdditionalRTTMS: 3}},
			want:  3e6,
		},
		{
			name: "pair rule overrides service rule on colocated db",
			rules: []Rule{
				{Service: "test/shop/orders", Direction: "both", AdditionalRTTMS: 3},
				{Source: "test/shop/orders", Target: "db/test/shop//orders-main", AdditionalRTTMS: 0},
			},
			want: 3e6,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compiled, err := CompileRules(Scenario{Rules: tc.rules}, edges)
			if err != nil {
				t.Fatalf("CompileRules: %v", err)
			}
			out := Simulate(r, d, compiled)
			if got := out.Simulated.NS - out.Baseline.NS; got != tc.want {
				t.Fatalf("delta = %d ns, want %d ns", got, tc.want)
			}
		})
	}
}

func TestRTTMultiplierAndBestEffortUncertain(t *testing.T) {
	r := Normalize(fixture.PartialResponseTrace(0))
	d := Compile(r)
	catalogCall := r.Calls[1] // inside orphan branch ("catalog")
	dbCall := r.Calls[0]      // synchronous DB inside root
	rules := map[EdgeKey]Match{
		Key(dbCall):      {Rule: 0, NS: 6e6}, // e.g. 3ms * 2 multiplier
		Key(catalogCall): {Rule: 0, NS: 6e6},
	}
	if reason := d.ScenarioReasonWithMode(r, rules, false, false); reason != "uncertain-response-dependency" {
		t.Fatalf("strict default should reject uncertain call, got %q", reason)
	}
	if reason := d.ScenarioReasonWithMode(r, rules, false, true); reason != "" {
		t.Fatalf("best-effort should allow connected simulation, got %q", reason)
	}
	o := Simulate(r, d, rules)
	if o.Simulated.NS-o.Baseline.NS != 6e6 || o.UncertainHits[0] != 1 {
		t.Fatalf("expected +6ms on connected call and 1 UncertainHit, got delta=%d uncertain=%v", o.Simulated.NS-o.Baseline.NS, o.UncertainHits)
	}
}
