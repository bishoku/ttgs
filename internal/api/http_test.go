package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
	"ttgs/internal/fixture"
	"ttgs/internal/tempo"
)

type localTransport struct{ handler http.Handler }

func (t localTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, r)
	return w.Result(), nil
}
func TestPilotWorkflow(t *testing.T) {
	dir := t.TempDir()
	if parent := os.Getenv("TTGS_PILOT_OUTPUT"); parent != "" {
		var err error
		dir, err = os.MkdirTemp(parent, "ttgs-pilot-")
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("pilot artifacts %s", dir)
	}
	a := New(dir, "", &tempo.Source{URL: "http://fixture", Tenant: "pilot", Rate: 100000, Client: &http.Client{Transport: localTransport{fixture.Handler(12)}}}, 4)
	call, wait := workflowRequests(t, a)
	var created struct{ ID string }
	call("POST", "/api/datasets", tempo.Spec{Start: fixture.Epoch, End: fixture.Epoch + 12, Query: "{}", Limit: 3}, 202, &created)
	ds := created.ID
	wait(ds)
	var idx Index
	call("GET", "/api/jobs/"+ds+"/index", nil, 200, &idx)
	var target string
	for _, e := range idx.Edges {
		if e.Type == "db" {
			target = e.Target
		}
	}
	if target == "" {
		t.Fatal("missing DB")
	}
	call("GET", "/api/jobs/"+ds+"/neighbors?service="+target, nil, 200, nil)
	var ids []string
	for _, ms := range []int{0, 3} {
		call("POST", "/api/runs", map[string]any{"Dataset": ds, "Scenario": map[string]any{"Rules": []any{map[string]any{"Target": target, "AdditionalRTTMS": ms}}}}, 202, &created)
		ids = append(ids, created.ID)
	}
	for i, id := range ids {
		wait(id)
		var rep Report
		call("GET", "/api/jobs/"+id+"/report", nil, 200, &rep)
		if rep.Overall.N != 11 || rep.Excluded["orphan"] != 1 || rep.Overall.Delta.P95 != float64(i)*120 {
			t.Fatal(rep.Overall, rep.Excluded)
		}
		if i == 1 {
			expected := map[string]float64{"test/shop/gateway · /serial-db": 120, "test/shop/gateway · /barriers": 24, "test/shop/gateway · /parallel-db": 3, "test/shop/gateway · /control": 0}
			for _, v := range rep.Endpoints {
				if want, ok := expected[v.Name]; ok {
					if v.Stats.P95Change != want {
						t.Fatal(v.Name, v.Stats.P95Change, want)
					}
					delete(expected, v.Name)
				}
			}
			if len(expected) != 0 {
				t.Fatal("missing endpoint", expected)
			}
		}
		var detail struct {
			PathImpact *struct{ RootDeltaNS, PathAddedNS, PathHeadroomNS int64 }
		}
		call("GET", "/api/jobs/"+id+"/trace/"+rep.Overall.Example, nil, 200, &detail)
		impact := detail.PathImpact
		if impact == nil || impact.RootDeltaNS != impact.PathAddedNS-impact.PathHeadroomNS {
			t.Fatal("missing or inconsistent path impact", impact)
		}
	}
	call("GET", "/api/compare?a="+ids[0]+"&b="+ids[1], nil, 200, nil)
	r := httptest.NewRequest("GET", "/api/jobs", nil)
	r.Header.Set("X-Scope-OrgID", "other")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("tenant boundary")
	}
}

func workflowRequests(t *testing.T, a *App) (func(string, string, any, int, any), func(string)) {
	h := a.Handler()
	call := func(method, path string, body any, want int, out any) {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if out != nil {
			if e := json.Unmarshal(w.Body.Bytes(), out); e != nil {
				t.Fatal(e)
			}
		}
	}
	wait := func(id string) {
		t.Helper()
		end := time.Now().Add(10 * time.Second)
		for time.Now().Before(end) {
			j, e := a.load(id)
			if e != nil {
				t.Fatal(e)
			}
			if j.State == "complete" {
				return
			}
			if j.State == "failed" {
				t.Fatal(j.Error)
			}
			time.Sleep(time.Millisecond * 10)
		}
		t.Fatal("job deadline")
	}
	return call, wait
}
