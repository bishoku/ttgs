package engine

import (
	"testing"
	"ttgs/internal/fixture"
)

func TestBaseline(t *testing.T) {
	for i, k := range fixture.Cases {
		r := Normalize(fixture.Make(i))
		d := Compile(r)
		if k == "missing" {
			if d.Reason != "orphan" {
				t.Fatal(k, d.Reason)
			}
			continue
		}
		if d.Reason != "" {
			t.Fatal(k, d.Reason)
		}
		b := d.Replay(nil)
		var sum int64
		for _, p := range b.Path {
			sum += d.Nodes[p].NS
		}
		if b.NS != 180e6 || sum != b.NS {
			t.Fatal(k, b.NS, sum)
		}
		if k == "fanout" && len(b.Ties) == 0 {
			t.Fatal("missing critical tie")
		}
	}
}
func TestStaggeredSpawnAndEvidence(t *testing.T) {
	r := Normalize(fixture.Make(4))
	id := r.Calls[1].ID
	child := r.Calls[1].Server
	for _, k := range []string{id, child} {
		s := r.Spans[k]
		s.Start += 5e6
		s.End += 5e6
		r.Spans[k] = s
	}
	d := Compile(r)
	if d.Reason != "" || d.Replay(nil).NS != 180e6 {
		t.Fatal(d.Reason)
	}
	hit := false
	for _, n := range d.Nodes {
		if n.Role == "spawn-delay" && n.NS == 5e6 {
			hit = true
		}
	}
	if !hit {
		t.Fatal("lost launch offset")
	}
	s := r.Spans[id]
	s.Join = ""
	r.Spans[id] = s
	if reason := Compile(r).Reason; reason != "unresolved-join" {
		t.Fatal(reason)
	}
}
