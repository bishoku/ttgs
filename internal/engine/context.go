package engine

// ContextNode points to the enclosing invocation so repeated service names stay distinct.
type ContextNode struct {
	Span, Parent, Service, Operation string
	BaselineNS, SimulatedNS          int64
}

func Contexts(r Record, d DAG, o Outcome) []ContextNode {
	nodes := []ContextNode{}
	bySpan := map[string]int{}
	for _, n := range d.Nodes {
		if n.Role == "start" {
			x := r.Spans[n.Span]
			bySpan[x.ID] = len(nodes)
			nodes = append(nodes, ContextNode{Span: x.ID, Parent: x.Parent, Service: x.Service, Operation: x.Op})
		}
	}
	add := func(path []int, replay Replay, baseline bool) {
		for _, i := range path {
			n := d.Nodes[i]
			duration := replay.Finish[i]
			var prev int64
			for _, p := range n.Pred {
				prev = max(prev, replay.Finish[p])
			}
			v := &nodes[bySpan[n.Span]]
			if baseline {
				v.BaselineNS += duration - prev
			} else {
				v.SimulatedNS += duration - prev
			}
		}
	}
	add(o.Baseline.Path, o.Baseline, true)
	add(o.Simulated.Path, o.Simulated, false)
	return nodes
}
