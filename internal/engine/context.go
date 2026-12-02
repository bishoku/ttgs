package engine

import "sort"

// ContextNode preserves observed parent links, including outside the response DAG.
type ContextNode struct {
	Span, Parent, Service, Operation string
	Modeled                          bool
	BaselineNS, SimulatedNS          int64
}

func Contexts(r Record, d DAG, o *Outcome) []ContextNode {
	ids := make([]string, 0, len(r.Spans))
	for id := range r.Spans {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := r.Spans[ids[i]], r.Spans[ids[j]]
		if a.Start == b.Start {
			return a.ID < b.ID
		}
		return a.Start < b.Start
	})
	nodes := make([]ContextNode, 0, len(ids))
	bySpan := make(map[string]int, len(ids))
	for _, id := range ids {
		x := r.Spans[id]
		_, modeled := d.Bounds[id]
		bySpan[id] = len(nodes)
		nodes = append(nodes, ContextNode{
			Span: id, Parent: x.Parent, Service: x.Service, Operation: x.Op,
			Modeled: modeled && d.Reason == "",
		})
	}
	if o == nil {
		return nodes
	}
	add := func(replay Replay, baseline bool) {
		for _, i := range replay.Path {
			n := d.Nodes[i]
			var prev int64
			for _, p := range n.Pred {
				prev = max(prev, replay.Finish[p])
			}
			duration := replay.Finish[i] - prev
			v := &nodes[bySpan[n.Span]]
			if baseline {
				v.BaselineNS += duration
			} else {
				v.SimulatedNS += duration
			}
		}
	}
	add(o.Baseline, true)
	add(o.Simulated, false)
	return nodes
}
