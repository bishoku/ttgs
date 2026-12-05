package engine

import (
	"testing"
	"ttgs/internal/fixture"
	"ttgs/internal/model"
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
	if reason := CompileRevision(r, 5).Reason; reason != "unresolved-join" {
		t.Fatal(reason)
	}
	inferred := Compile(r)
	if inferred.Reason != "" || len(inferred.InferredJoins) != 1 || inferred.Replay(nil).NS != 180e6 {
		t.Fatalf("expected inferred join in ttgs-6, got reason=%q joins=%v", inferred.Reason, inferred.InferredJoins)
	}
}

func TestResponseBoundary(t *testing.T) {
	r := Normalize(fixture.ResponseBoundaryTrace(0))
	d5 := CompileRevision(r, 5)
	if d5.Reason != "" || len(d5.Overrunning) != 1 || len(d5.UncertainCalls) != 1 {
		t.Fatalf("unexpected ttgs-5 response model: %+v", d5)
	}
	d := Compile(r)
	if d.Reason != "" || len(d.Overrunning) != 1 || len(d.UncertainCalls) != 0 || len(d.AsyncCalls) != 1 || d.AsyncBranches["0000000000000003"] != "overrunning-async" {
		t.Fatalf("unexpected ttgs-6 response model: %+v", d)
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
	rules[Key(background)] = Match{Rule: 1, NS: 30e6}
	if got := d.ScenarioReasonWithOptions(r, rules, true); got != "uncertain-response-dependency" {
		t.Fatal(got)
	}
	if got := d.ScenarioReason(r, rules); got != "" {
		t.Fatal("default strictAsync=false should allow foreground estimation:", got)
	}
	sim := Simulate(r, d, rules)
	if sim.Simulated.NS != 183e6 || sim.AsyncHits[1] != 1 {
		t.Fatalf("expected async hit isolation, got NS=%d AsyncHits=%v", sim.Simulated.NS, sim.AsyncHits)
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
	d5 := CompileRevision(r, 5)
	if d5.Reason != "" || !d5.Partial() || len(d5.OmittedBranches) != 2 || len(d5.UncertainCalls) != 2 {
		t.Fatalf("unexpected ttgs-5 response model: %+v", d5)
	}
	d := Compile(r)
	if d.Reason != "" || !d.Partial() || len(d.OmittedBranches) != 1 || len(d.UncertainCalls) != 1 {
		t.Fatalf("unexpected ttgs-6 response model: %+v", d)
	}
	for _, call := range r.Calls {
		rules := map[EdgeKey]Match{Key(call): {NS: 3e6}}
		reason := d.ScenarioReason(r, rules)
		if call.Target == "test/shop/catalog" {
			if reason != "uncertain-response-dependency" {
				t.Fatalf("%s: expected uncertain effect, got %q", call.Target, reason)
			}
			continue
		}
		if reason != "" {
			t.Fatal(call.Target, reason)
		}
		outcome := Simulate(r, d, rules)
		if outcome.Baseline.NS != 180e6 || outcome.Simulated.NS != 183e6 {
			t.Fatal(call.Target, outcome.Baseline.NS, outcome.Simulated.NS)
		}
	}
	for id, reason := range d5.OmittedBranches {
		if reason == "unresolved-async" {
			span := r.Spans[id]
			span.Join = "all"
			r.Spans[id] = span
		}
	}
	if got := CompileRevision(r, 5).Reason; got != "unresolved-async" {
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
			d5 := CompileRevision(r, 5)
			if mode == "early" {
				if d5.AlignedServers[server.ID] != 50e6 || d5.Replay(nil).NS != 180e6 {
					t.Fatal(d5.AlignedServers, d5.Reason)
				}
			} else if len(d5.AlignedServers) != 0 || d5.OmittedBranches[server.ID] != "clock-boundary" {
				t.Fatal(d5.AlignedServers, d5.OmittedBranches)
			}
			d6 := Compile(r)
			if mode == "long" {
				if len(d6.AlignedServers) != 0 || d6.OmittedBranches[server.ID] != "clock-boundary" {
					t.Fatal("long server exceeding client tolerance should remain clock-boundary:", d6.AlignedServers, d6.OmittedBranches)
				}
			} else if d6.Reason != "" || d6.AlignedServers[server.ID] == 0 || d6.Replay(nil).NS != 180e6 {
				t.Fatalf("ttgs-6 should align %s: reason=%q aligned=%v ns=%d", mode, d6.Reason, d6.AlignedServers, d6.Replay(nil).NS)
			}
		})
	}
}

func TestTTGS6AsyncConsumerAndSkewedFlushRecovery(t *testing.T) {
	base := fixture.Epoch * 1e9
	traceID := "000000000000000000000000000000aa"
	tr := model.Trace{
		Batches: []model.Batch{
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "gateway"),
					model.A("k8s.namespace.name", "shop"),
					model.A("deployment.environment.name", "prod"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					{Trace: traceID, ID: "0000000000000001", Name: "GET /checkout", Kind: "SPAN_KIND_SERVER", Start: base, End: base + 120e6, Attributes: []model.Attr{model.A("http.route", "/checkout")}},
					{Trace: traceID, ID: "0000000000000002", Parent: "0000000000000001", Name: "call orders", Kind: "SPAN_KIND_CLIENT", Start: base + 10e6, End: base + 90e6},
					{Trace: traceID, ID: "0000000000000003", Parent: "0000000000000001", Name: "publish order", Kind: "SPAN_KIND_PRODUCER", Start: base + 10e6, End: base + 25e6, Attributes: []model.Attr{model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "orders")}},
				}}},
			},
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "orders"),
					model.A("k8s.namespace.name", "shop"),
					model.A("deployment.environment.name", "prod"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					// Server span slightly exceeds client duration by 4ms flush overhead after DB calls finish.
					{Trace: traceID, ID: "0000000000000004", Parent: "0000000000000002", Name: "POST /orders", Kind: "SPAN_KIND_SERVER", Start: base + 9e6, End: base + 93e6},
					{Trace: traceID, ID: "0000000000000005", Parent: "0000000000000004", Name: "select 1", Kind: "SPAN_KIND_CLIENT", Start: base + 15e6, End: base + 45e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "orders-main")}},
					{Trace: traceID, ID: "0000000000000006", Parent: "0000000000000004", Name: "select 2", Kind: "SPAN_KIND_CLIENT", Start: base + 50e6, End: base + 80e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "orders-main")}},
				}}},
			},
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "audit"),
					model.A("k8s.namespace.name", "shop"),
					model.A("deployment.environment.name", "prod"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					// Async consumer runs long after HTTP response; also touches orders-main DB.
					{Trace: traceID, ID: "0000000000000007", Parent: "0000000000000003", Name: "consume order", Kind: "SPAN_KIND_CONSUMER", Start: base + 30e6, End: base + 500e6},
					{Trace: traceID, ID: "0000000000000008", Parent: "0000000000000007", Name: "insert audit", Kind: "SPAN_KIND_CLIENT", Start: base + 50e6, End: base + 90e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "orders-main")}},
				}}},
			},
		},
	}
	r := Normalize(tr)
	d := Compile(r)
	if d.Reason != "" || len(d.InferredJoins) != 1 || len(d.AlignedServers) != 1 || d.AsyncBranches["0000000000000007"] != "async-consumer" {
		t.Fatalf("unexpected ttgs-6 compilation: reason=%q joins=%v aligned=%v async=%v", d.Reason, d.InferredJoins, d.AlignedServers, d.AsyncBranches)
	}
	rules := map[EdgeKey]Match{
		{Source: "prod/shop/orders", Target: "db/prod/shop//orders-main", Type: "db"}: {Rule: 0, NS: 3e6},
		{Source: "prod/shop/audit", Target: "db/prod/shop//orders-main", Type: "db"}:  {Rule: 0, NS: 3e6},
	}
	if reason := d.ScenarioReason(r, rules); reason != "" {
		t.Fatalf("async consumer DB should not block foreground simulation: %s", reason)
	}
	o := Simulate(r, d, rules)
	if o.Baseline.NS != 120e6 || o.Simulated.NS != 126e6 || o.Hits[0] != 2 || o.AsyncHits[0] != 1 {
		t.Fatalf("unexpected outcome: baseline=%d simulated=%d hits=%v asyncHits=%v", o.Baseline.NS, o.Simulated.NS, o.Hits, o.AsyncHits)
	}
	if reason := d.ScenarioReasonWithOptions(r, rules, true); reason != "uncertain-response-dependency" {
		t.Fatalf("strictAsync should reject: %s", reason)
	}
}
