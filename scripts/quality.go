// Run with go run ./scripts/quality.go
package main

import (
	"fmt"
	"ttgs/internal/fixture"
	"ttgs/internal/model"
)

func main() {
	type counts struct{ traces, spans, roots, orphan, negative, clients, paired, db, unknown, skew int }
	stats := map[string]*counts{}
	for i := 0; i < 10000; i++ {
		t := fixture.Make(i)
		k := fixture.Cases[i%len(fixture.Cases)]
		c := stats[k]
		if c == nil {
			c = &counts{}
			stats[k] = c
		}
		c.traces++
		ids := map[string]model.WireSpan{}
		for _, b := range t.Batches {
			for _, s := range b.Scopes[0].Spans {
				ids[s.ID] = s
			}
		}
		for _, s := range ids {
			c.spans++
			if s.Parent == "" {
				c.roots++
			} else if p, ok := ids[s.Parent]; !ok {
				c.orphan++
			} else if s.Kind == "SPAN_KIND_SERVER" {
				c.paired++
				if s.Start < p.Start || s.End > p.End {
					c.skew++
				}
			}
			if s.End < s.Start {
				c.negative++
			}
			if s.Kind == "SPAN_KIND_CLIENT" {
				if model.Get(s.Attributes, "db.system.name") != "" {
					c.db++
					if model.Get(s.Attributes, "db.namespace") == "" {
						c.unknown++
					}
				} else {
					c.clients++
				}
			}
		}
	}
	fmt.Println("endpoint traces spans roots orphan negative rpc paired db unknownDB rpcSkew")
	for _, k := range fixture.Cases {
		c := stats[k]
		fmt.Printf("%s %d %d %d %d %d %d %d %d %d %d\n", k, c.traces, c.spans, c.roots, c.orphan, c.negative, c.clients, c.paired, c.db, c.unknown, c.skew)
	}
}
