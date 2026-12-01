package engine

import (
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
