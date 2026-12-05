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
	d6 := CompileRevision(r, 6)
	if d6.Reason != "" || len(d6.InferredJoins) != 1 || len(d6.AlignedServers) != 1 || d6.AsyncBranches["0000000000000007"] != "async-consumer" {
		t.Fatalf("unexpected ttgs-6 compilation: reason=%q joins=%v aligned=%v async=%v", d6.Reason, d6.InferredJoins, d6.AlignedServers, d6.AsyncBranches)
	}
	d := Compile(r)
	if d.Reason != "" || len(d.AlignedServers) != 1 || d.AsyncBranches["0000000000000003"] != "async-producer" || len(d.AsyncCalls) != 1 {
		t.Fatalf("unexpected ttgs-7 compilation: reason=%q joins=%v aligned=%v async=%v calls=%v", d.Reason, d.InferredJoins, d.AlignedServers, d.AsyncBranches, d.AsyncCalls)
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

func TestTTGS7EnterpriseSpringHibernateKafkaRecovery(t *testing.T) {
	base := fixture.Epoch * 1e9
	tid := "000000000000000000000000000000bb"
	tr := model.Trace{
		Batches: []model.Batch{
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "retail-mobile"),
					model.A("service.namespace", "retailmobile"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					// Root /mrt/login.json = 306 ms
					{Trace: tid, ID: "0000000000000001", Name: "/mrt/login.json", Kind: "SPAN_KIND_SERVER", Start: base, End: base + 306e6, Attributes: []model.Attr{model.A("http.route", "/mrt/login.json")}},
					// Synchronous Hibernate wrapper whose inner JDBC call ends +1.2ms after Hibernate wrapper closes.
					{Trace: tid, ID: "0000000000000002", Parent: "0000000000000001", Name: "Session.saveOrUpdate com.example.UserDeviceEntity", Kind: "SPAN_KIND_INTERNAL", Start: base + 10e6, End: base + 40e6},
					{Trace: tid, ID: "0000000000000003", Parent: "0000000000000002", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 12e6, End: base + 41_200_000, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "internet.world")}},
					// Outbound POST to customer-service (returns via remote INTERNAL controller with -35ms clock skew)
					{Trace: tid, ID: "0000000000000004", Parent: "0000000000000001", Name: "POST", Kind: "SPAN_KIND_CLIENT", Start: base + 50e6, End: base + 190e6, Attributes: []model.Attr{model.A("peer.service", "customer")}},
					// Async Kafka publish calls (some overlapping foreground work, some close past wrapper)
					{Trace: tid, ID: "0000000000000010", Parent: "0000000000000001", Name: "publish arch-uplift-reqresp-log", Kind: "SPAN_KIND_PRODUCER", Start: base + 45e6, End: base + 47e6, Attributes: []model.Attr{model.A("messaging.destination.name", "arch-uplift-reqresp-log")}},
					{Trace: tid, ID: "0000000000000011", Parent: "0000000000000001", Name: "publish CustomerHistoryProd", Kind: "SPAN_KIND_PRODUCER", Start: base + 200e6, End: base + 320e6, Attributes: []model.Attr{model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "CustomerHistoryProd")}},
					// Another foreground DB call with redundant Datasource-Proxy wrapper around JDBC client span
					{Trace: tid, ID: "0000000000000012", Parent: "0000000000000001", Name: "jdbc.pool", Kind: "SPAN_KIND_CLIENT", Start: base + 210e6, End: base + 250e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "internet.world")}},
					{Trace: tid, ID: "0000000000000013", Parent: "0000000000000012", Name: "db.operation", Kind: "SPAN_KIND_CLIENT", Start: base + 212e6, End: base + 248e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "internet.world")}},
				}}},
			},
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "customer"),
					model.A("service.namespace", "retailmobile"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					// Remote service entry instrumented as INTERNAL (-35ms skewed vs caller POST [50..190])
					{Trace: tid, ID: "0000000000000005", Parent: "0000000000000004", Name: "CustomerController.getBaseCustomerByCustomerNumber", Kind: "SPAN_KIND_INTERNAL", Start: base + 15e6, End: base + 145e6},
					// 1ms thin Hibernate wrapper enclosing a 30ms synchronous DB query!
					{Trace: tid, ID: "0000000000000006", Parent: "0000000000000005", Name: "Criteria.list com.example.SalaryEntity", Kind: "SPAN_KIND_INTERNAL", Start: base + 25e6, End: base + 26e6},
					{Trace: tid, ID: "0000000000000007", Parent: "0000000000000006", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 25e6, End: base + 55e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "internet.world")}},
					// Local publish inside remote service
					{Trace: tid, ID: "0000000000000014", Parent: "0000000000000005", Name: "publish arch-uplift-reqresp-log", Kind: "SPAN_KIND_PRODUCER", Start: base + 60e6, End: base + 65e6, Attributes: []model.Attr{model.A("messaging.destination", "arch-uplift-reqresp-log")}},
				}}},
			},
		},
	}

	r := Normalize(tr)
	if r.Quality["deduped-wrapper"] != 1 {
		t.Fatalf("expected 1 deduped wrapper, got %+v", r.Quality)
	}
	d7 := CompileRevision(r, 7)
	if d7.Reason != "" || len(d7.ReconciledSpans) < 2 {
		t.Fatalf("expected ttgs-7 to reconcile Session.saveOrUpdate and Criteria.list, got reason=%q reconciled=%v", d7.Reason, d7.ReconciledSpans)
	}
	d := Compile(r)
	if d.Reason != "" {
		t.Fatalf("expected clean compilation, got reason=%q", d.Reason)
	}
	if len(d.OmittedBranches) != 0 || len(d.UncertainCalls) != 0 {
		t.Fatalf("expected zero omitted/uncertain sync branches, got omitted=%v uncertain=%v", d.OmittedBranches, d.UncertainCalls)
	}
	if d.CollapsedInternal != 3 {
		t.Fatalf("expected 3 same-service INTERNAL/wrapper spans collapsed (Session.saveOrUpdate, Criteria.list, jdbc.pool), got %d", d.CollapsedInternal)
	}
	if d.AlignedServers["0000000000000005"] == 0 {
		t.Fatalf("expected cross-service INTERNAL CustomerController to be clock-aligned, got %v", d.AlignedServers)
	}
	for _, pid := range []string{"0000000000000010", "0000000000000011", "0000000000000014"} {
		if d.AsyncBranches[pid] != "async-producer" {
			t.Fatalf("expected producer %s isolated as async-producer, got %v", pid, d.AsyncBranches)
		}
	}

	// Simulate internet.world DB +3ms: should hit 3 synchronous DB queries (+9ms), skipping the async/wrapper spans.
	dbTarget := "db//retailmobile//internet.world"
	m := map[EdgeKey]*Edge{}
	Catalog(m, r)
	edges := Edges(m)
	compiled, err := CompileRules(Scenario{Rules: []Rule{{Target: dbTarget, AdditionalRTTMS: 3}}}, edges)
	if err != nil {
		t.Fatal(err)
	}
	o := Simulate(r, d, compiled)
	if o.Baseline.NS != 306e6 || o.Simulated.NS != 315e6 || o.Hits[0] != 3 {
		t.Fatalf("expected 306ms -> 315ms (+9ms across 3 physical DB queries), got %d -> %d hits=%v", o.Baseline.NS, o.Simulated.NS, o.Hits)
	}

	// Simulate RTTMultiplier=2 for multi-roundtrip DB cursor fetches (+18ms).
	compiledMult, err := CompileRules(Scenario{Rules: []Rule{{Target: dbTarget, AdditionalRTTMS: 3, RTTMultiplier: 2}}}, edges)
	if err != nil {
		t.Fatal(err)
	}
	oMult := Simulate(r, d, compiledMult)
	if oMult.Simulated.NS != 324e6 {
		t.Fatalf("expected 306ms -> 324ms (+18ms with 2x multiplier), got %d", oMult.Simulated.NS)
	}
}

func TestTTGS8SmartInternalSpanCollapse(t *testing.T) {
	base := fixture.Epoch * 1e9

	t.Run("deep_chain_cross_service_and_overrunning_async", func(t *testing.T) {
		tid := "000000000000000000000000000000c1"
		tr := model.Trace{
			Batches: []model.Batch{
				{
					Resource: model.Resource{Attributes: []model.Attr{
						model.A("service.name", "retail-mobile"),
						model.A("service.namespace", "retailmobile"),
					}},
					Scopes: []model.Scope{{Spans: []model.WireSpan{
						// Root SERVER [0, 200]
						{Trace: tid, ID: "0000000000000001", Name: "/mrt/login.json", Kind: "SPAN_KIND_SERVER", Start: base, End: base + 200e6, Attributes: []model.Attr{model.A("http.route", "/mrt/login.json")}},
						// Deep 5-layer Spring/Hibernate INTERNAL chain with broken Hibernate wrapper end (40ms < db1 45ms)
						{Trace: tid, ID: "0000000000000002", Parent: "0000000000000001", Name: "DispatcherServlet", Kind: "SPAN_KIND_INTERNAL", Start: base + 2e6, End: base + 195e6},
						{Trace: tid, ID: "0000000000000003", Parent: "0000000000000002", Name: "SecurityFilter", Kind: "SPAN_KIND_INTERNAL", Start: base + 3e6, End: base + 194e6},
						{Trace: tid, ID: "0000000000000004", Parent: "0000000000000003", Name: "LoginController", Kind: "SPAN_KIND_INTERNAL", Start: base + 5e6, End: base + 190e6},
						{Trace: tid, ID: "0000000000000005", Parent: "0000000000000004", Name: "@Transactional", Kind: "SPAN_KIND_INTERNAL", Start: base + 8e6, End: base + 42e6},
						{Trace: tid, ID: "0000000000000006", Parent: "0000000000000005", Name: "Session.saveOrUpdate", Kind: "SPAN_KIND_INTERNAL", Start: base + 10e6, End: base + 40e6},
						{Trace: tid, ID: "0000000000000007", Parent: "0000000000000006", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 11e6, End: base + 45e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "internet.world")}},
						// Outbound POST to customer [50, 140]
						{Trace: tid, ID: "0000000000000008", Parent: "0000000000000004", Name: "POST", Kind: "SPAN_KIND_CLIENT", Start: base + 50e6, End: base + 140e6, Attributes: []model.Attr{model.A("peer.service", "customer")}},
						// Genuine @Async overrunning INTERNAL [150, 260] (> 200ms root), wrapping a DB call that finishes at 185ms (< 200ms)!
						// Rule 3 MUST preserve AsyncAuditTask so dbAsync stays isolated and does NOT add to foreground!
						{Trace: tid, ID: "0000000000000009", Parent: "0000000000000004", Name: "AsyncAuditTask", Kind: "SPAN_KIND_INTERNAL", Start: base + 150e6, End: base + 260e6},
						{Trace: tid, ID: "0000000000000010", Parent: "0000000000000009", Name: "INSERT", Kind: "SPAN_KIND_CLIENT", Start: base + 155e6, End: base + 185e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "internet.world")}},
						// Pure leaf INTERNAL (JSON serialization) [180, 190]
						{Trace: tid, ID: "0000000000000011", Parent: "0000000000000004", Name: "Jackson.writeValue", Kind: "SPAN_KIND_INTERNAL", Start: base + 180e6, End: base + 190e6},
					}}},
				},
				{
					Resource: model.Resource{Attributes: []model.Attr{
						model.A("service.name", "customer"),
						model.A("service.namespace", "retailmobile"),
					}},
					Scopes: []model.Scope{{Spans: []model.WireSpan{
						// Rule 2 MUST preserve cross-service INTERNAL entry (-35ms skewed)
						{Trace: tid, ID: "0000000000000012", Parent: "0000000000000008", Name: "CustomerController", Kind: "SPAN_KIND_INTERNAL", Start: base + 15e6, End: base + 100e6},
						// Same-service Hibernate wrapper inside customer -> collapsed
						{Trace: tid, ID: "0000000000000013", Parent: "0000000000000012", Name: "Criteria.list", Kind: "SPAN_KIND_INTERNAL", Start: base + 25e6, End: base + 26e6},
						{Trace: tid, ID: "0000000000000014", Parent: "0000000000000013", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 25e6, End: base + 55e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "internet.world")}},
					}}},
				},
			},
		}
		r := Normalize(tr)
		d := Compile(r)
		if d.Reason != "" {
			t.Fatalf("expected clean compilation, got reason=%q", d.Reason)
		}
		if len(d.OmittedBranches) != 0 || len(d.UncertainCalls) != 0 {
			t.Fatalf("expected zero omitted/uncertain branches, got omitted=%v uncertain=%v", d.OmittedBranches, d.UncertainCalls)
		}
		// 5-layer chain (2,3,4,5,6) + Jackson leaf (11) + remote Criteria.list (13) = 7 collapsed
		if d.CollapsedInternal != 7 {
			t.Fatalf("expected 7 collapsed INTERNAL spans, got %d", d.CollapsedInternal)
		}
		if d.AlignedServers["0000000000000012"] == 0 {
			t.Fatalf("expected cross-service CustomerController preserved and aligned, got %v", d.AlignedServers)
		}
		if d.AsyncBranches["0000000000000009"] != "overrunning-async" {
			t.Fatalf("expected AsyncAuditTask preserved as overrunning-async, got %v", d.AsyncBranches)
		}
		dbTarget := "db//retailmobile//internet.world"
		m := map[EdgeKey]*Edge{}
		Catalog(m, r)
		compiled, err := CompileRules(Scenario{Rules: []Rule{{Target: dbTarget, AdditionalRTTMS: 3}}}, Edges(m))
		if err != nil {
			t.Fatal(err)
		}
		o := Simulate(r, d, compiled)
		// 2 foreground DB calls (7, 14) -> +6ms; 1 async DB call (10) -> AsyncHits[0] == 1, +0ms foreground
		if o.Baseline.NS != 200e6 || o.Simulated.NS != 206e6 || o.Hits[0] != 2 || o.AsyncHits[0] != 1 {
			t.Fatalf("expected 200ms -> 206ms (hits=2, asyncHits=1), got %d -> %d hits=%v asyncHits=%v", o.Baseline.NS, o.Simulated.NS, o.Hits, o.AsyncHits)
		}
	})

	t.Run("parallel_fork_with_sequential_calls_preserved", func(t *testing.T) {
		tid := "000000000000000000000000000000c2"
		tr := model.Trace{
			Batches: []model.Batch{{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "orders"),
					model.A("service.namespace", "shop"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					// Root SERVER [0, 100]
					{Trace: tid, ID: "0000000000000001", Name: "/checkout", Kind: "SPAN_KIND_SERVER", Start: base, End: base + 100e6, Attributes: []model.Attr{model.A("http.route", "/checkout")}},
					// Parallel fork branch A [10, 60] containing 2 sequential DB calls (db1 [10,30] -> db2 [35,60])
					// Rule 4 MUST preserve taskA, while collapsing inner single-call wrapper repoA!
					{Trace: tid, ID: "0000000000000002", Parent: "0000000000000001", Name: "CompletableFuture.taskA", Kind: "SPAN_KIND_INTERNAL", Start: base + 10e6, End: base + 60e6},
					{Trace: tid, ID: "0000000000000003", Parent: "0000000000000002", Name: "OrderRepo.load", Kind: "SPAN_KIND_INTERNAL", Start: base + 10e6, End: base + 30e6},
					{Trace: tid, ID: "0000000000000004", Parent: "0000000000000003", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 10e6, End: base + 30e6, Attributes: []model.Attr{model.A("db.system.name", "postgres"), model.A("db.namespace", "orders-db")}},
					{Trace: tid, ID: "0000000000000005", Parent: "0000000000000002", Name: "UPDATE", Kind: "SPAN_KIND_CLIENT", Start: base + 35e6, End: base + 60e6, Attributes: []model.Attr{model.A("db.system.name", "postgres"), model.A("db.namespace", "orders-db")}},
					// Overlapping sibling branch B [15, 50] calling inventory RPC
					{Trace: tid, ID: "0000000000000006", Parent: "0000000000000001", Name: "POST /reserve", Kind: "SPAN_KIND_CLIENT", Start: base + 15e6, End: base + 50e6, Attributes: []model.Attr{model.A("peer.service", "inventory")}},
				}}},
			}},
		}
		r := Normalize(tr)
		d := Compile(r)
		if d.Reason != "" {
			t.Fatalf("expected clean compilation, got reason=%q", d.Reason)
		}
		// Only OrderRepo.load (3) collapsed; CompletableFuture.taskA (2) preserved by Rule 4
		if d.CollapsedInternal != 1 {
			t.Fatalf("expected exactly 1 collapsed INTERNAL span (OrderRepo.load), got %d", d.CollapsedInternal)
		}
		dbTarget := "db//shop//orders-db"
		m := map[EdgeKey]*Edge{}
		Catalog(m, r)
		compiled, err := CompileRules(Scenario{Rules: []Rule{{Target: dbTarget, AdditionalRTTMS: 3}}}, Edges(m))
		if err != nil {
			t.Fatal(err)
		}
		o := Simulate(r, d, compiled)
		// Because taskA was preserved, db1 and db2 stay SERIAL (+3ms + +3ms = +6ms), NOT parallel (+3ms)!
		if o.Baseline.NS != 100e6 || o.Simulated.NS != 106e6 || o.Hits[0] != 2 {
			t.Fatalf("expected 100ms -> 106ms (+6ms serial inside parallel fork), got %d -> %d hits=%v", o.Baseline.NS, o.Simulated.NS, o.Hits)
		}
	})

	t.Run("unspecified_kind_and_client_wrapper_collapsed", func(t *testing.T) {
		tid := "000000000000000000000000000000c3"
		tr := model.Trace{
			Batches: []model.Batch{{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "gateway"),
					model.A("service.namespace", "shop"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					{Trace: tid, ID: "0000000000000001", Name: "/order", Kind: "SPAN_KIND_SERVER", Start: base, End: base + 100e6, Attributes: []model.Attr{model.A("http.route", "/order")}},
					// Custom framework span with SPAN_KIND_UNSPECIFIED ("0")
					{Trace: tid, ID: "0000000000000002", Parent: "0000000000000001", Name: "CustomFilter", Kind: "SPAN_KIND_UNSPECIFIED", Start: base + 5e6, End: base + 40e6},
					// Redundant pool CLIENT wrapper around physical JDBC CLIENT
					{Trace: tid, ID: "0000000000000003", Parent: "0000000000000002", Name: "jdbc.pool", Kind: "SPAN_KIND_CLIENT", Start: base + 10e6, End: base + 35e6, Attributes: []model.Attr{model.A("db.system.name", "postgres"), model.A("db.namespace", "orders-db")}},
					{Trace: tid, ID: "0000000000000004", Parent: "0000000000000003", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 11e6, End: base + 34e6, Attributes: []model.Attr{model.A("db.system.name", "postgres"), model.A("db.namespace", "orders-db")}},
				}}},
			}},
		}
		r := Normalize(tr)
		d := Compile(r)
		if d.Reason != "" || d.CollapsedInternal != 2 {
			t.Fatalf("expected UNSPECIFIED + Wrapper collapsed (2), got reason=%q collapsed=%d", d.Reason, d.CollapsedInternal)
		}
		dbTarget := "db//shop//orders-db"
		m := map[EdgeKey]*Edge{}
		Catalog(m, r)
		compiled, err := CompileRules(Scenario{Rules: []Rule{{Target: dbTarget, AdditionalRTTMS: 4}}}, Edges(m))
		if err != nil {
			t.Fatal(err)
		}
		o := Simulate(r, d, compiled)
		if o.Baseline.NS != 100e6 || o.Simulated.NS != 104e6 || o.Hits[0] != 1 {
			t.Fatalf("expected 100ms -> 104ms (hits=1), got %d -> %d hits=%v", o.Baseline.NS, o.Simulated.NS, o.Hits)
		}
	})
}

func TestTTGS9OrphanReattachmentAndEnterpriseResilience(t *testing.T) {
	base := fixture.Epoch * 1e9
	tid := "000000000000000000000000000000d9"

	tr := model.Trace{
		Batches: []model.Batch{
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "retail-mobile"),
					model.A("service.namespace", "retailmobile"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					// Root SERVER [0, 300]
					{Trace: tid, ID: "0000000000000001", Name: "/mrt/dashboard", Kind: "SPAN_KIND_SERVER", Start: base, End: base + 300e6, Attributes: []model.Attr{model.A("http.route", "/mrt/dashboard")}},
					// Post-flush Spring Filter INTERNAL [2, 310] (+10ms after SERVER flush, wraps foreground calls)
					{Trace: tid, ID: "0000000000000002", Parent: "0000000000000001", Name: "SpringSecurityFilter", Kind: "SPAN_KIND_INTERNAL", Start: base + 2e6, End: base + 310e6},
					// Outbound POST to IP 10.32.44.30 [20, 120] whose downstream rating SERVER lost its parentSpanId
					{Trace: tid, ID: "0000000000000003", Parent: "0000000000000002", Name: "POST", Kind: "SPAN_KIND_CLIENT", Start: base + 20e6, End: base + 120e6, Attributes: []model.Attr{model.A("server.address", "10.32.44.30")}},
					// Outbound POST to besprod [240, 305] with +5ms timer jitter past root end (300ms)
					{Trace: tid, ID: "0000000000000004", Parent: "0000000000000002", Name: "POST", Kind: "SPAN_KIND_CLIENT", Start: base + 240e6, End: base + 305e6, Attributes: []model.Attr{model.A("peer.service", "besprod")}},
				}}},
			},
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "rating"),
					model.A("service.namespace", "retailmobile"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					// Orphan SERVER /v1/rating/approved-rating [25, 115] (missing intermediate gateway span ffffffffffffffff)
					// Matches unpaired CLIENT 0000000000000003 [20, 120]!
					{Trace: tid, ID: "0000000000000010", Parent: "ffffffffffffffff", Name: "/v1/rating/approved-rating", Kind: "SPAN_KIND_SERVER", Start: base + 25e6, End: base + 115e6, Attributes: []model.Attr{model.A("http.route", "/v1/rating/approved-rating")}},
					{Trace: tid, ID: "0000000000000011", Parent: "0000000000000010", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 35e6, End: base + 95e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "rating-db")}},
				}}},
			},
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "portfolio"),
					model.A("service.namespace", "retailmobile"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					// Orphan SERVER /portfolio/assets [140, 220] with NO matching CLIENT span at all (uninstrumented proxy)
					{Trace: tid, ID: "0000000000000020", Parent: "eeeeeeeeeeeeeeee", Name: "/portfolio/assets", Kind: "SPAN_KIND_SERVER", Start: base + 140e6, End: base + 220e6, Attributes: []model.Attr{model.A("http.route", "/portfolio/assets")}},
					{Trace: tid, ID: "0000000000000021", Parent: "0000000000000020", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 150e6, End: base + 200e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "portfolio-db")}},
				}}},
			},
		},
	}

	r := Normalize(tr)
	d := Compile(r)
	if d.Reason != "" {
		t.Fatalf("expected clean ttgs-9 compilation, got reason=%q", d.Reason)
	}
	if len(d.OmittedBranches) != 0 || len(d.UncertainCalls) != 0 {
		t.Fatalf("expected zero omitted/uncertain branches, got omitted=%v uncertain=%v", d.OmittedBranches, d.UncertainCalls)
	}
	if d.ReattachedOrphans["0000000000000010"] != "0000000000000003" {
		t.Fatalf("expected /v1/rating/approved-rating paired to CLIENT 0000000000000003, got %v", d.ReattachedOrphans)
	}
	if d.ReattachedOrphans["0000000000000020"] == "" {
		t.Fatalf("expected /portfolio/assets re-attached into foreground, got %v", d.ReattachedOrphans)
	}

	m := map[EdgeKey]*Edge{}
	Catalog(m, r)
	edges := Edges(m)

	// 1) +5ms on portfolio-db (inside orphan /portfolio/assets) -> must add +5ms (300ms -> 305ms), NOT +0ms!
	rPort, err := CompileRules(Scenario{Rules: []Rule{{Target: "db//retailmobile//portfolio-db", AdditionalRTTMS: 5}}}, edges)
	if err != nil {
		t.Fatal(err)
	}
	oPort := Simulate(r, d, rPort)
	if oPort.Baseline.NS != 300e6 || oPort.Simulated.NS != 305e6 || oPort.Hits[0] != 1 {
		t.Fatalf("portfolio-db: expected 300ms -> 305ms (hits=1), got %d -> %d hits=%v", oPort.Baseline.NS, oPort.Simulated.NS, oPort.Hits)
	}

	// 2) +4ms on rating-db (inside orphan /v1/rating/approved-rating paired to CLIENT) -> must add +4ms!
	rRat, err := CompileRules(Scenario{Rules: []Rule{{Target: "db//retailmobile//rating-db", AdditionalRTTMS: 4}}}, edges)
	if err != nil {
		t.Fatal(err)
	}
	oRat := Simulate(r, d, rRat)
	if oRat.Baseline.NS != 300e6 || oRat.Simulated.NS != 304e6 || oRat.Hits[0] != 1 {
		t.Fatalf("rating-db: expected 300ms -> 304ms (hits=1), got %d -> %d hits=%v asyncHits=%v async=%v rRat=%v calls=%+v", oRat.Baseline.NS, oRat.Simulated.NS, oRat.Hits, oRat.AsyncHits, d.AsyncBranches, rRat, r.Calls)
	}

	// 3) +6ms on besprod (same-service CLIENT with +5ms post-root jitter) -> must add +6ms!
	rBes, err := CompileRules(Scenario{Rules: []Rule{{Target: "/retailmobile/besprod", AdditionalRTTMS: 6}}}, edges)
	if err != nil {
		t.Fatal(err)
	}
	oBes := Simulate(r, d, rBes)
	if oBes.Baseline.NS != 300e6 || oBes.Simulated.NS != 306e6 || oBes.Hits[0] != 1 {
		t.Fatalf("besprod: expected 300ms -> 306ms (hits=1), got %d -> %d hits=%v", oBes.Baseline.NS, oBes.Simulated.NS, oBes.Hits)
	}
}

func TestTTGS9BrokenOverlappingWrapperAndSameServiceServer(t *testing.T) {
	base := fixture.Epoch * 1e9
	tid := "000000000000000000000000000000da"
	tr := model.Trace{
		Batches: []model.Batch{
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "cnl-application"),
					model.A("service.namespace", "cnl"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					{Trace: tid, ID: "0000000000000001", Name: "/application/inquiry/application-limits", Kind: "SPAN_KIND_SERVER", Start: base, End: base + 41e6, Attributes: []model.Attr{model.A("http.route", "/application/inquiry/application-limits")}},
					// First DB call directly under root [1, 2]
					{Trace: tid, ID: "0000000000000002", Parent: "0000000000000001", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 1e6, End: base + 2e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "bkuservice")}},
					// Outer enclosing INTERNAL wrapper [0.5, 40] overlapping DB #1 with broken nested same-service SERVER [2.5, 10]
					{Trace: tid, ID: "0000000000000003", Parent: "0000000000000001", Name: "ApplicationLimitsController", Kind: "SPAN_KIND_INTERNAL", Start: base + 500_000, End: base + 40e6},
					{Trace: tid, ID: "0000000000000004", Parent: "0000000000000003", Name: "inner-servlet", Kind: "SPAN_KIND_SERVER", Start: base + 2_500_000, End: base + 10e6},
					// Two overlapping DB calls (#2 [3, 12] exceeds inner-servlet end 10ms, #3 [3, 9])
					{Trace: tid, ID: "0000000000000005", Parent: "0000000000000004", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 3e6, End: base + 12e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "bkuservice")}},
					{Trace: tid, ID: "0000000000000006", Parent: "0000000000000004", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 3e6, End: base + 9e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "bkuservice")}},
					// Downstream RPC to cnl-limit [14, 26]
					{Trace: tid, ID: "0000000000000007", Parent: "0000000000000003", Name: "POST", Kind: "SPAN_KIND_CLIENT", Start: base + 14e6, End: base + 26e6, Attributes: []model.Attr{model.A("peer.service", "cnl-limit")}},
				}}},
			},
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "cnl-limit"),
					model.A("service.namespace", "cnl"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					{Trace: tid, ID: "0000000000000008", Parent: "0000000000000007", Name: "/limits/inquiry", Kind: "SPAN_KIND_SERVER", Start: base + 15e6, End: base + 25e6, Attributes: []model.Attr{model.A("http.route", "/limits/inquiry")}},
					{Trace: tid, ID: "0000000000000009", Parent: "0000000000000008", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 16e6, End: base + 20e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "bkuservice")}},
					{Trace: tid, ID: "0000000000000010", Parent: "0000000000000008", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 21e6, End: base + 24e6, Attributes: []model.Attr{model.A("db.system.name", "oracle"), model.A("db.namespace", "bkuservice")}},
				}}},
			},
		},
	}

	r := Normalize(tr)
	d := Compile(r)
	if d.Reason != "" || len(d.OmittedBranches) != 0 {
		t.Fatalf("expected clean compilation with zero omitted branches, got reason=%q omitted=%v", d.Reason, d.OmittedBranches)
	}
	m := map[EdgeKey]*Edge{}
	Catalog(m, r)
	rules, err := CompileRules(Scenario{Rules: []Rule{{Target: "db//cnl//bkuservice", AdditionalRTTMS: 1}}}, Edges(m))
	if err != nil {
		t.Fatal(err)
	}
	o := Simulate(r, d, rules)
	// #1 (+1) + max(#2 (+1), #3 (+1)) + #4 (+1) + #5 (+1) = +4ms (41ms -> 45ms), hits=5
	if o.Baseline.NS != 41e6 || o.Simulated.NS != 45e6 || o.Hits[0] != 5 {
		t.Fatalf("expected 41ms -> 45ms (+4ms across 5 DB calls), got %d -> %d hits=%v", o.Baseline.NS, o.Simulated.NS, o.Hits)
	}
}
