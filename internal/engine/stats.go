package engine

import (
	"math"
	"math/rand"
	"sort"
)

type Sample struct {
	ID, Endpoint, Service string
	Block                 int64
	B, S, W               float64
}
type Distribution struct {
	P50, P90, P95 float64
	P99           *float64
}
type Stats struct {
	N, Slowed                                       int
	EffectiveN, MeanDelta, WeightedTotal, P95Change float64
	BaselineMean, SimulatedMean                     float64
	Percent                                         *float64
	Baseline, Simulated, Delta                      Distribution
	CI95                                            []float64
	StableWindows                                   *bool
	Example                                         string
}

func quant(a []Sample, q float64) float64 {
	var total, sum float64
	for _, p := range a {
		total += p.W
	}
	for _, p := range a {
		sum += p.W
		if sum >= q*total {
			return p.B
		}
	}
	return 0
}
func distribution(a []Sample, get func(Sample) float64, n float64) Distribution {
	v := make([]Sample, len(a))
	for i, p := range a {
		v[i] = Sample{B: get(p), W: p.W}
	}
	sort.Slice(v, func(i, j int) bool { return v[i].B < v[j].B })
	d := Distribution{P50: quant(v, .5), P90: quant(v, .9), P95: quant(v, .95)}
	if n >= 10000 {
		x := quant(v, .99)
		d.P99 = &x
	}
	return d
}
func Summarize(a []Sample, ci bool) Stats {
	s := Stats{N: len(a)}
	if len(a) == 0 {
		return s
	}
	var w, w2, b float64
	most := -math.MaxFloat64
	for _, p := range a {
		w += p.W
		w2 += p.W * p.W
		b += p.B * p.W
		d := p.S - p.B
		if d > 1e-9 {
			s.Slowed++
		}
		s.WeightedTotal += d * p.W
		if d > most {
			most = d
			s.Example = p.ID
		}
	}
	s.EffectiveN = w * w / w2
	s.BaselineMean = b / w
	s.MeanDelta = s.WeightedTotal / w
	s.SimulatedMean = (b + s.WeightedTotal) / w
	if b > 0 {
		x := 100 * s.WeightedTotal / b
		s.Percent = &x
	}
	s.Baseline = distribution(a, func(p Sample) float64 { return p.B }, s.EffectiveN)
	s.Simulated = distribution(a, func(p Sample) float64 { return p.S }, s.EffectiveN)
	s.Delta = distribution(a, func(p Sample) float64 { return p.S - p.B }, s.EffectiveN)
	s.P95Change = s.Simulated.P95 - s.Baseline.P95
	if ci {
		s.CI95 = bootstrap(a)
		if len(s.CI95) == 2 {
			s.StableWindows = stableWindows(a, s)
		}
	}
	return s
}

// Resample whole calendar blocks. Sort the two distributions once and change
// only block multiplicities for each paired bootstrap draw.
type observation struct {
	value, weight float64
	block         int
}

func bootstrap(a []Sample) []float64 {
	keys := make([]int64, 0)
	seen := map[int64]bool{}
	for _, p := range a {
		if !seen[p.Block] {
			seen[p.Block] = true
			keys = append(keys, p.Block)
		}
	}
	if len(keys) < 5 {
		return nil
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	index := map[int64]int{}
	for i, k := range keys {
		index[k] = i
	}
	before, after := make([]observation, len(a)), make([]observation, len(a))
	weights := make([]float64, len(keys))
	for i, p := range a {
		k := index[p.Block]
		before[i] = observation{p.B, p.W, k}
		after[i] = observation{p.S, p.W, k}
		weights[k] += p.W
	}
	for _, arr := range [][]observation{before, after} {
		sort.Slice(arr, func(i, j int) bool { return arr[i].value < arr[j].value })
	}
	counts := make([]int, len(keys))
	quantile := func(arr []observation, target float64) float64 {
		var sum float64
		for _, p := range arr {
			sum += p.weight * float64(counts[p.block])
			if sum >= target {
				return p.value
			}
		}
		return arr[len(arr)-1].value
	}
	rng := rand.New(rand.NewSource(42))
	d := make([]float64, 200)
	for i := range d {
		clear(counts)
		var w float64
		for range keys {
			k := rng.Intn(len(keys))
			counts[k]++
			w += weights[k]
		}
		d[i] = quantile(after, .95*w) - quantile(before, .95*w)
	}
	sort.Float64s(d)
	return []float64{d[4], d[194]}
}

type Ranking struct {
	Name  string
	Stats Stats
}

func Rank(groups map[string][]Sample, ci bool) []Ranking {
	out := []Ranking{}
	for k, v := range groups {
		out = append(out, Ranking{k, Summarize(v, ci)})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Stats.P95Change == b.Stats.P95Change {
			return a.Name < b.Name
		}
		return a.Stats.P95Change > b.Stats.P95Change
	})
	return out
}

// This numerical stop signal covers the last two hourly extensions. Traffic-cycle
// coverage and rare path representation are independent operational decisions.
func stableWindows(a []Sample, s Stats) *bool {
	var times []int64
	seen := map[int64]bool{}
	for _, p := range a {
		if !seen[p.Block] {
			times = append(times, p.Block)
			seen[p.Block] = true
		}
	}
	if len(times) < 3 {
		return nil
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	ok := (s.CI95[1]-s.CI95[0])/2 <= math.Max(2, math.Abs(s.P95Change)*.1)
	prev := s.P95Change
	for i := 1; i <= 2; i++ {
		var prefix []Sample
		for _, p := range a {
			if p.Block < times[len(times)-i] {
				prefix = append(prefix, p)
			}
		}
		q := Summarize(prefix, false).P95Change
		ok = ok && math.Abs(prev-q) <= math.Max(1, .05*math.Abs(q))
		prev = q
	}
	return &ok
}
