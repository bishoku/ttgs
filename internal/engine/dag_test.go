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

func TestResponseBoundary(t *testing.T) {
	r := Normalize(fixture.ResponseBoundaryTrace(0))
	d := Compile(r)
	if d.Reason != "" || len(d.Overrunning) != 1 || len(d.UncertainCalls) != 1 {
		t.Fatalf("unexpected response model: %+v", d)
	}
	db, background := r.Calls[0], r.Calls[1]
	rules := map[EdgeKey]Match{Key(db): {NS: 3e6}}
	if reason := d.ScenarioReason(r, rules); reason != "" {
		t.Fatal(reason)
	}
	got := Simulate(r, d, rules)
	if got.Baseline.NS != 180e6 || got.Simulated.NS != 183e6 {
		t.Fatal(got.Baseline.NS, got.Simulated.NS)
	}
	rules[Key(background)] = Match{NS: 30e6}
	if got := d.ScenarioReason(r, rules); got != "uncertain-response-dependency" {
		t.Fatal(got)
	}
}

func TestCrossServiceClockBoundary(t *testing.T) {
	r := Normalize(fixture.CrossServiceBoundaryTrace(0))
	db, background := r.Calls[0], r.Calls[1]
	rules := map[EdgeKey]Match{Key(background): {NS: 30e6}}
	invalid := CompileRevision(r, 3)
	partial := Compile(r)
	span := r.Spans[partial.ClockBoundary.Child]
	delete(r.Spans, db.ID)
	unmodeled := Compile(r)
	if unmodeled.Reason != "clock-boundary" {
		t.Fatal(unmodeled.Reason)
	}
	if partial.Reason != "" || partial.OmittedBranches[span.ID] != "clock-boundary" ||
		partial.ScenarioReason(r, rules) != "uncertain-response-dependency" {
		t.Fatalf("unexpected partial result: %+v", partial)
	}
	outcome := Simulate(r, partial, map[EdgeKey]Match{Key(db): {NS: 3e6}})
	if outcome.Baseline.NS != 180e6 || outcome.Simulated.NS != 183e6 {
		t.Fatal(outcome.Baseline.NS, outcome.Simulated.NS)
	}
	want := ClockBoundary{Parent: r.Root, Child: span.ID, StartsEarlyNS: 2e6, EndsLateNS: 30e6}
	if invalid.Reason != "clock-boundary" || invalid.ClockBoundary == nil || *invalid.ClockBoundary != want {
		t.Fatalf("reason=%q boundary=%+v, want %+v", invalid.Reason, invalid.ClockBoundary, want)
	}
}

func TestPartialResponse(t *testing.T) {
	r := Normalize(fixture.PartialResponseTrace(0))
	d := Compile(r)
	if d.Reason != "" || !d.Partial() || len(d.OmittedBranches) != 2 || len(d.UncertainCalls) != 2 {
		t.Fatalf("unexpected response model: %+v", d)
	}
	for _, call := range r.Calls {
		rules := map[EdgeKey]Match{Key(call): {NS: 3e6}}
		reason := d.ScenarioReason(r, rules)
		if call.Type == "db" {
			if reason != "" {
				t.Fatal(reason)
			}
			outcome := Simulate(r, d, rules)
			if outcome.Baseline.NS != 180e6 || outcome.Simulated.NS != 183e6 {
				t.Fatal(outcome.Baseline.NS, outcome.Simulated.NS)
			}
		} else if reason != "uncertain-response-dependency" {
			t.Fatalf("%s: expected uncertain effect, got %q", call.Target, reason)
		}
	}
	for id, reason := range d.OmittedBranches {
		if reason == "unresolved-async" {
			span := r.Spans[id]
			span.Join = "all"
			r.Spans[id] = span
		}
	}
	if got := Compile(r).Reason; got != "unresolved-async" {
		t.Fatal(got)
	}
}

func TestRPCAlignmentRequiresContainedDurationAndUniqueChild(t *testing.T) {
	for _, mode := range []string{"early", "long", "sibling", "linked"} {
		t.Run(mode, func(t *testing.T) {
			r := Normalize(fixture.SkewedRPCTrace(0))
			rpc := r.Calls[0]
			server := r.Spans[rpc.Server]
			switch mode {
			case "early":
				for id, s := range r.Spans {
					if s.Service == server.Service {
						s.Start -= 100e6
						s.End -= 100e6
						r.Spans[id] = s
					}
				}
			case "long":
				server.End += 50e6
				r.Spans[server.ID] = server
			case "sibling":
				sibling := server
				sibling.ID = "extra"
				sibling.Kind = "INTERNAL"
				sibling.Start = r.Spans[rpc.ID].Start
				sibling.End = sibling.Start + 1
				r.Spans[sibling.ID] = sibling
			case "linked":
				server.Links = []string{"other"}
				r.Spans[server.ID] = server
			}
			d := Compile(r)
			if mode == "early" {
				if d.AlignedServers[server.ID] != 50e6 || d.Replay(nil).NS != 180e6 {
					t.Fatal(d.AlignedServers, d.Reason)
				}
			} else if len(d.AlignedServers) != 0 || d.OmittedBranches[server.ID] != "clock-boundary" {
				t.Fatal(d.AlignedServers, d.OmittedBranches)
			}
		})
	}
}
