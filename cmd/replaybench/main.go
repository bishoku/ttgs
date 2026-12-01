// replaybench measures the replay kernel and aggregate step separately from storage IO.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"strconv"
	"sync"
	"time"
	"ttgs/internal/engine"
	"ttgs/internal/fixture"
	"ttgs/internal/model"
)

func main() {
	count := flag.Int("n", 1000000, "number of requests")
	workers := flag.Int("workers", 8, "parallel replays")
	flag.Parse()
	if *count < 1 || *workers < 1 {
		log.Fatal("positive n and workers required")
	}
	wire := fixture.Make(0)
	for i := 0; i < 7; i++ {
		b := wire.Batches[0]
		sc := b.Scopes[0]
		s := sc.Spans[0]
		s.Parent = s.ID
		s.ID = fmt.Sprintf("%016x", 100+i)
		s.Kind = "SPAN_KIND_INTERNAL"
		s.Name = "prepare"
		s.Attributes = nil
		s.Start += int64(i+1) * 1000
		s.End = s.Start + 500
		sc.Spans = []model.WireSpan{s}
		b.Scopes = []model.Scope{sc}
		wire.Batches = append(wire.Batches, b)
	}
	r := engine.Normalize(wire)
	d := engine.Compile(r)
	if d.Reason != "" || len(r.Spans) != 50 {
		log.Fatal("invalid capacity fixture")
	}
	rules := map[engine.EdgeKey]engine.Match{}
	for _, c := range r.Calls {
		if c.Type == "db" {
			rules[engine.Key(c)] = engine.Match{NS: 3e6}
		}
	}
	samples := make([]engine.Sample, *count)
	start := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := w; i < *count; i += *workers {
				o := engine.Simulate(r, d, rules)
				samples[i] = engine.Sample{ID: strconv.Itoa(i), Endpoint: r.Endpoint, B: float64(o.Baseline.NS) / 1e6, S: float64(o.Simulated.NS) / 1e6, W: 1, Block: int64(i / 3600)}
			}
		}()
	}
	wg.Wait()
	replay := time.Since(start)
	stats := engine.Summarize(samples, true)
	if stats.MeanDelta != 120 {
		log.Fatal("unexpected delta")
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"mode": "reused compiled series fixture, in-memory replay and paired aggregate", "n": *count, "spans": len(r.Spans), "nodes": len(d.Nodes), "workers": *workers, "go": runtime.Version(), "replay_s": replay.Seconds(), "total_s": time.Since(start).Seconds(), "mean_delta_ms": stats.MeanDelta})
}
