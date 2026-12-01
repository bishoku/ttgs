package engine

import (
	"testing"
	"ttgs/internal/fixture"
)

func TestCriticalPathImpactGolden(t *testing.T) {
	const ms int64 = 1_000_000
	cases := []struct {
		name                                   string
		shape                                  int
		target                                 string
		delay, delta, matched, added, headroom int64
		charges                                int
		changed, tie                           bool
	}{
		{"serial DB", 0, "db/test/shop//orders-main", 3 * ms, 120 * ms, 120 * ms, 120 * ms, 0, 40, false, false},
		{"parallel DB", 1, "db/test/shop//orders-main", 3 * ms, 3 * ms, 30 * ms, 3 * ms, 0, 1, false, true},
		{"eight barriers", 2, "db/test/shop//orders-main", 3 * ms, 24 * ms, 120 * ms, 24 * ms, 0, 8, false, true},
		{"one ns below threshold", 8, "test/shop/stock", 10*ms - 1, 0, 10*ms - 1, 0, 0, 0, false, false},
		{"at threshold", 8, "test/shop/stock", 10 * ms, 0, 10 * ms, 10 * ms, 10 * ms, 1, true, true},
		{"one ns over threshold", 8, "test/shop/stock", 10*ms + 1, 1, 10*ms + 1, 10*ms + 1, 10 * ms, 1, true, false},
		{"zero RTT", 8, "test/shop/stock", 0, 0, 0, 0, 0, 0, false, false},
		{"detached RPC", 9, "test/shop/audit", 30 * ms, 0, 30 * ms, 0, 0, 0, false, false},
		{"new critical branch", 8, "test/shop/stock", 30 * ms, 20 * ms, 30 * ms, 30 * ms, 10 * ms, 1, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Normalize(fixture.Make(tc.shape))
			dag := Compile(r)
			rules := make(map[EdgeKey]Match)
			for _, c := range r.Calls {
				if c.Target == tc.target {
					rules[Key(c)] = Match{Rule: 2, NS: tc.delay}
				}
			}
			o := Simulate(r, dag, rules)
			got := ExplainPathImpact(dag, o)
			if got.RootDeltaNS != tc.delta || got.MatchedRTTNS != tc.matched || got.PathAddedNS != tc.added || got.PathHeadroomNS != tc.headroom || got.PathChanged != tc.changed || got.ScenarioHasTies != tc.tie || len(got.Contributions) != tc.charges {
				t.Fatalf("unexpected impact %+v", got)
			}
			var sum int64
			for _, c := range got.Contributions {
				if c.Rule != 2 || c.Invocation == "" {
					t.Fatalf("invalid invocation %+v", c)
				}
				sum += c.AddedNS
			}
			if sum-got.PathHeadroomNS != got.RootDeltaNS {
				t.Fatalf("unreconciled root delta %+v", got)
			}
		})
	}
}
