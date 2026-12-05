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
