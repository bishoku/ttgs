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
	N                                               int
	EffectiveN, MeanDelta, WeightedTotal, P95Change float64
	Percent                                         *float64
	Baseline, Simulated, Delta                      Distribution
	CI95                                            []float64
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
		s.WeightedTotal += d * p.W
		if d > most {
			most = d
			s.Example = p.ID
		}
	}
	s.EffectiveN = w * w / w2
	s.MeanDelta = s.WeightedTotal / w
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
	}
	return s
}
func bootstrap(a []Sample) []float64 {
	blocks := map[int64][]Sample{}
	var keys []int64
	for _, p := range a {
		if _, ok := blocks[p.Block]; !ok {
			keys = append(keys, p.Block)
		}
		blocks[p.Block] = append(blocks[p.Block], p)
	}
	if len(keys) < 5 {
		return nil
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	rng := rand.New(rand.NewSource(42))
	d := make([]float64, 200)
	sample := make([]Sample, 0, len(a))
	for i := range d {
		sample = sample[:0]
		for range keys {
			sample = append(sample, blocks[keys[rng.Intn(len(keys))]]...)
		}
		d[i] = Summarize(sample, false).P95Change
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
