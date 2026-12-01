package tempo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"ttgs/internal/fixture"
)

type transport struct{ h http.Handler }

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.h.ServeHTTP(w, r)
	return w.Result(), nil
}
func TestResume(t *testing.T) {
	h := fixture.Handler(12)
	s := Source{URL: "http://tempo", Client: &http.Client{Transport: transport{h}}, Rate: 100000}
	p := Spec{Start: fixture.Epoch, End: fixture.Epoch + 12, Query: "{}", Limit: 3}
	dir := t.TempDir()
	a, e := s.Snapshot(context.Background(), dir, p, 3, nil)
	if e != nil || len(a.Entries) != 12 {
		t.Fatal(a, e)
	}
	s.Client.Transport = transport{http.NotFoundHandler()}
	b, e := s.Snapshot(context.Background(), dir, p, 3, nil)
	if e != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("resume", e)
	}
}

func TestRetryAuthorizationAndPartial(t *testing.T) {
	for _, status := range []int{429, 403, 206} {
		attempts := 0
		s := Source{URL: "http://tempo", Tenant: "demo", Token: "unit-only", Rate: 1000, Client: &http.Client{Transport: transport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts++
			if r.Header.Get("X-Scope-OrgID") != "demo" || r.Header.Get("Authorization") != "Bearer unit-only" {
				t.Error("source headers")
			}
			if status == 429 && attempts == 2 {
				w.Write([]byte(`{"traces":[]}`))
				return
			}
			w.WriteHeader(status)
		})}}}
		if status == 206 {
			e, err := s.fetch(context.Background(), t.TempDir(), "00000000000000000000000000000001", Spec{})
			if err != nil || e.State != "partial" {
				t.Fatal(e, err)
			}
			continue
		}
		_, e := s.Discover(context.Background(), Spec{Start: 100, End: 101, Limit: 3})
		if status == 429 && (e != nil || attempts != 2) || status == 403 && (e == nil || attempts != 1) {
			t.Fatal(status, e, attempts)
		}
	}
}
