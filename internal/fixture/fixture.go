// Package fixture describes ten interacting synthetic services. All time is UTC.
package fixture

import (
	"fmt"
	"ttgs/internal/model"
)

const Epoch int64 = 1764547200

var Cases = []string{"serial-db", "parallel-db", "barriers", "serial-rpc", "fanout", "nested", "pair", "slack20", "slack10", "detached", "control", "missing"}
var Services = []string{"gateway", "orders", "catalog", "payment", "ledger", "risk", "identity", "stock", "shipping", "audit"}

func Make(i int) model.Trace {
	c := Cases[i%len(Cases)]
	return makeCase(i, c, "/"+c, 180)
}

// RankingTrace alternates two endpoints over a 40-second cohort. Every tenth
// request per endpoint uses its rare path (two samples in the upper decile).
func RankingTrace(i int) model.Trace {
	return RankingTraceWithRarePath(i, i/2%10 == 9)
}

// RankingTraceWithRarePath keeps the endpoint and slot identity fixed while
// allowing a cohort to choose the common or rare path for that request.
func RankingTraceWithRarePath(i int, rare bool) model.Trace {
	if i%2 == 0 {
		if rare {
			return makeCase(i, "parallel-db", "/steady", 330)
		}
		return makeCase(i, "serial-db", "/steady", 180)
	}
	if rare {
		return makeCase(i, "serial-db", "/tail", 220)
	}
	return makeCase(i, "parallel-db", "/tail", 180)
}

// SamplingTrace alternates two endpoints with six rare requests per hundred.
// DB call count distinguishes the paths on /barrier, but is constant on /tail.
func SamplingTrace(i int) model.Trace {
	rare := i/2%100 >= 94
	if i%2 == 0 {
		if rare {
			return makeCase(i, "barriers", "/barrier", 330)
		}
		return makeCase(i, "parallel-db", "/barrier", 180)
	}
	if rare {
		return makeCase(i, "serial-db", "/tail", 220)
	}
	return makeCase(i, "parallel-db-40", "/tail", 180)
}

// ResponseBoundaryTrace has one foreground DB call and a branch that extends
// beyond the root response. Neither branch has a TTGS attribute.
func ResponseBoundaryTrace(i int) model.Trace {
	return makeCase(i, "response-boundary", "/response-boundary", 180)
}

// PartialResponseTrace contains one modeled call and two branches whose
// response dependencies are missing from the recorded trace.
func PartialResponseTrace(i int) model.Trace {
	return makeCase(i, "partial-response", "/partial-response", 180)
}

// CrossServiceBoundaryTrace has a 2 ms early start and 30 ms late end.
func CrossServiceBoundaryTrace(i int) model.Trace {
	return makeCase(i, "cross-service-boundary", "/cross-service-boundary", 180)
}

func SkewedRPCTrace(i int) model.Trace {
	return makeCase(i, "skewed-rpc", "/skewed-rpc", 180)
}

func makeCase(i int, c, route string, rootMS int) model.Trace {
	trace := fmt.Sprintf("%032x", i+1)
	base := (Epoch + int64(i)) * 1e9
	seq := 0
	var t model.Trace
	add := func(svc int, p, name, kind string, start, end int, attrs ...model.Attr) string {
		seq++
		id := fmt.Sprintf("%016x", seq)
		s := model.WireSpan{Trace: trace, ID: id, Parent: p, Name: name, Kind: "SPAN_KIND_" + kind, Start: base + int64(start)*1e6, End: base + int64(end)*1e6, Attributes: attrs}
		t.Batches = append(t.Batches, model.Batch{Resource: model.Resource{Attributes: []model.Attr{model.A("service.name", Services[svc]), model.A("service.namespace", "shop"), model.A("deployment.environment.name", "test")}}, Scopes: []model.Scope{{Spans: []model.WireSpan{s}}}})
		return id
	}
	root := add(0, "", c, "SERVER", 0, rootMS, model.A("http.route", route))
	rpc := func(src, dst int, p string, start, end int, attrs ...model.Attr) string {
		client := add(src, p, "call "+Services[dst], "CLIENT", start, end, attrs...)
		return add(dst, client, "handle", "SERVER", start+1, end-1)
	}
	db := func(p string, j, start, end int, attrs ...model.Attr) {
		attrs = append(attrs, model.A("db.system.name", "oracle"), model.A("db.namespace", "orders-main"))
		add(j, p, "query", "CLIENT", start, end, attrs...)
	}
	join := model.A("ttgs.join", "all")
	switch c {
	case "serial-db", "barriers", "parallel-db", "parallel-db-40":
		p := rpc(0, 1, root, 1, 179)
		n := 40
		if c == "parallel-db" {
			n = 10
		}
		for k := 0; k < n; k++ {
			s := 5 + 4*k
			if c == "parallel-db" || c == "parallel-db-40" {
				s = 5
			}
			if c == "barriers" {
				s = 5 + 20*(k/5)
			}
			db(p, 1, s, s+3, join)
		}
	case "serial-rpc", "fanout":
		for k := 0; k < 3; k++ {
			s := 5 + 40*k
			if c == "fanout" {
				s = 5
			}
			rpc(0, 2+k, root, s, s+30, join)
		}
	case "nested":
		p := rpc(0, 5, root, 5, 105)
		rpc(5, 6, p, 15, 65)
	case "pair":
		rpc(0, 7, root, 10, 60)
	case "slack20", "slack10":
		end := 80
		if c == "slack10" {
			end = 90
		}
		rpc(0, 7, root, 10, end, join)
		rpc(0, 8, root, 10, 100, join)
	case "skewed-rpc":
		client := add(0, root, "call orders", "CLIENT", 20, 100)
		server := add(1, client, "handle", "SERVER", 70, 140)
		db(server, 1, 75, 80)
		db(server, 1, 90, 98)
	case "partial-response":
		db(root, 0, 10, 20)
		rpc(0, 2, "eeeeeeeeeeeeeeee", 30, 60)
		task := add(0, root, "dispatch", "PRODUCER", 40, 100)
		rpc(0, 9, task, 50, 90)
	case "cross-service-boundary":
		db(root, 0, 10, 20)
		task := add(1, root, "dispatch", "INTERNAL", -2, 210)
		rpc(1, 9, task, 170, 200)
	case "response-boundary":
		db(root, 0, 10, 20)
		background := add(0, root, "dispatch", "INTERNAL", 160, 210)
		rpc(0, 9, background, 170, 200)
	case "detached":
		rpc(0, 9, root, 170, 210, model.A("ttgs.detached", "true"))
	case "missing":
		db("eeeeeeeeeeeeeeee", 1, 4, 8)
	}
	return t
}
