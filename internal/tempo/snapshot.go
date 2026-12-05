package tempo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"ttgs/internal/model"
	"ttgs/internal/store"
)

func sortIDs(a []string) { sort.Strings(a) }
func HexID(s string, size int) (string, bool) {
	if len(s) > 0 && len(s) <= size*2 && strings.Trim(s, "0123456789abcdefABCDEF") == "" {
		s = strings.Repeat("0", size*2-len(s)) + s
		_, e := hex.DecodeString(s)
		return strings.ToLower(s), e == nil
	}
	b, e := base64.StdEncoding.DecodeString(s)
	if e == nil && len(b) == size {
		return hex.EncodeToString(b), true
	}
	return "", false
}

type Entry struct {
	ID, State, SHA256, Stratum string
	Weight                     float64
}
type Manifest struct {
	Version, Source, Tenant string
	Spec                    Spec
	Saturated               int
	SkippedByLimit          int `json:",omitempty"`
	Entries                 []Entry
}

var allowed = map[string]bool{}

func init() {
	for _, k := range strings.Fields("service.name service.namespace k8s.namespace.name k8s.cluster.name deployment.environment deployment.environment.name cloud.availability_zone cloud.region ttgs.dc http.route url.template http.request.method http.method rpc.method rpc.service rpc.system db.system.name db.system db.namespace db.name db.operation.name db.operation server.address net.peer.name net.sock.peer.addr peer.service messaging.system messaging.operation messaging.operation.type messaging.destination.name messaging.destination.template messaging.destination messaging.destination_kind ttgs.join ttgs.detached ttgs.db.level") {
		allowed[k] = true
	}
}

var sqlOperation = regexp.MustCompile(`(?i)^\s*(?:select|insert|update|delete|merge|with|begin|call|alter|create|drop|truncate|explain|execute)\s`)

func safeOperation(s model.WireSpan) string {
	if model.Get(s.Attributes, "db.system", "db.system.name") != "" || sqlOperation.MatchString(s.Name) {
		return "db.operation"
	}
	if route := model.Get(s.Attributes, "http.route", "url.template"); route != "" {
		return strings.SplitN(route, "?", 2)[0]
	}
	if method := model.Get(s.Attributes, "rpc.method"); method != "" {
		if svc := model.Get(s.Attributes, "rpc.service"); svc != "" {
			return svc + "/" + method
		}
		return method
	}
	if dest := model.Get(s.Attributes, "messaging.destination.template", "messaging.destination.name", "messaging.destination"); dest != "" {
		op := model.Get(s.Attributes, "messaging.operation.type", "messaging.operation")
		if op != "" {
			return op + " " + dest
		}
		return dest
	}
	if strings.ContainsAny(s.Name, "/?") {
		return "untemplated-request"
	}
	return s.Name
}
func clean(attrs []model.Attr) []model.Attr {
	out := attrs[:0]
	for _, a := range attrs {
		if allowed[a.Key] {
			if a.Key == "http.route" || a.Key == "url.template" {
				a.Value.String = strings.SplitN(a.Value.String, "?", 2)[0]
			}
			out = append(out, a)
		}
	}
	return out
}

// CleanResourceAttributes strips unapproved attributes from a resource in place.
func CleanResourceAttributes(r *model.Resource) {
	r.Attributes = clean(r.Attributes)
}

// SanitizeSpan normalizes identifiers and strips unsafe attributes from a single wire span.
func SanitizeSpan(x *model.WireSpan, expectedTraceID string) error {
	tid, ok := HexID(x.Trace, 16)
	if !ok || (expectedTraceID != "" && tid != expectedTraceID) {
		if expectedTraceID != "" {
			return fmt.Errorf("trace identity mismatch")
		}
		return fmt.Errorf("invalid trace identity")
	}
	x.Trace = tid
	sid, ok := HexID(x.ID, 8)
	if !ok {
		return fmt.Errorf("invalid span identity")
	}
	x.ID = sid
	if x.Parent != "" {
		v, ok := HexID(x.Parent, 8)
		if !ok {
			return fmt.Errorf("invalid parent identity")
		}
		x.Parent = v
		if v == "0000000000000000" {
			x.Parent = ""
		}
	}
	for i := range x.Links {
		if lt, ok := HexID(x.Links[i].Trace, 16); ok {
			x.Links[i].Trace = lt
		}
		if ls, ok := HexID(x.Links[i].Span, 8); ok {
			x.Links[i].Span = ls
		}
	}
	x.Attributes = clean(x.Attributes)
	x.Name = safeOperation(*x)
	return nil
}

// SanitizeTrace cleans a complete trace payload and checks whether its root falls in [startSec, endSec).
func SanitizeTrace(t *model.Trace, expectedID string, startSec, endSec int64) (hasRoot, inWindow bool, err error) {
	for bi := range t.Batches {
		b := &t.Batches[bi]
		CleanResourceAttributes(&b.Resource)
		b.Scopes = append(b.Scopes, b.Old...)
		b.Old = nil
		for si := range b.Scopes {
			for j := range b.Scopes[si].Spans {
				x := &b.Scopes[si].Spans[j]
				if err := SanitizeSpan(x, expectedID); err != nil {
					return false, false, err
				}
				if x.Parent == "" {
					hasRoot = true
					if (startSec == 0 && endSec == 0) || (x.Start/1e9 >= startSec && x.Start/1e9 < endSec) {
						inWindow = true
					}
				}
			}
		}
	}
	return hasRoot, inWindow, nil
}
func (s *Source) fetch(ctx context.Context, dir, id string, p Spec) (Entry, error) {
	e := Entry{ID: id}
	cp := filepath.Join(dir, "checkpoint", id+".json")
	path := filepath.Join(dir, "traces", id+".json.gz")
	if store.Read(cp, &e) == nil {
		if e.State != "ok" {
			return e, nil
		}
		if sum, err := store.Sum(path); err == nil && sum == e.SHA256 {
			return e, nil
		}
	}
	var raw struct {
		Trace  json.RawMessage `json:"trace"`
		Status any             `json:"status"`
	}
	var body json.RawMessage
	err := s.get(ctx, "/api/v2/traces/"+id, nil, &body)
	if errors.Is(err, HTTPError(206)) {
		e.State = "partial"
	} else if errors.Is(err, HTTPError(404)) {
		e.State = "unavailable"
	} else if err != nil {
		return e, err
	} else {
		if err = json.Unmarshal(body, &raw); err != nil {
			return e, err
		}
		var t model.Trace
		if err = json.Unmarshal(body, &t); err != nil {
			return e, err
		}
		if len(t.Batches) == 0 {
			return e, fmt.Errorf("empty trace payload")
		}
		partial := fmt.Sprint(raw.Status)
		root, in, err := SanitizeTrace(&t, id, p.Start, p.End)
		if err != nil {
			return e, err
		}
		e.State = "ok"
		if partial != "<nil>" && partial != "0" && partial != "COMPLETE" && partial != "STATUS_COMPLETE" {
			e.State = "partial"
		} else if root && !in {
			e.State = "out-of-range"
		}
		if e.State == "ok" {
			if err = store.Write(path, &t); err != nil {
				return e, err
			}
			e.SHA256, err = store.Sum(path)
			if err != nil {
				return e, err
			}
		}
	}
	return e, store.Write(cp, e)
}
func (s *Source) Snapshot(ctx context.Context, dir string, p Spec, workers int, progress func(int, int)) (Manifest, error) {
	m := Manifest{Version: "1", Source: s.URL, Tenant: s.Tenant, Spec: p}
	var ids Candidates
	cp := filepath.Join(dir, "candidates.json")
	if err := store.Read(cp, &ids); errors.Is(err, os.ErrNotExist) {
		ids, err = s.Discover(ctx, p)
		if err != nil {
			return m, err
		}
		if p.MaxTraces > 0 && len(ids.IDs) > p.MaxTraces {
			// Rank by ID hash to avoid favoring a particular window or ID prefix.
			type candidate struct {
				id   string
				hash [sha256.Size]byte
			}
			ranked := make([]candidate, len(ids.IDs))
			for i, id := range ids.IDs {
				ranked[i] = candidate{id, sha256.Sum256([]byte(id))}
			}
			slices.SortFunc(ranked, func(a, b candidate) int { return bytes.Compare(a.hash[:], b.hash[:]) })
			ids.SkippedByLimit = len(ids.IDs) - p.MaxTraces
			ids.IDs = ids.IDs[:p.MaxTraces]
			for i := range ids.IDs {
				ids.IDs[i] = ranked[i].id
			}
			sortIDs(ids.IDs)
		}
		if err = store.Write(cp, ids); err != nil {
			return m, err
		}
	} else if err != nil {
		return m, err
	}
	m.Saturated = ids.Saturated
	m.SkippedByLimit = ids.SkippedByLimit
	m.Entries = make([]Entry, len(ids.IDs))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	next, done := 0, 0
	var first error
	for w := 0; w < max(1, workers); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= len(ids.IDs) || ctx.Err() != nil {
					return
				}
				e, err := s.fetch(ctx, dir, ids.IDs[i], p)
				mu.Lock()
				if err != nil {
					if first == nil {
						first = err
						cancel()
					}
					mu.Unlock()
					return
				}
				m.Entries[i] = e
				done++
				if progress != nil {
					progress(done, len(ids.IDs))
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if first != nil {
		return m, first
	}
	if ctx.Err() != nil {
		return m, ctx.Err()
	}
	return m, store.Write(filepath.Join(dir, "manifest.json"), m)
}
