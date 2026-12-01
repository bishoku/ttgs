// pilotpredict computes independent lab predictions from the F0 baseline fixtures.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"ttgs/internal/engine"
	"ttgs/internal/fixture"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: pilotpredict measured_additional_rtt_ms")
	}
	ms, e := strconv.ParseFloat(os.Args[1], 64)
	if e != nil {
		log.Fatal(e)
	}
	out := map[string]float64{}
	for _, i := range []int{0, 1, 10} {
		r := engine.Normalize(fixture.Make(i))
		d := engine.Compile(r)
		catalog := map[engine.EdgeKey]*engine.Edge{}
		engine.Catalog(catalog, r)
		s := engine.Scenario{}
		for _, edge := range engine.Edges(catalog) {
			if edge.Type == "db" {
				s.Rules = []engine.Rule{{Target: edge.Target, AdditionalRTTMS: ms}}
				break
			}
		}
		rules, e := engine.CompileRules(s, engine.Edges(catalog))
		if e != nil {
			log.Fatal(e)
		}
		v := engine.Simulate(r, d, rules)
		out[fixture.Cases[i]] = float64(v.Simulated.NS-v.Baseline.NS) / 1e6
	}
	if e = json.NewEncoder(os.Stdout).Encode(out); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
