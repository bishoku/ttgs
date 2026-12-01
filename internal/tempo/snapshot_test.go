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
	p := Spec{fixture.Epoch, fixture.Epoch + 12, "{}", 3}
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
