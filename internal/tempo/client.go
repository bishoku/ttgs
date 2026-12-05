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
	"sync/atomic"
	"time"
	"ttgs/internal/batch"
)

type Source struct {
	URL, Tenant, Token                   string
	Client                               *http.Client
	Rate                                 int
	mu                                   sync.Mutex
	next                                 time.Time
	throttledUntil                       time.Time
	Requests, Retries, Errors, LatencyNS atomic.Uint64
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
		rate := max(1, s.Rate)
		if now.Before(s.throttledUntil) {
			rate = max(1, rate/2)
		}
		s.next = slot.Add(time.Second / time.Duration(rate))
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
		start := time.Now()
		s.Requests.Add(1)
		if i > 0 {
			s.Retries.Add(1)
		}
		resp, e := s.Client.Do(req)
		s.LatencyNS.Add(uint64(time.Since(start)))
		if e != nil || resp.StatusCode >= 400 {
			s.Errors.Add(1)
		}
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
			if resp.StatusCode == 429 {
				s.mu.Lock()
				s.throttledUntil = time.Now().Add(30 * time.Second)
				s.mu.Unlock()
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
	Start, End    int64
	Query         string
	Limit         int
	PerStratum    int
	MaxTraces     int      `json:",omitempty"`
	SourceType    string   `json:",omitempty"`
	SourceDataset string   `json:",omitempty"`
	ImportLabel   string   `json:",omitempty"`
	ImportFiles   []string `json:",omitempty"`
	LocalImport   bool     `json:",omitempty"`
}
type Candidates struct {
	IDs            []string
	Saturated      int
	SkippedByLimit int `json:",omitempty"`
}

func (s *Source) Discover(ctx context.Context, p Spec) (Candidates, error) {
	var out Candidates
	if p.Start < 0 || p.End <= p.Start || p.Limit < 1 {
		return out, fmt.Errorf("invalid window or limit")
	}
	var windows []int64
	for a := p.Start; a < p.End; a += 300 {
		windows = append(windows, a)
	}
	seen := map[string]bool{}
	work := func(start int64) (Candidates, error) {
		var part Candidates
		var visit func(int64, int64) error
		visit = func(a, b int64) error {
			var page struct{ Traces []struct{ TraceID string } }
			q := url.Values{"start": {strconv.FormatInt(a, 10)}, "end": {strconv.FormatInt(b, 10)}, "limit": {strconv.Itoa(p.Limit)}, "q": {p.Query}}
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
				part.Saturated++
			}
			for _, r := range page.Traces {
				id, ok := HexID(r.TraceID, 16)
				if !ok {
					return fmt.Errorf("invalid search trace ID")
				}
				part.IDs = append(part.IDs, id)
			}
			return nil
		}
		err := visit(start, min(start+300, p.End))
		return part, err
	}
	if e := batch.Ordered(ctx, windows, 4, work, func(_ int, _ int64, part Candidates) {
		out.Saturated += part.Saturated
		for _, id := range part.IDs {
			if !seen[id] {
				seen[id] = true
				out.IDs = append(out.IDs, id)
			}
		}
	}); e != nil {
		return out, e
	}
	sortIDs(out.IDs)
	return out, nil
}
