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
