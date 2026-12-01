package api

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"sort"
	"ttgs/internal/engine"
	"ttgs/internal/model"
	"ttgs/internal/store"
	"ttgs/internal/tempo"
)

type Stratum struct {
	Candidates, Selected, Eligible, Excluded int
	Weight                                   float64
}

func dbBucket(r engine.Record) string {
	n := 0
	for _, c := range r.Calls {
		if c.Type == "db" {
			n++
		}
	}
	switch {
	case n == 0:
		return "0"
	case n <= 5:
		return "1-5"
	case n <= 10:
		return "6-10"
	case n <= 25:
		return "11-25"
	case n <= 50:
		return "26-50"
	case n <= 100:
		return "51-100"
	case n <= 250:
		return "101-250"
	default:
		return "251+"
	}
}

// Select deterministically within each observed stratum. Its volume is the fetched
// cohort size, never an estimate of unobserved production traffic.
func selectCohort(ctx context.Context, dir string, m *tempo.Manifest) (map[string]*Stratum, error) {
	groups := map[string][]int{}
	out := map[string]*Stratum{}
	for i := range m.Entries {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		v := &m.Entries[i]
		if v.State != "ok" {
			continue
		}
		var trace model.Trace
		if e := store.Read(filepath.Join(dir, "traces", v.ID+".json.gz"), &trace); e != nil {
			return nil, e
		}
		r := engine.Normalize(trace)
		root := r.Spans[r.Root]
		v.Stratum = fmt.Sprintf("%s|%s|%d|%s", root.Service, r.Endpoint, root.Start/3_600_000_000_000, dbBucket(r))
		groups[v.Stratum] = append(groups[v.Stratum], i)
	}
	for k, ids := range groups {
		n := len(ids)
		if m.Spec.PerStratum > 0 && n > m.Spec.PerStratum {
			sort.Slice(ids, func(i, j int) bool {
				a, b := sha256.Sum256([]byte(m.Entries[ids[i]].ID)), sha256.Sum256([]byte(m.Entries[ids[j]].ID))
				return string(a[:]) < string(b[:])
			})
			n = m.Spec.PerStratum
		}
		s := &Stratum{Candidates: len(ids), Selected: n, Weight: float64(len(ids)) / float64(n)}
		for j, i := range ids {
			v := &m.Entries[i]
			if j >= n {
				v.State = "sampled-out"
			} else {
				v.Weight = s.Weight
			}
		}
		out[k] = s
	}
	return out, nil
}
