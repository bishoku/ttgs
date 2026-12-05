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
	"orders/checkout", "payments/capture", "orders/batch-confirm", "orders/fraud-review",
	"catalog/product-detail", "cart/price-and-stock", "orders/submit-async", "payments/refund",
	"orders/reprice", "shipping/dispatch", "orders/partner-webhook", "identity/session-verify",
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
	if c != "orders/partner-webhook" {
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
	gwDB := func(p string, start, end int) {
		dbCustom(p, 0, start, end, "postgresql", "pg-gateway", "gateway-db")
	}
	invDB := func(p string, svc, start, end int) {
		dbCustom(p, svc, start, end, "postgresql", "pg-inventory", "inventory-db")
	}
	catCache := func(p string, start, end int) {
		dbCustom(p, 2, start, end, "redis", "redis-cache", "catalog-cache")
	}
	finDB := func(p string, svc, start, end int) {
		dbCustom(p, svc, start, end, "postgresql", "pg-finance", "ledger-db")
	}
	idDB := func(p string, start, end int) {
		dbCustom(p, 6, start, end, "postgresql", "pg-identity", "identity-db")
	}
	shipDB := func(p string, start, end int) {
		dbCustom(p, 8, start, end, "postgresql", "pg-shipping", "shipping-db")
	}
	auditDB := func(p string, start, end int) {
		dbCustom(p, 9, start, end, "clickhouse", "ch-audit", "audit-db")
	}
	callAudit := func(caller int, p string, start, end int) {
		sAud := rpc(caller, 9, p, start, end)
		mid := (start + end) / 2
		auditDB(sAud, start+2, mid-1)
		auditDB(sAud, mid+1, end-2)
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
	case "orders/checkout":
		gwDB(root, 2, 6)
		gwDB(root, 7, 11)
		cOrd := add(0, root, "call orders", "CLIENT", 14, 176)
		sOrd := add(1, cOrd, "POST /orders/checkout", "SERVER", -25, 131)
		db(sOrd, 1, -22, -16)
		db(sOrd, 1, -15, -9)
		sSt1 := rpc(1, 7, sOrd, -7, 15)
		invDB(sSt1, 7, -4, 3)
		invDB(sSt1, 7, 5, 12)
		sSt2 := rpc(1, 7, sOrd, 17, 39)
		invDB(sSt2, 7, 20, 27)
		invDB(sSt2, 7, 29, 36)
		sPay := rpc(1, 3, sOrd, 42, 92)
		finDB(sPay, 3, 45, 52)
		finDB(sPay, 3, 54, 61)
		sLed := rpc(3, 4, sPay, 63, 77)
		finDB(sLed, 4, 65, 69)
		finDB(sLed, 4, 71, 75)
		callAudit(3, sPay, 79, 90)
		db(sOrd, 1, 94, 102)
		callAudit(1, sOrd, 104, 116)
		callAudit(1, sOrd, 118, 129)
	case "payments/capture":
		gwDB(root, 2, 6)
		gwDB(root, 8, 12)
		cPay := add(0, root, "call payment", "CLIENT", 16, 174)
		sPay := add(3, cPay, "POST /payments/capture", "SERVER", 60, 210)
		finDB(sPay, 3, 63, 71)
		finDB(sPay, 3, 73, 81)
		sLed1 := rpc(3, 4, sPay, 84, 118)
		finDB(sLed1, 4, 87, 99)
		finDB(sLed1, 4, 102, 115)
		sLed2 := rpc(3, 4, sPay, 121, 165)
		finDB(sLed2, 4, 124, 136)
		finDB(sLed2, 4, 138, 150)
		callAudit(4, sLed2, 152, 163)
		finDB(sPay, 3, 168, 180)
		callAudit(3, sPay, 183, 206)
	case "orders/batch-confirm":
		gwDB(root, 3, 8)
		gwDB(root, 10, 15)
		cOrd := add(0, root, "call orders", "CLIENT", 20, 160)
		add(0, cOrd, "serialize batch", "INTERNAL", 21, 24)
		sOrd := addWithLinks(1, cOrd, "POST /orders/batch-confirm", "SERVER", 18, 162, []string{"00000000000000ff"})
		db(sOrd, 1, 24, 44)
		db(sOrd, 1, 48, 68)
		sShip := rpc(1, 8, sOrd, 72, 126)
		shipDB(sShip, 75, 88)
		shipDB(sShip, 91, 104)
		callAudit(8, sShip, 107, 123)
		callAudit(1, sOrd, 130, 154)
	case "orders/fraud-review":
		gwDB(root, 2, 6)
		gwDB(root, 8, 12)
		c1 := add(0, root, "call orders", "CLIENT", 15, 170)
		s1 := add(1, c1, "POST /orders/fraud-review", "SERVER", -15, 130)
		db(s1, 1, -12, -2)
		db(s1, 1, 0, 10)
		c2 := add(1, s1, "call risk", "CLIENT", 14, 104)
		s2 := add(5, c2, "POST /risk/evaluate", "SERVER", 55, 139)
		finDB(s2, 5, 57, 65)
		finDB(s2, 5, 67, 75)
		sId1 := rpc(5, 6, s2, 78, 104)
		idDB(sId1, 81, 90)
		idDB(sId1, 92, 101)
		sId2 := rpc(5, 6, s2, 107, 135)
		idDB(sId2, 110, 118)
		callAudit(6, sId2, 120, 132)
		db(s1, 1, 107, 115)
		callAudit(1, s1, 117, 128)
	case "catalog/product-detail":
		gwDB(root, 3, 8)
		gwDB(root, 10, 15)
		p1 := rpc(0, 2, root, 20, 115)
		catCache(p1, 25, 65)
		invDB(p1, 2, 30, 95)
		invDB(p1, 2, 98, 111)
		p2 := rpc(0, 2, root, 120, 172)
		catCache(p2, 124, 138)
		invDB(p2, 2, 141, 168)
	case "cart/price-and-stock":
		gwDB(root, 2, 7)
		gwDB(root, 9, 14)
		pCat := rpc(0, 2, root, 20, 100)
		catCache(pCat, 25, 45)
		catCache(pCat, 50, 70)
		invDB(pCat, 2, 74, 94)
		pStock := rpc(0, 7, root, 20, 125)
		for k := 0; k < 5; k++ {
			s := 25 + 18*k
			invDB(pStock, 7, s, s+12)
		}
		pShip := rpc(0, 8, root, 20, 140)
		shipDB(pShip, 25, 65)
		shipDB(pShip, 70, 110)
		shipDB(pShip, 114, 135)
	case "orders/submit-async":
		gwDB(root, 2, 6)
		gwDB(root, 8, 12)
		pOrd := rpc(0, 1, root, 15, 165)
		db(pOrd, 1, 20, 38)
		db(pOrd, 1, 42, 60)
		db(pOrd, 1, 64, 82)
		sPay := rpc(1, 3, pOrd, 86, 130)
		finDB(sPay, 3, 90, 106)
		finDB(sPay, 3, 110, 126)
		prod := add(1, pOrd, "publish order-events", "PRODUCER", 134, 156, model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "order-events"))
		cons := add(9, prod, "consume order-events", "CONSUMER", 160, 420, model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "order-events"))
		auditDB(cons, 175, 250)
		auditDB(cons, 265, 360)
	case "payments/refund":
		gwDB(root, 2, 7)
		gwDB(root, 9, 14)
		pPay := rpc(0, 3, root, 18, 135)
		finDB(pPay, 3, 22, 42)
		finDB(pPay, 3, 46, 66)
		sLed := rpc(3, 4, pPay, 70, 112)
		finDB(sLed, 4, 74, 90)
		finDB(sLed, 4, 94, 109)
		callAudit(3, pPay, 115, 131)
		bg := add(0, root, "async security-audit flush", "INTERNAL", 145, 260)
		sAud := rpc(0, 9, bg, 152, 248)
		auditDB(sAud, 160, 195)
		auditDB(sAud, 205, 240)
	case "orders/reprice":
		gwDB(root, 2, 6)
		gwDB(root, 8, 12)
		pOrd := rpc(0, 1, root, 16, 168)
		db(pOrd, 1, 20, 40)
		db(pOrd, 1, 44, 64)
		sCat1 := rpc(1, 2, pOrd, 68, 104)
		invDB(sCat1, 2, 72, 85)
		invDB(sCat1, 2, 88, 100)
		sCat2 := rpc(1, 2, pOrd, 108, 148)
		invDB(sCat2, 2, 112, 128)
		warm := add(2, sCat2, "async cache warm", "INTERNAL", 132, 230)
		catCache(warm, 140, 180)
		catCache(warm, 185, 222)
		callAudit(1, pOrd, 151, 164)
	case "shipping/dispatch":
		gwDB(root, 2, 6)
		gwDB(root, 8, 12)
		pOrd := rpc(0, 1, root, 16, 166)
		db(pOrd, 1, 20, 42)
		sShip := rpc(1, 8, pOrd, 46, 136)
		shipDB(sShip, 50, 62)
		shipDB(sShip, 64, 76)
		sSt1 := rpc(8, 7, sShip, 79, 99)
		invDB(sSt1, 7, 82, 89)
		invDB(sSt1, 7, 91, 96)
		sSt2 := rpc(8, 7, sShip, 101, 121)
		invDB(sSt2, 7, 104, 111)
		invDB(sSt2, 7, 113, 118)
		callAudit(8, sShip, 123, 134)
		prod := add(1, pOrd, "publish shipping-events", "PRODUCER", 140, 160, model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "shipping-events"))
		cons := addWithLinks(8, "", "consume shipping-events", "CONSUMER", 170, 360, []string{prod}, model.A("messaging.system", "kafka"), model.A("messaging.destination.name", "shipping-events"))
		shipDB(cons, 185, 250)
		shipDB(cons, 260, 330)
	case "orders/partner-webhook":
		s := add(1, "000000000000ffff", "POST /orders/partner-webhook", "SERVER", 0, rootMS, model.A("http.route", route))
		db(s, 1, 6, 24)
		db(s, 1, 28, 46)
		cPay := add(1, s, "call payment", "CLIENT", 50, 130)
		sPay := add(3, cPay, "POST /payments/authorize", "SERVER", 10, 82)
		finDB(sPay, 3, 15, 42)
		finDB(sPay, 3, 48, 76)
		db(s, 1, 135, 152)
		callAudit(1, s, 155, 174)
	case "identity/session-verify":
		gwDB(root, 4, 16)
		gwDB(root, 19, 31)
		sId := rpc(0, 6, root, 36, 140)
		idDB(sId, 42, 68)
		idDB(sId, 72, 98)
		idDB(sId, 102, 122)
		callAudit(6, sId, 124, 137)
		bad := add(9, root, "unaligned audit batch", "INTERNAL", -25, 240)
		auditDB(bad, 160, 225)
	}
	return t
}
