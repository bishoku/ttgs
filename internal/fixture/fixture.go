// Package fixture describes ten interacting synthetic services. All time is UTC.
package fixture

import (
	"fmt"
	"ttgs/internal/model"
)

const Epoch int64 = 1764547200

var Cases = []string{
	"serial-db", "parallel-db", "barriers", "serial-rpc", "fanout", "nested",
	"pair", "slack20", "slack10", "detached", "control", "missing",
	"skew-early-server", "skew-late-server", "skew-server-flush", "skew-multihop-chain",
	"jitter-local-overlap", "unannotated-parallel", "async-kafka-consumer", "async-overrun-root",
	"async-overrun-nested", "async-detached-root", "recovered-gateway-root", "partial-severe-skew",
}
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
	addWithLinks := func(svc int, p, name, kind string, start, end int, links []string, attrs ...model.Attr) string {
		seq++
		id := fmt.Sprintf("%016x", seq)
		s := model.WireSpan{Trace: trace, ID: id, Parent: p, Name: name, Kind: "SPAN_KIND_" + kind, Start: base + int64(start)*1e6, End: base + int64(end)*1e6, Attributes: attrs}
		for _, ls := range links {
			s.Links = append(s.Links, struct {
				Trace string `json:"traceId"`
				Span  string `json:"spanId"`
			}{Trace: trace, Span: ls})
		}
		t.Batches = append(t.Batches, model.Batch{Resource: model.Resource{Attributes: []model.Attr{model.A("service.name", Services[svc]), model.A("service.namespace", "shop"), model.A("deployment.environment.name", "test")}}, Scopes: []model.Scope{{Spans: []model.WireSpan{s}}}})
		return id
	}
	add := func(svc int, p, name, kind string, start, end int, attrs ...model.Attr) string {
		return addWithLinks(svc, p, name, kind, start, end, nil, attrs...)
	}
	var root string
	if c != "recovered-gateway-root" {
		root = add(0, "", c, "SERVER", 0, rootMS, model.A("http.route", route))
	}
	rpc := func(src, dst int, p string, start, end int, attrs ...model.Attr) string {
		client := add(src, p, "call "+Services[dst], "CLIENT", start, end, attrs...)
		return add(dst, client, "handle", "SERVER", start+1, end-1)
	}
	db := func(p string, j, start, end int, attrs ...model.Attr) {
		attrs = append(attrs, model.A("db.system.name", "oracle"), model.A("db.namespace", "orders-main"))
		add(j, p, "query", "CLIENT", start, end, attrs...)
	}
	dbCustom := func(p string, j, start, end int, sys, addr, ns string, attrs ...model.Attr) {
		attrs = append(attrs, model.A("db.system.name", sys), model.A("server.address", addr), model.A("db.namespace", ns))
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
	case "skew-early-server":
		client := add(0, root, "call orders", "CLIENT", 20, 110)
		server := add(1, client, "POST /orders", "SERVER", -25, 55)
		db(server, 1, -20, -10)
		db(server, 1, -5, 5)
		db(server, 1, 10, 20)
	case "skew-late-server":
		client := add(0, root, "call payment", "CLIENT", 30, 130)
		server := add(3, client, "POST /charge", "SERVER", 90, 175)
		dbCustom(server, 3, 100, 130, "postgresql", "pg-ledger", "ledger-db")
		dbCustom(server, 3, 135, 165, "postgresql", "pg-ledger", "ledger-db")
	case "skew-server-flush":
		client := add(0, root, "call orders", "CLIENT", 25, 115)
		add(0, client, "serialize request", "INTERNAL", 26, 29)
		server := addWithLinks(1, client, "POST /orders", "SERVER", 23, 119, []string{"00000000000000ff"})
		db(server, 1, 30, 60)
		db(server, 1, 65, 95)
	case "skew-multihop-chain":
		c1 := add(0, root, "call orders", "CLIENT", 15, 165)
		s1 := add(1, c1, "GET /orders", "SERVER", -15, 125)
		c2 := add(1, s1, "call risk", "CLIENT", 10, 90)
		s2 := add(5, c2, "POST /score", "SERVER", 65, 135)
		db(s2, 5, 75, 115)
	case "jitter-local-overlap":
		p := rpc(0, 2, root, 20, 120)
		dbCustom(p, 2, 20, 60, "redis", "redis-cache", "catalog-cache")
		db(p, 2, 25, 95)
	case "unannotated-parallel":
		pCat := rpc(0, 2, root, 15, 95)
		dbCustom(pCat, 2, 20, 40, "redis", "redis-cache", "catalog-cache")
		dbCustom(pCat, 2, 45, 65, "redis", "redis-cache", "catalog-cache")
		pStock := rpc(0, 7, root, 15, 105)
		for k := 0; k < 5; k++ {
			s := 20 + 15*k
			db(pStock, 7, s, s+10)
		}
		rpc(0, 8, root, 15, 120)
	case "async-kafka-consumer":
		p := rpc(0, 1, root, 10, 140)
		db(p, 1, 15, 30)
		db(p, 1, 35, 50)
		db(p, 1, 55, 70)
		prod := add(1, p, "publish order-events", "PRODUCER", 75, 95, model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "order-events"))
		cons := add(9, prod, "consume order-events", "CONSUMER", 100, 420, model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "order-events"))
		db(cons, 9, 120, 200)
		db(cons, 9, 220, 350)
	case "async-overrun-root":
		p := rpc(0, 3, root, 20, 90)
		dbCustom(p, 3, 25, 75, "postgresql", "pg-ledger", "ledger-db")
		bg := add(0, root, "async audit flush", "INTERNAL", 140, 260)
		rpc(0, 9, bg, 150, 240)
	case "async-overrun-nested":
		p := rpc(0, 1, root, 10, 150)
		db(p, 1, 20, 50)
		db(p, 1, 55, 85)
		warm := add(1, p, "async cache warm", "INTERNAL", 120, 220)
		dbCustom(warm, 1, 130, 210, "redis", "redis-cache", "catalog-cache")
	case "async-detached-root":
		p := rpc(0, 1, root, 10, 120)
		db(p, 1, 20, 70)
		prod := add(1, p, "publish shipping", "PRODUCER", 80, 100, model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "shipping-events"))
		cons := addWithLinks(8, "", "consume shipping", "CONSUMER", 110, 350, []string{prod}, model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "shipping-events"))
		db(cons, 8, 130, 210)
	case "recovered-gateway-root":
		s := add(1, "000000000000ffff", "GET /orders/recover", "SERVER", 0, rootMS, model.A("http.route", route))
		c := add(1, s, "call payment", "CLIENT", 20, 95)
		add(3, c, "POST /authorize", "SERVER", -10, 60)
		db(s, 1, 110, 150)
	case "partial-severe-skew":
		db(root, 0, 15, 55)
		bad := add(1, root, "unaligned batch", "INTERNAL", -25, 240)
		rpc(1, 9, bad, 160, 230)
	}
	return t
}
