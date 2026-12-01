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
