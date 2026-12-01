package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"
	"ttgs/internal/engine"
	"ttgs/internal/fixture"
	"ttgs/internal/store"
	"ttgs/internal/tempo"
)

func TestResumeRunAndCohort(t *testing.T) {
	s := &tempo.Source{URL: "http://fixture", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.Handler(48)}}}
	dir := t.TempDir()
	a := New(dir, "", s, 4)
	noop := func(int, int) {}
	ds := Job{ID: "11111111111111111111111111111111", Kind: "dataset", Spec: tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 48, Limit: 10, PerStratum: 2}}
	ctx := context.Background()
	if e := a.dataset(ctx, ds, noop); e != nil {
		t.Fatal(e)
	}
	var idx Index
	if e := store.Read(filepath.Join(a.dir(ds.ID), "index.json"), &idx); e != nil {
		t.Fatal(e)
	}
	if idx.Coverage["sampled-out"] != 24 {
		t.Fatal(idx.Coverage)
	}
	run := Job{ID: "22222222222222222222222222222222", Kind: "run", Dataset: ds.ID, Scenario: engine.Scenario{Rules: []engine.Rule{{Target: "db/test/shop//orders-main", AdditionalRTTMS: 3}}}}
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if e := a.run(cancelCtx, run, func(n, total int) {
		if n >= 12 {
			cancel()
		}
	}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	resumed := New(dir, "", s, 4)
	if e := resumed.run(ctx, run, noop); e != nil {
		t.Fatal(e)
	}
	var first, second Report
	if e := store.Read(filepath.Join(a.dir(run.ID), "summary.json"), &first); e != nil {
		t.Fatal(e)
	}
	run.ID = "33333333333333333333333333333333"
	if e := resumed.run(ctx, run, noop); e != nil {
		t.Fatal(e)
	}
	if e := store.Read(filepath.Join(a.dir(run.ID), "summary.json"), &second); e != nil {
		t.Fatal(e)
	}
	first.ElapsedMS = 0
	second.ElapsedMS = 0
	if !reflect.DeepEqual(first, second) || first.Overall.N != 22 || first.Excluded["sampled-out"] != 24 {
		t.Fatal("replay divergence", first, second)
	}
}
