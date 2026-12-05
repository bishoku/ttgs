package engine

import (
	"fmt"
	"math"
	"sort"
)

type Edge struct {
	Source, Target, Type              string
	Count, Errors, Traces, DurationNS int64
	DurationBuckets                   [9]int64
}
type Network struct {
	Before, After map[string]string
	RTT           map[string]map[string]float64
	DefaultDC     string `json:",omitempty"`
}
type Rule struct {
	Source, Target, Service, Direction string
	AdditionalRTTMS                    float64
	RTTMultiplier                      float64 `json:",omitempty"`
}
type Scenario struct {
	Name        string
	Rules       []Rule
	Network     *Network
	StrictAsync bool `json:",omitempty"`
	BestEffort  bool `json:",omitempty"`
}
type Match struct {
	Rule int
	NS   int64
}
type EdgeKey struct{ Source, Target, Type string }

func Key(c Call) EdgeKey { return EdgeKey{c.Source, c.Target, c.Type} }
func Catalog(m map[EdgeKey]*Edge, r Record) {
	seen := map[EdgeKey]bool{}
	for _, c := range r.Calls {
		k := Key(c)
		e := m[k]
		if e == nil {
			e = &Edge{Source: c.Source, Target: c.Target, Type: c.Type}
			m[k] = e
		}
		e.Count++
		if c.Failed {
			e.Errors++
		}
		if !seen[k] {
			e.Traces++
			seen[k] = true
		}
		e.DurationNS += c.Duration
		thresholds := [...]int64{1e6, 5e6, 10e6, 25e6, 50e6, 100e6, 500e6, 1e9}
		bucket := sort.Search(len(thresholds), func(i int) bool { return c.Duration <= thresholds[i] })
		e.DurationBuckets[bucket]++
	}
}
func Edges(m map[EdgeKey]*Edge) []Edge {
	out := []Edge{}
	for _, e := range m {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		return a.Type < b.Type
	})
	return out
}
func validMS(v float64) bool { return v >= 0 && v <= 86400000 && !math.IsNaN(v) }
func CompileRules(s Scenario, edges []Edge, catalogIDs ...string) (map[EdgeKey]Match, error) {
	ids := map[string]bool{}
	for _, id := range catalogIDs {
		ids[id] = true
	}
	for _, e := range edges {
		ids[e.Source] = true
		ids[e.Target] = true
	}
	for i, r := range s.Rules {
		if !validMS(r.AdditionalRTTMS) {
			return nil, fmt.Errorf("rule %d: RTT must be finite milliseconds in [0,86400000]", i)
		}
		if math.IsNaN(r.RTTMultiplier) || r.RTTMultiplier < 0 || r.RTTMultiplier > 100 {
			return nil, fmt.Errorf("rule %d: RTT multiplier must be in [0,100]", i)
		}
		for _, id := range []string{r.Source, r.Target, r.Service} {
			if id != "" && !ids[id] {
				return nil, fmt.Errorf("rule %d: unknown identity %s", i, id)
			}
		}
		if r.Service != "" {
			if r.Target != "" || r.Source != "" || (r.Direction != "inbound" && r.Direction != "outbound" && r.Direction != "both") {
				return nil, fmt.Errorf("rule %d: invalid service direction", i)
			}
		} else if r.Target == "" || r.Direction != "" {
			return nil, fmt.Errorf("rule %d: target required", i)
		}
	}
	out := map[EdgeKey]Match{}
	for _, e := range edges {
		k := EdgeKey{e.Source, e.Target, e.Type}
		priority := 0
		matches := map[int]int{}
		for i, r := range s.Rules {
			p := 0
			switch {
			case r.Service != "":
				if (r.Service == e.Source && r.Direction != "inbound") || (r.Service == e.Target && r.Direction != "outbound") {
					p = 1
				}
			case r.Target == e.Target:
				if r.Source == e.Source {
					p = 2
				} else if r.Source == "" {
					p = 1
				}
			}
			if p == 0 {
				continue
			}
			matches[p]++
			if matches[p] > 1 {
				return nil, fmt.Errorf("equal priority rules overlap on %s -> %s", e.Source, e.Target)
			}
			if p > priority {
				mult := r.RTTMultiplier
				if mult == 0 {
					mult = 1
				}
				out[k] = Match{i, int64(math.Round(r.AdditionalRTTMS * mult * 1e6))}
				priority = p
			}
		}
		if priority == 0 && s.Network != nil {
			resolve := func(m, fallback map[string]string, id string) string {
				if m != nil && m[id] != "" {
					return m[id]
				}
				if fallback != nil && fallback[id] != "" {
					return fallback[id]
				}
				return s.Network.DefaultDC
			}
			lookup := func(m, fallback map[string]string) (float64, bool) {
				a := resolve(m, fallback, e.Source)
				b := resolve(m, fallback, e.Target)
				if a == "" || b == "" {
					return 0, false
				}
				v, ok := s.Network.RTT[a][b]
				return v, ok && validMS(v)
			}
			a, ok := lookup(s.Network.Before, nil)
			b, ok2 := lookup(s.Network.After, s.Network.Before)
			if !ok || !ok2 {
				return nil, fmt.Errorf("invalid placement or RTT for %s -> %s", e.Source, e.Target)
			}
			if deltaNS := int64(math.Round((b - a) * 1e6)); deltaNS != 0 {
				out[k] = Match{-1, deltaNS}
			}
		}
	}
	return out, nil
}

type Outcome struct {
	Baseline, Simulated Replay
	Hits                map[int]int
	AsyncHits           map[int]int `json:",omitempty"`
	UncertainHits       map[int]int `json:",omitempty"`
	Applied             map[string]Match
}

func Simulate(r Record, d DAG, rules map[EdgeKey]Match) Outcome {
	o := Outcome{Baseline: d.Replay(nil), Hits: map[int]int{}, Applied: map[string]Match{}}
	layer := map[string]int64{}
	async := map[string]bool{}
	uncertain := map[string]bool{}
	for _, id := range d.AsyncCalls {
		async[id] = true
	}
	for _, id := range d.UncertainCalls {
		uncertain[id] = true
	}
	for _, c := range r.Calls {
		if m, ok := rules[Key(c)]; ok {
			if async[c.ID] {
				if o.AsyncHits == nil {
					o.AsyncHits = map[int]int{}
				}
				o.AsyncHits[m.Rule]++
				continue
			}
			if uncertain[c.ID] {
				if o.UncertainHits == nil {
					o.UncertainHits = map[int]int{}
				}
				o.UncertainHits[m.Rule]++
				continue
			}
			o.Hits[m.Rule]++
			o.Applied[c.ID] = m
			layer[c.ID] = m.NS
		}
	}
	o.Simulated = d.Replay(layer)
	return o
}
