package engine

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

type ColocationRequest struct {
	Anchors         []string
	AdditionalRTTMS float64
	MaxAdditions    int
	PinEntries      bool
	PinOtherDBs     bool
	PinnedStay      []string
}

type TraceCase struct {
	Record Record
	DAG    DAG
	Weight float64
}

type ColocationStep struct {
	Step             int
	Moved            []string
	Added            []string
	Stats            Stats
	WorstEndpoint    string
	WorstEndpointP95 float64
	SlowedTraces     int
	CrossDCCalls     int64
	ReductionPct     float64
	Scenario         Scenario
}

type PinnedBlocker struct {
	Service       string
	Kind          string
	Reason        string
	CrossCalls    int64
	UnlockP95     float64
	UnlockMean    float64
	UnlockWorstEP float64
	ReductionPct  float64
}

type CandidateCoupling struct {
	Service       string
	CallsToMoved  int64
	CallsToStay   int64
	SoloMeanDelta float64
	SoloP95Change float64
	Status        string
	Note          string
}

type ColocationPlan struct {
	Anchors         []string
	AdditionalRTTMS float64
	SampledTraces   int
	TotalEligible   int
	RecommendedStep int
	Steps           []ColocationStep
	Candidates      []CandidateCoupling
	Blockers        []PinnedBlocker `json:",omitempty"`
}

func isSyntheticIdentity(id string) bool {
	t := strings.TrimSpace(id)
	return t == "" || t == "unknown" || strings.HasSuffix(t, "/unknown")
}

type compiledCase struct {
	rec      Record
	dag      DAG
	baseNS   int64
	weight   float64
	fgCalls  []Call
	uncert   map[string]bool
	block    int64
	endpoint string
	service  string
}

// RecommendColocation evaluates moving anchor services/DBs to a target datacenter
// and finds the sequence of co-located services that minimizes weighted latency overhead.
func RecommendColocation(req ColocationRequest, edges []Edge, nodes []string, cases []TraceCase) (ColocationPlan, error) {
	if len(req.Anchors) == 0 {
		return ColocationPlan{}, fmt.Errorf("at least one anchor service or database is required")
	}
	if !validMS(req.AdditionalRTTMS) || req.AdditionalRTTMS <= 0 {
		return ColocationPlan{}, fmt.Errorf("additional RTT must be positive milliseconds")
	}
	maxAdd := req.MaxAdditions
	if maxAdd <= 0 {
		maxAdd = 5
	}
	if maxAdd > 15 {
		maxAdd = 15
	}

	known := map[string]bool{}
	for _, n := range nodes {
		known[n] = true
	}
	for _, e := range edges {
		known[e.Source] = true
		known[e.Target] = true
	}
	anchorSet := map[string]bool{}
	anchors := make([]string, 0, len(req.Anchors))
	for _, a := range req.Anchors {
		if isSyntheticIdentity(a) {
			return ColocationPlan{}, fmt.Errorf("cannot move synthetic identity: %s", a)
		}
		if !known[a] {
			return ColocationPlan{}, fmt.Errorf("unknown anchor identity: %s", a)
		}
		if !anchorSet[a] {
			anchorSet[a] = true
			anchors = append(anchors, a)
		}
	}
	sort.Strings(anchors)

	prepped := make([]compiledCase, 0, len(cases))
	entryServices := map[string]bool{}
	for _, tc := range cases {
		if tc.DAG.Reason != "" {
			continue
		}
		root, ok := tc.Record.Spans[tc.Record.Root]
		if !ok {
			continue
		}
		entryServices[root.Service] = true
		w := tc.Weight
		if w <= 0 {
			w = 1
		}
		uncert := map[string]bool{}
		for _, id := range tc.DAG.UncertainCalls {
			uncert[id] = true
		}
		async := map[string]bool{}
		for _, id := range tc.DAG.AsyncCalls {
			async[id] = true
		}
		fg := make([]Call, 0, len(tc.Record.Calls))
		for _, c := range tc.Record.Calls {
			if !uncert[c.ID] && !async[c.ID] {
				fg = append(fg, c)
			}
		}
		base := tc.DAG.Replay(nil).NS
		prepped = append(prepped, compiledCase{
			rec:      tc.Record,
			dag:      tc.DAG,
			baseNS:   base,
			weight:   w,
			fgCalls:  fg,
			uncert:   uncert,
			block:    root.Start / 3_600_000_000_000,
			endpoint: tc.Record.Endpoint,
			service:  root.Service,
		})
	}
	if len(prepped) == 0 {
		return ColocationPlan{}, fmt.Errorf("no eligible compiled traces available")
	}

	pinned := map[string]string{}
	for n := range known {
		if isSyntheticIdentity(n) && !anchorSet[n] {
			pinned[n] = "Dış istemci / kaynağı belirsiz trafik (taşınamaz)"
		}
	}
	for _, p := range req.PinnedStay {
		if p != "" && !anchorSet[p] {
			pinned[p] = "Kullanıcı tarafından sabit tutuldu"
		}
	}
	if req.PinEntries {
		for svc := range entryServices {
			if !anchorSet[svc] {
				if _, ok := pinned[svc]; !ok {
					pinned[svc] = "Giriş (gateway) servisi mevcut DC'de sabit"
				}
			}
		}
	}
	if req.PinOtherDBs {
		for n := range known {
			if strings.HasPrefix(n, "db/") && !anchorSet[n] {
				if _, ok := pinned[n]; !ok {
					pinned[n] = "Diğer veritabanı mevcut DC'de sabit"
				}
			}
		}
	}
	for _, e := range edges {
		if e.Type == "db" && req.PinOtherDBs && !anchorSet[e.Target] {
			if _, ok := pinned[e.Target]; !ok {
				pinned[e.Target] = "Diğer veritabanı mevcut DC'de sabit"
			}
		}
	}

	buildScenario := func(moved map[string]bool, name string) Scenario {
		after := make(map[string]string, len(moved))
		for id := range moved {
			after[id] = "dc2"
		}
		return Scenario{
			Name: name,
			Network: &Network{
				DefaultDC: "dc1",
				Before:    map[string]string{},
				After:     after,
				RTT: map[string]map[string]float64{
					"dc1": {"dc1": 0, "dc2": req.AdditionalRTTMS},
					"dc2": {"dc1": req.AdditionalRTTMS, "dc2": 0},
				},
			},
		}
	}

	type evalResult struct {
		stats       Stats
		worstEP     string
		worstEPP95  float64
		slowed      int
		crossCalls  int64
		scenario    Scenario
	}
	evaluate := func(moved map[string]bool, ci bool, withWorst bool) evalResult {
		sc := buildScenario(moved, "")
		rules, _ := CompileRules(sc, edges, nodes...)
		samples := make([]Sample, 0, len(prepped))
		slowed := 0
		var crossCalls int64
		for _, tc := range prepped {
			skip := false
			if len(tc.uncert) > 0 {
				for _, c := range tc.rec.Calls {
					if tc.uncert[c.ID] && rules[Key(c)].NS > 0 {
						skip = true
						break
					}
				}
			}
			if skip {
				continue
			}
			layer := map[string]int64{}
			for _, c := range tc.fgCalls {
				if m, ok := rules[Key(c)]; ok && m.NS != 0 {
					layer[c.ID] = m.NS
					crossCalls++
				}
			}
			simNS := tc.baseNS
			if len(layer) > 0 {
				simNS = tc.dag.Replay(layer).NS
			}
			if simNS > tc.baseNS {
				slowed++
			}
			samples = append(samples, Sample{
				ID:       tc.rec.Trace,
				Endpoint: tc.endpoint,
				Service:  tc.service,
				Block:    tc.block,
				B:        float64(tc.baseNS) / 1e6,
				S:        float64(simNS) / 1e6,
				W:        tc.weight,
			})
		}
		var worstEP string
		var worstEPP95 float64
		if withWorst && len(samples) > 0 {
			byEP := map[string][]Sample{}
			for _, sm := range samples {
				ep := sm.Endpoint
				if ep == "" {
					ep = sm.Service
				}
				byEP[ep] = append(byEP[ep], sm)
			}
			ranked := Rank(byEP, false)
			if len(ranked) > 0 {
				best := ranked[0]
				for _, rk := range ranked[1:] {
					if rk.Stats.P95Change > best.Stats.P95Change+1e-9 ||
						(math.Abs(rk.Stats.P95Change-best.Stats.P95Change) <= 1e-9 &&
							(rk.Stats.WeightedTotal > best.Stats.WeightedTotal+1e-9 ||
								(math.Abs(rk.Stats.WeightedTotal-best.Stats.WeightedTotal) <= 1e-9 && rk.Name < best.Name))) {
						best = rk
					}
				}
				worstEP = best.Name
				worstEPP95 = best.Stats.P95Change
			}
		}
		return evalResult{
			stats:      Summarize(samples, ci),
			worstEP:    worstEP,
			worstEPP95: worstEPP95,
			slowed:     slowed,
			crossCalls: crossCalls,
			scenario:   sc,
		}
	}

	sortedKeys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}

	// Score candidate services by call coupling with anchors and overall graph.
	type candScore struct {
		name         string
		toAnchors    int64
		toOthers     int64
		totalTraffic int64
	}
	neighborSet := map[string]bool{}
	for _, e := range edges {
		if anchorSet[e.Target] {
			neighborSet[e.Source] = true
		}
		if anchorSet[e.Source] {
			neighborSet[e.Target] = true
		}
	}
	// Include 2-hop callers of 1-hop neighbors for chain co-location.
	twoHop := map[string]bool{}
	for _, e := range edges {
		if neighborSet[e.Target] {
			twoHop[e.Source] = true
		}
		if neighborSet[e.Source] {
			twoHop[e.Target] = true
		}
	}
	for k := range twoHop {
		neighborSet[k] = true
	}

	var rawScores []candScore
	for n := range known {
		if isSyntheticIdentity(n) || anchorSet[n] {
			continue
		}
		if _, isPinned := pinned[n]; isPinned {
			continue
		}
		if len(known) > 60 && !neighborSet[n] {
			continue
		}
		var toA, toO int64
		for _, e := range edges {
			if e.Source == n {
				if anchorSet[e.Target] {
					toA += e.Count
				} else {
					toO += e.Count
				}
			} else if e.Target == n {
				if anchorSet[e.Source] {
					toA += e.Count
				} else {
					toO += e.Count
				}
			}
		}
		rawScores = append(rawScores, candScore{name: n, toAnchors: toA, toOthers: toO, totalTraffic: toA + toO})
	}
	sort.Slice(rawScores, func(i, j int) bool {
		if rawScores[i].toAnchors != rawScores[j].toAnchors {
			return rawScores[i].toAnchors > rawScores[j].toAnchors
		}
		if rawScores[i].totalTraffic != rawScores[j].totalTraffic {
			return rawScores[i].totalTraffic > rawScores[j].totalTraffic
		}
		return rawScores[i].name < rawScores[j].name
	})
	if len(rawScores) > 40 {
		rawScores = rawScores[:40]
	}

	moved := map[string]bool{}
	for _, a := range anchors {
		moved[a] = true
	}
	e0 := evaluate(moved, true, true)
	s0, slowed0, cross0, sc0 := e0.stats, e0.slowed, e0.crossCalls, e0.scenario
	sc0.Name = fmt.Sprintf("Adım 0 · Yalnızca %s", shortLabel(anchors[0]))
	if len(anchors) > 1 {
		sc0.Name = fmt.Sprintf("Adım 0 · Yalnızca %d hedef", len(anchors))
	}
	steps := []ColocationStep{{
		Step:             0,
		Moved:            sortedKeys(moved),
		Added:            append([]string{}, anchors...),
		Stats:            s0,
		WorstEndpoint:    e0.worstEP,
		WorstEndpointP95: e0.worstEPP95,
		SlowedTraces:     slowed0,
		CrossDCCalls:     cross0,
		ReductionPct:     0,
		Scenario:         sc0,
	}}

	// Compute solo coupling table for UI transparency.
	var candidates []CandidateCoupling
	for _, a := range anchors {
		candidates = append(candidates, CandidateCoupling{
			Service: a,
			Status:  "anchor",
			Note:    "Taşınan ana hedef",
		})
	}
	for p, reason := range pinned {
		if isSyntheticIdentity(p) {
			continue
		}
		var toM, toS int64
		for _, e := range edges {
			if e.Source == p && moved[e.Target] || e.Target == p && moved[e.Source] {
				toM += e.Count
			} else if e.Source == p || e.Target == p {
				toS += e.Count
			}
		}
		if toM > 0 {
			candidates = append(candidates, CandidateCoupling{
				Service:      p,
				CallsToMoved: toM,
				CallsToStay:  toS,
				Status:       "pinned",
				Note:         reason,
			})
		}
	}

	candNames := make([]string, 0, len(rawScores))
	for _, cs := range rawScores {
		candNames = append(candNames, cs.name)
		moved[cs.name] = true
		soloRes := evaluate(moved, false, false)
		soloStats := soloRes.stats
		delete(moved, cs.name)
		status := "neutral"
		note := "Tek başına taşımada belirgin kazanç yok"
		if soloStats.WeightedTotal < s0.WeightedTotal-1e-6 {
			status = "beneficial"
			note = "Birlikte taşındığında ek gecikmeyi azaltır"
		} else if soloStats.WeightedTotal > s0.WeightedTotal+1e-6 {
			note = "Kalan servislerle trafiği ağır; taşıma maliyeti artırır"
		}
		candidates = append(candidates, CandidateCoupling{
			Service:       cs.name,
			CallsToMoved:  cs.toAnchors,
			CallsToStay:   cs.toOthers,
			SoloMeanDelta: soloStats.MeanDelta,
			SoloP95Change: soloStats.P95Change,
			Status:        status,
			Note:          note,
		})
	}

	// Build adjacency for pair lookahead when single-service move hits a chain local minimum.
	edgeAdj := map[string]map[string]bool{}
	for _, e := range edges {
		if edgeAdj[e.Source] == nil {
			edgeAdj[e.Source] = map[string]bool{}
		}
		edgeAdj[e.Source][e.Target] = true
	}

	currentStats := s0
	remaining := append([]string{}, candNames...)
	stepNum := 0
	for used := 0; used < maxAdd && len(remaining) > 0; {
		bestIdx := -1
		bestStats := currentStats
		var bestCross int64
		for i, c := range remaining {
			moved[c] = true
			res := evaluate(moved, false, false)
			st, cr := res.stats, res.crossCalls
			delete(moved, c)
			better := st.WeightedTotal < bestStats.WeightedTotal-1e-9 ||
				(math.Abs(st.WeightedTotal-bestStats.WeightedTotal) <= 1e-9 && st.WeightedTotal < currentStats.WeightedTotal-1e-9 &&
					(st.P95Change < bestStats.P95Change-1e-9 || (math.Abs(st.P95Change-bestStats.P95Change) <= 1e-9 && cr < bestCross)))
			if better {
				bestIdx = i
				bestStats = st
				bestCross = cr
			}
		}

		var added []string
		if bestIdx >= 0 {
			c := remaining[bestIdx]
			moved[c] = true
			added = []string{c}
			remaining = append(remaining[:bestIdx], remaining[bestIdx+1:]...)
			used++
		} else if used+2 <= maxAdd && len(remaining) >= 2 {
			// Try connected pairs among top 12 remaining candidates.
			limit := min(12, len(remaining))
			bestI, bestJ := -1, -1
			for i := 0; i < limit; i++ {
				for j := i + 1; j < limit; j++ {
					u, v := remaining[i], remaining[j]
					if !edgeAdj[u][v] && !edgeAdj[v][u] {
						continue
					}
					moved[u] = true
					moved[v] = true
					res := evaluate(moved, false, false)
					st, cr := res.stats, res.crossCalls
					delete(moved, u)
					delete(moved, v)
					if st.WeightedTotal < bestStats.WeightedTotal-1e-9 ||
						(math.Abs(st.WeightedTotal-bestStats.WeightedTotal) <= 1e-9 && st.WeightedTotal < currentStats.WeightedTotal-1e-9 && cr < bestCross) {
						bestI, bestJ = i, j
						bestStats = st
						bestCross = cr
					}
				}
			}
			if bestI >= 0 {
				u, v := remaining[bestI], remaining[bestJ]
				moved[u] = true
				moved[v] = true
				added = []string{u, v}
				// Remove higher index first.
				remaining = append(remaining[:bestJ], remaining[bestJ+1:]...)
				remaining = append(remaining[:bestI], remaining[bestI+1:]...)
				used += 2
			}
		}
		if len(added) == 0 {
			break
		}
		stepNum++
		res := evaluate(moved, true, true)
		st, slowed, cross, sc := res.stats, res.slowed, res.crossCalls, res.scenario
		labels := make([]string, len(added))
		for i, a := range added {
			labels[i] = shortLabel(a)
		}
		sc.Name = fmt.Sprintf("Adım %d · +%s", stepNum, strings.Join(labels, " + "))
		red := 0.0
		if s0.WeightedTotal > 0 {
			red = 100 * (s0.WeightedTotal - st.WeightedTotal) / s0.WeightedTotal
		}
		steps = append(steps, ColocationStep{
			Step:             stepNum,
			Moved:            sortedKeys(moved),
			Added:            added,
			Stats:            st,
			WorstEndpoint:    res.worstEP,
			WorstEndpointP95: res.worstEPP95,
			SlowedTraces:     slowed,
			CrossDCCalls:     cross,
			ReductionPct:     red,
			Scenario:         sc,
		})
		currentStats = st
	}

	recStep := 0
	for i := 1; i < len(steps); i++ {
		if steps[i].Stats.WeightedTotal < steps[recStep].Stats.WeightedTotal-1e-9 {
			recStep = i
		}
	}
	recSet := map[string]bool{}
	for _, id := range steps[recStep].Moved {
		recSet[id] = true
	}

	recStats := steps[recStep].Stats
	var blockers []PinnedBlocker
	for p, reason := range pinned {
		if isSyntheticIdentity(p) || recSet[p] {
			continue
		}
		var crossCalls int64
		for _, e := range edges {
			if (e.Source == p && recSet[e.Target]) || (e.Target == p && recSet[e.Source]) {
				crossCalls += e.Count
			}
		}
		if crossCalls == 0 {
			continue
		}
		recSet[p] = true
		res := evaluate(recSet, false, true)
		delete(recSet, p)
		if res.stats.WeightedTotal < recStats.WeightedTotal-1e-6 {
			kind := "user"
			if strings.HasPrefix(p, "db/") {
				kind = "db"
			} else if entryServices[p] {
				kind = "entry"
			}
			redPct := 0.0
			if s0.WeightedTotal > 0 {
				redPct = 100 * (s0.WeightedTotal - res.stats.WeightedTotal) / s0.WeightedTotal
			}
			blockers = append(blockers, PinnedBlocker{
				Service:       p,
				Kind:          kind,
				Reason:        reason,
				CrossCalls:    crossCalls,
				UnlockP95:     res.stats.P95Change,
				UnlockMean:    res.stats.MeanDelta,
				UnlockWorstEP: res.worstEPP95,
				ReductionPct:  redPct,
			})
		}
	}
	sort.Slice(blockers, func(i, j int) bool {
		if math.Abs(blockers[i].ReductionPct-blockers[j].ReductionPct) > 1e-6 {
			return blockers[i].ReductionPct > blockers[j].ReductionPct
		}
		if blockers[i].CrossCalls != blockers[j].CrossCalls {
			return blockers[i].CrossCalls > blockers[j].CrossCalls
		}
		return blockers[i].Service < blockers[j].Service
	})
	for i := range candidates {
		if candidates[i].Status != "anchor" && candidates[i].Status != "pinned" && recSet[candidates[i].Service] {
			candidates[i].Status = "recommended"
			candidates[i].Note = "Minimum overhead için önerilen grupta"
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		rank := func(s string) int {
			switch s {
			case "anchor":
				return 0
			case "recommended":
				return 1
			case "beneficial":
				return 2
			case "neutral":
				return 3
			default:
				return 4
			}
		}
		ri, rj := rank(candidates[i].Status), rank(candidates[j].Status)
		if ri != rj {
			return ri < rj
		}
		if candidates[i].CallsToMoved != candidates[j].CallsToMoved {
			return candidates[i].CallsToMoved > candidates[j].CallsToMoved
		}
		return candidates[i].Service < candidates[j].Service
	})

	return ColocationPlan{
		Anchors:         anchors,
		AdditionalRTTMS: req.AdditionalRTTMS,
		SampledTraces:   len(prepped),
		TotalEligible:   len(prepped),
		RecommendedStep: recStep,
		Steps:           steps,
		Candidates:      candidates,
		Blockers:        blockers,
	}, nil
}

func shortLabel(id string) string {
	parts := strings.Split(id, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "" {
			return parts[i]
		}
	}
	return id
}
