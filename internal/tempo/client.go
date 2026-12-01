package tempo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Source struct {
	URL, Tenant, Token string
	Client             *http.Client
	Rate               int
	mu                 sync.Mutex
	next               time.Time
}
type HTTPError int

func (e HTTPError) Error() string { return fmt.Sprintf("Tempo HTTP %d", e) }
func (s *Source) get(ctx context.Context, path string, query url.Values, out any) error {
	for i := 0; i < 4; i++ {
		s.mu.Lock()
		now := time.Now()
		slot := s.next
		if slot.Before(now) {
			slot = now
		}
		s.next = slot.Add(time.Second / time.Duration(max(1, s.Rate)))
		s.mu.Unlock()
		if err := pause(ctx, time.Until(slot)); err != nil {
			return err
		}
		req, e := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(s.URL, "/")+path+"?"+query.Encode(), nil)
		if e != nil {
			return e
		}
		req.Header.Set("Accept", "application/json")
		if s.Tenant != "" {
			req.Header.Set("X-Scope-OrgID", s.Tenant)
		}
		if s.Token != "" {
			req.Header.Set("Authorization", "Bearer "+s.Token)
		}
		resp, e := s.Client.Do(req)
		delay := time.Duration((1<<i)*100+rand.Intn(100)) * time.Millisecond
		if e == nil {
			if resp.StatusCode == 200 {
				e = json.NewDecoder(io.LimitReader(resp.Body, 128<<20)).Decode(out)
				resp.Body.Close()
				return e
			}
			resp.Body.Close()
			e = HTTPError(resp.StatusCode)
			if resp.StatusCode != 429 && resp.StatusCode < 500 {
				return e
			}
			v := resp.Header.Get("Retry-After")
			if n, err := strconv.Atoi(v); err == nil {
				delay = max(delay, time.Duration(n)*time.Second)
			} else if d, err := http.ParseTime(v); err == nil {
				delay = max(delay, time.Until(d))
			}
		}
		if i == 3 {
			return e
		}
		if e = pause(ctx, delay); e != nil {
			return e
		}
	}
	return nil
}
func pause(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type Spec struct {
	Start, End int64
	Query      string
	Limit      int
}
type Candidates struct {
	IDs       []string
	Saturated int
}

func (s *Source) Discover(ctx context.Context, p Spec) (Candidates, error) {
	var out Candidates
	if p.Start < 0 || p.End <= p.Start || p.Limit < 1 {
		return out, fmt.Errorf("invalid window or limit")
	}
	seen := map[string]bool{}
	var visit func(int64, int64) error
	visit = func(a, b int64) error {
		var page struct{ Traces []struct{ TraceID string } }
		q := url.Values{"start": {strconv.FormatInt(a, 10)}, "end": {strconv.FormatInt(b-1, 10)}, "limit": {strconv.Itoa(p.Limit)}, "q": {p.Query}}
		if err := s.get(ctx, "/api/search", q, &page); err != nil {
			return err
		}
		if len(page.Traces) >= p.Limit {
			if b-a > 1 {
				mid := a + (b-a)/2
				if e := visit(a, mid); e != nil {
					return e
				}
				return visit(mid, b)
			}
			out.Saturated++
		}
		for _, r := range page.Traces {
			id, ok := HexID(r.TraceID, 16)
			if !ok {
				return fmt.Errorf("invalid search trace ID")
			}
			if !seen[id] {
				seen[id] = true
				out.IDs = append(out.IDs, id)
			}
		}
		return nil
	}
	for a := p.Start; a < p.End; a += 300 {
		if e := visit(a, min(a+300, p.End)); e != nil {
			return out, e
		}
	}
	sortIDs(out.IDs)
	return out, nil
}
