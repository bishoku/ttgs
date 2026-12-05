package engine

import (
	"encoding/json"
	"testing"
	"ttgs/internal/fixture"
	"ttgs/internal/model"
)

func TestCanonicalCalls(t *testing.T) {
	x := fixture.Make(0)
	x.Batches = append(x.Batches, x.Batches[0])
	r := Normalize(x)
	if len(r.Calls) != 41 || !r.Calls[0].Paired || r.Quality["duplicate"] != 1 {
		t.Fatal(r.Calls, r.Quality)
	}
	if Normalize(fixture.Make(11)).Quality["orphan"] != 1 {
		t.Fatal("orphan")
	}
	s := &x.Batches[3].Scopes[0].Spans[0]
	s.Attributes = []model.Attr{model.A("db.system", "oracle"), model.A("db.name", "orders-main")}
	if Normalize(x).Calls[1].Target != r.Calls[1].Target {
		t.Fatal("legacy DB")
	}
}
func TestDBWrapperAndIdentity(t *testing.T) {
	x := fixture.Make(0)
	db := x.Batches[3]
	old := db.Scopes[0].Spans[0]
	parent := old
	parent.ID = "000000000000ffff"
	parent.Attributes = append(append([]model.Attr{}, old.Attributes...), model.A("ttgs.db.level", "wrapper"))
	old.Parent = parent.ID
	db.Scopes = []model.Scope{{Spans: []model.WireSpan{parent, old}}}
	x.Batches[3] = db
	r := Normalize(x)
	if len(r.Calls) != 41 {
		t.Fatal("double charge")
	}
	x.Batches[4].Resource.Attributes = append([]model.Attr{model.A("service.namespace", "separate")}, x.Batches[4].Resource.Attributes...)
	span := &x.Batches[5].Scopes[0].Spans[0]
	span.Attributes = append(span.Attributes, model.A("server.address", "db2"))
	r = Normalize(x)
	targets := map[string]bool{}
	for _, c := range r.Calls {
		if c.Type == "db" {
			targets[c.Target] = true
		}
	}
	if len(targets) != 3 {
		t.Fatal(targets)
	}
}

func TestOTelAttributeFallbacksAndRecoveredRoot(t *testing.T) {
	raw := []byte(`{
		"resourceSpans": [{
			"resource": {"attributes": [
				{"key": "service.name", "value": {"stringValue": "orders"}},
				{"key": "k8s.namespace.name", "value": {"stringValue": "core"}},
				{"key": "k8s.cluster.name", "value": {"stringValue": "prod"}},
				{"key": "cloud.region", "value": {"stringValue": "eu-west-1"}}
			]},
			"scopeSpans": [{"spans": [
				{
					"traceId": "00000000000000000000000000000010",
					"spanId": "0000000000000002",
					"parentSpanId": "0000000000000001",
					"name": "OrdersService/GetOrder",
					"kind": 2,
					"startTimeUnixNano": "1764547200000000000",
					"endTimeUnixNano": "1764547200100000000",
					"attributes": [
						{"key": "rpc.service", "value": {"stringValue": "OrdersService"}},
						{"key": "rpc.method", "value": {"stringValue": "GetOrder"}},
						{"key": "ttgs.detached", "value": {"boolValue": false}},
						{"key": "retry.count", "value": {"intValue": 2}}
					]
				},
				{
					"traceId": "00000000000000000000000000000010",
					"spanId": "0000000000000003",
					"parentSpanId": "0000000000000002",
					"name": "SELECT",
					"kind": 3,
					"startTimeUnixNano": "1764547200010000000",
					"endTimeUnixNano": "1764547200040000000",
					"attributes": [
						{"key": "db.system.name", "value": {"stringValue": "postgresql"}},
						{"key": "db.namespace", "value": {"stringValue": "orders"}},
						{"key": "net.peer.name", "value": {"stringValue": "pg-primary"}}
					]
				}
			]}]
		}]
	}`)
	var tr model.Trace
	if err := json.Unmarshal(raw, &tr); err != nil {
		t.Fatal(err)
	}
	r := Normalize(tr)
	if !r.RecoveredRoot || r.Root != "0000000000000002" || r.Endpoint != "prod/core/orders · OrdersService/GetOrder" || r.Quality["orphan"] != 0 {
		t.Fatalf("unexpected recovered root normalization: %+v", r)
	}
	if len(r.Calls) != 2 || r.Calls[0].Target != "prod/core/orders" || r.Calls[1].Target != "db/prod/core/pg-primary/orders" {
		t.Fatalf("unexpected call target: %+v", r.Calls)
	}
	d := Compile(r)
	if d.Reason != "" || !d.RecoveredRoot || d.Replay(nil).NS != 100e6 {
		t.Fatalf("unexpected recovered DAG: %+v", d)
	}
}

func TestEnterpriseNormalizationDedupeMultiRootAndRetries(t *testing.T) {
	base := fixture.Epoch * 1e9
	// 1. Nested Hibernate/Hikari CLIENT wrapper over physical JDBC CLIENT + messaging.destination + dominant root recovery + retry servers.
	tr := model.Trace{
		Batches: []model.Batch{
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "retail-mobile"),
					model.A("service.namespace", "retailmobile"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					{Trace: "00000000000000000000000000000020", ID: "0000000000000001", Name: "/mrt/login.json", Kind: "SPAN_KIND_SERVER", Start: base, End: base + 150e6, Attributes: []model.Attr{model.A("http.route", "/mrt/login.json")}},
					// Nested DB wrapper without manual ttgs.db.level=wrapper:
					{Trace: "00000000000000000000000000000020", ID: "0000000000000002", Parent: "0000000000000001", Name: "Session.saveOrUpdate", Kind: "SPAN_KIND_CLIENT", Start: base + 10e6, End: base + 50e6, Attributes: []model.Attr{model.A("db.system", "oracle"), model.A("db.name", "internet.world")}},
					{Trace: "00000000000000000000000000000020", ID: "0000000000000003", Parent: "0000000000000002", Name: "SELECT", Kind: "SPAN_KIND_CLIENT", Start: base + 12e6, End: base + 48e6, Attributes: []model.Attr{model.A("db.system", "oracle"), model.A("db.name", "internet.world")}},
					// Bare POST with peer.service + retry servers:
					{Trace: "00000000000000000000000000000020", ID: "0000000000000004", Parent: "0000000000000001", Name: "POST", Kind: "SPAN_KIND_CLIENT", Start: base + 55e6, End: base + 120e6, Attributes: []model.Attr{model.A("peer.service", "customer")}},
					// Stray tiny PRODUCER root without parent:
					{Trace: "00000000000000000000000000000020", ID: "0000000000000009", Name: "publish CustomerHistoryProd", Kind: "SPAN_KIND_PRODUCER", Start: base + 130e6, End: base + 135e6, Attributes: []model.Attr{model.A("messaging.destination", "CustomerHistoryProd")}},
				}}},
			},
			{
				Resource: model.Resource{Attributes: []model.Attr{
					model.A("service.name", "customer"),
					model.A("service.namespace", "retailmobile"),
				}},
				Scopes: []model.Scope{{Spans: []model.WireSpan{
					{Trace: "00000000000000000000000000000020", ID: "0000000000000005", Parent: "0000000000000004", Name: "attempt1", Kind: "SPAN_KIND_SERVER", Start: base + 56e6, End: base + 80e6, Status: struct {
						Code any `json:"code"`
					}{Code: 2}},
					{Trace: "00000000000000000000000000000020", ID: "0000000000000006", Parent: "0000000000000004", Name: "attempt2", Kind: "SPAN_KIND_SERVER", Start: base + 85e6, End: base + 118e6},
				}}},
			},
		},
	}
	r := Normalize(tr)
	if r.Quality["deduped-wrapper"] != 1 {
		t.Fatalf("expected 1 deduped wrapper, got %+v", r.Quality)
	}
	if r.Quality["multiple-roots"] != 0 || r.Quality["ambiguous-server"] != 0 || r.Root != "0000000000000001" {
		t.Fatalf("expected clean multi-root/retry normalization, got root=%s quality=%+v", r.Root, r.Quality)
	}
	if r.Spans["0000000000000004"].Op != "POST → customer" {
		t.Fatalf("expected enriched POST op, got %q", r.Spans["0000000000000004"].Op)
	}
	if r.Spans["0000000000000009"].Messaging != "CustomerHistoryProd" {
		t.Fatalf("expected v1.17 messaging.destination extracted, got %+v", r.Spans["0000000000000009"])
	}
	dbCalls, rpcCalls := 0, 0
	for _, c := range r.Calls {
		if c.Type == "db" {
			dbCalls++
		} else if c.Type == "rpc" {
			rpcCalls++
		}
	}
	if dbCalls != 1 || rpcCalls != 2 {
		t.Fatalf("expected 1 db call (deduped) and 2 rpc retry calls, got db=%d rpc=%d (%+v)", dbCalls, rpcCalls, r.Calls)
	}
}
