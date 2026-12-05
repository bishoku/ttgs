package engine

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"ttgs/internal/model"
)

type Span struct {
	ID, Parent, Service, Op, Kind, DC, DB, Peer, Messaging, Join string
	Start, End                                                   int64
	Detached, Failed, Wrapper                                    bool
	Links                                                        []string
}
type Call struct {
	ID, Server, Source, Target, Type string
	Paired, Failed                   bool
	Duration                         int64
}
type Record struct {
	Trace, Root, Endpoint string
	Spans                 map[string]Span
	Calls                 []Call
	Quality               map[string]int
	RecoveredRoot         bool     `json:",omitempty"`
	DetachedRoots         []string `json:",omitempty"`
}

func isBareHTTPMethod(op string) bool {
	switch strings.ToUpper(strings.TrimSpace(op)) {
	case "GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS":
		return true
	}
	return false
}

func shortPeerLabel(peer string) string {
	parts := strings.Split(peer, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "" {
			return parts[i]
		}
	}
	return ""
}
func kind(v any) string {
	s := strings.TrimPrefix(fmt.Sprint(v), "SPAN_KIND_")
	switch s {
	case "1":
		return "INTERNAL"
	case "2":
		return "SERVER"
	case "3":
		return "CLIENT"
	case "4":
		return "PRODUCER"
	case "5":
		return "CONSUMER"
	}
	return s
}
func Normalize(t model.Trace) Record {
	r := Record{Spans: map[string]Span{}, Quality: map[string]int{}}
	ids := []string{}
	for _, b := range t.Batches {
		a := b.Resource.Attributes
		env := model.Get(a, "deployment.environment.name", "deployment.environment", "k8s.cluster.name")
		ns := model.Get(a, "service.namespace", "k8s.namespace.name")
		prefix := env + "/" + ns + "/"
		svc := prefix + model.Get(a, "service.name")
		for _, sc := range append(append([]model.Scope{}, b.Scopes...), b.Old...) {
			for _, w := range sc.Spans {
				x := Span{ID: w.ID, Parent: w.Parent, Service: svc, Op: w.Name, Kind: kind(w.Kind), DC: model.Get(a, "ttgs.dc", "cloud.availability_zone", "cloud.region"), Start: w.Start, End: w.End, Join: model.Get(w.Attributes, "ttgs.join"), Detached: model.Get(w.Attributes, "ttgs.detached") == "true", Wrapper: model.Get(w.Attributes, "ttgs.db.level") == "wrapper", Failed: fmt.Sprint(w.Status.Code) == "2" || fmt.Sprint(w.Status.Code) == "STATUS_CODE_ERROR"}
				x.Messaging = model.Get(w.Attributes, "messaging.system", "messaging.destination.template", "messaging.destination.name", "messaging.destination")
				if route := model.Get(w.Attributes, "http.route", "url.template"); route != "" {
					x.Op = route
				} else if method := model.Get(w.Attributes, "rpc.method"); method != "" {
					if rsvc := model.Get(w.Attributes, "rpc.service"); rsvc != "" {
						x.Op = rsvc + "/" + method
					} else {
						x.Op = method
					}
				} else if dest := model.Get(w.Attributes, "messaging.destination.template", "messaging.destination.name", "messaging.destination"); dest != "" {
					if op := model.Get(w.Attributes, "messaging.operation.type", "messaging.operation"); op != "" {
						x.Op = op + " " + dest
					} else {
						x.Op = dest
					}
				}
				for _, l := range w.Links {
					x.Links = append(x.Links, l.Trace+"/"+l.Span)
				}
				if model.Get(w.Attributes, "db.system.name", "db.system") != "" {
					x.Op = "db.operation"
					db := model.Get(w.Attributes, "db.namespace", "db.name")
					addr := model.Get(w.Attributes, "server.address", "net.peer.name", "net.sock.peer.addr")
					if db == "" && addr == "" {
						x.DB = "unknown"
					} else {
						x.DB = "db/" + prefix + addr + "/" + db
					}
				}
				if peer := model.Get(w.Attributes, "peer.service", "rpc.service", "server.address", "net.peer.name"); peer != "" {
					x.Peer = prefix + peer
				}
				if x.Kind == "CLIENT" && x.DB == "" && isBareHTTPMethod(x.Op) {
					if ps := shortPeerLabel(x.Peer); ps != "" {
						x.Op = strings.ToUpper(strings.TrimSpace(x.Op)) + " → " + ps
					}
				}
				r.Trace = w.Trace
				if prev, ok := r.Spans[x.ID]; ok {
					if reflect.DeepEqual(prev, x) {
						r.Quality["duplicate"]++
					} else {
						r.Quality["conflict"]++
					}
					continue
				}
				r.Spans[x.ID] = x
				ids = append(ids, x.ID)
			}
		}
	}
	sort.Strings(ids)
	servers := map[string][]Span{}
	childrenMap := map[string][]string{}
	var roots, fgOrphans, bgOrphans []string
	for _, id := range ids {
		x := r.Spans[id]
		if x.Parent != "" {
			childrenMap[x.Parent] = append(childrenMap[x.Parent], id)
		}
		if x.End < x.Start {
			r.Quality["negative"]++
		}
		if x.Parent == "" {
			roots = append(roots, id)
		} else if _, ok := r.Spans[x.Parent]; !ok {
			r.Quality["orphan"]++
			if x.Kind == "CONSUMER" {
				bgOrphans = append(bgOrphans, id)
			} else {
				fgOrphans = append(fgOrphans, id)
			}
		}
		if x.Kind == "SERVER" {
			servers[x.Parent] = append(servers[x.Parent], x)
		}
	}
	// Auto-mark redundant nested same-service CLIENT wrapper spans (e.g. ORM/pool proxy wrapping JDBC/HTTP client).
	var hasSameSvcClientDesc func(id, svc string, needDB bool, depth int) bool
	hasSameSvcClientDesc = func(id, svc string, needDB bool, depth int) bool {
		if depth > 16 {
			return false
		}
		for _, cid := range childrenMap[id] {
			ch := r.Spans[cid]
			if ch.Service != svc {
				continue
			}
			if ch.Kind == "CLIENT" && ((needDB && ch.DB != "") || (!needDB && ch.DB == "")) {
				return true
			}
			if hasSameSvcClientDesc(cid, svc, needDB, depth+1) {
				return true
			}
		}
		return false
	}
	for _, id := range ids {
		x := r.Spans[id]
		if x.Kind != "CLIENT" || x.Wrapper {
			continue
		}
		if x.DB != "" {
			if hasSameSvcClientDesc(id, x.Service, true, 0) {
				x.Wrapper = true
				r.Spans[id] = x
				r.Quality["deduped-wrapper"]++
			}
		} else if len(servers[id]) == 0 && hasSameSvcClientDesc(id, x.Service, false, 0) {
			x.Wrapper = true
			r.Spans[id] = x
			r.Quality["deduped-wrapper"]++
		}
	}

	subtreeSize := func(rootID string) int {
		seen := map[string]bool{rootID: true}
		q := []string{rootID}
		for len(q) > 0 {
			cur := q[0]
			q = q[1:]
			for _, cid := range childrenMap[cur] {
				if !seen[cid] {
					seen[cid] = true
					q = append(q, cid)
				}
			}
		}
		return len(seen)
	}

	if len(roots) == 1 {
		r.Root = roots[0]
		x := r.Spans[r.Root]
		r.Endpoint = x.Service + " · " + x.Op
	} else if len(roots) > 1 {
		var fgRoots, bgRoots []string
		for _, id := range roots {
			if r.Spans[id].Kind == "CONSUMER" {
				bgRoots = append(bgRoots, id)
			} else {
				fgRoots = append(fgRoots, id)
			}
		}
		if len(fgRoots) == 1 {
			r.Root = fgRoots[0]
			x := r.Spans[r.Root]
			r.Endpoint = x.Service + " · " + x.Op
			r.DetachedRoots = bgRoots
		} else {
			// Recover dominant root if there is a unique SERVER root (with tiny non-SERVER extras)
			// or one root owning >= 75% of all spans while the others have <= 2 spans.
			totalSpans := len(r.Spans)
			var serverRoots []string
			sizes := make(map[string]int, len(fgRoots))
			for _, id := range fgRoots {
				sizes[id] = subtreeSize(id)
				if r.Spans[id].Kind == "SERVER" {
					serverRoots = append(serverRoots, id)
				}
			}
			chosen := ""
			if len(serverRoots) == 1 {
				cand := serverRoots[0]
				ok := true
				for _, id := range fgRoots {
					if id != cand && totalSpans > 0 && sizes[id]*4 >= totalSpans {
						ok = false
						break
					}
				}
				if ok {
					chosen = cand
				}
			}
			if chosen == "" && totalSpans >= 4 {
				for _, id := range fgRoots {
					if sizes[id]*4 >= totalSpans*3 {
						othersTiny := true
						for _, oid := range fgRoots {
							if oid != id && sizes[oid] > 2 {
								othersTiny = false
								break
							}
						}
						if othersTiny {
							chosen = id
							break
						}
					}
				}
			}
			if chosen != "" {
				r.Root = chosen
				x := r.Spans[r.Root]
				r.Endpoint = x.Service + " · " + x.Op
				r.RecoveredRoot = true
				for _, id := range fgRoots {
					if id != chosen {
						r.DetachedRoots = append(r.DetachedRoots, id)
					}
				}
				r.DetachedRoots = append(r.DetachedRoots, bgRoots...)
			} else {
				r.Root = roots[0]
				x := r.Spans[r.Root]
				r.Endpoint = x.Service + " · " + x.Op
				r.Quality["multiple-roots"] = len(roots) - 1
			}
		}
	} else if len(fgOrphans) == 1 {
		r.Root = fgOrphans[0]
		x := r.Spans[r.Root]
		r.Endpoint = x.Service + " · " + x.Op
		r.RecoveredRoot = true
		r.Quality["orphan"]--
		r.DetachedRoots = append(r.DetachedRoots, bgOrphans...)
	} else if len(fgOrphans) == 0 && len(bgOrphans) == 1 {
		r.Root = bgOrphans[0]
		x := r.Spans[r.Root]
		r.Endpoint = x.Service + " · " + x.Op
		r.RecoveredRoot = true
		r.Quality["orphan"]--
	}
	if r.Root == "" {
		r.Quality["missing-root"]++
	}
	for _, id := range ids {
		x := r.Spans[id]
		if x.Kind == "SERVER" && x.Parent != "" {
			parent, ok := r.Spans[x.Parent]
			if !ok || (parent.Kind != "CLIENT" && parent.Service != x.Service) {
				source := parent.Service
				if !ok {
					source = "unknown"
				}
				r.Calls = append(r.Calls, Call{ID: x.ID, Server: x.ID, Source: source, Target: x.Service, Type: "rpc", Failed: x.Failed, Duration: x.End - x.Start})
			}
		}
		if x.Kind != "CLIENT" || x.Wrapper {
			continue
		}
		c := Call{ID: id, Source: x.Service, Target: x.Peer, Type: "rpc", Failed: x.Failed, Duration: x.End - x.Start}
		if x.DB != "" {
			c.Type = "db"
			c.Target = x.DB
		} else if s := servers[id]; len(s) == 1 {
			c.Server = s[0].ID
			c.Target = s[0].Service
			c.Paired = true
			c.Failed = c.Failed || s[0].Failed
		} else if len(s) == 0 {
			var cross []Span
			for _, cid := range childrenMap[id] {
				ch := r.Spans[cid]
				if ch.Service != x.Service && ch.Kind != "CONSUMER" && ch.Kind != "PRODUCER" {
					cross = append(cross, ch)
				}
			}
			if len(cross) == 1 {
				c.Server = cross[0].ID
				c.Target = cross[0].Service
				c.Paired = true
				c.Failed = c.Failed || cross[0].Failed
			}
		} else if len(s) > 1 {
			sortedS := append([]Span{}, s...)
			sort.Slice(sortedS, func(i, j int) bool {
				if sortedS[i].Start != sortedS[j].Start {
					return sortedS[i].Start < sortedS[j].Start
				}
				return (sortedS[i].End - sortedS[i].Start) > (sortedS[j].End - sortedS[j].Start)
			})
			sameService := true
			for k := 1; k < len(sortedS); k++ {
				if sortedS[k].Service != sortedS[0].Service {
					sameService = false
					break
				}
			}
			enclosesAll := sameService
			for k := 1; enclosesAll && k < len(sortedS); k++ {
				if sortedS[k].End > sortedS[0].End+2e6 {
					enclosesAll = false
				}
			}
			sequentialRetries := true
			for k := 0; k+1 < len(sortedS); k++ {
				if sortedS[k].End > sortedS[k+1].Start+2e6 {
					sequentialRetries = false
					break
				}
			}
			if enclosesAll {
				c.Server = sortedS[0].ID
				c.Target = sortedS[0].Service
				c.Paired = true
				c.Failed = c.Failed || sortedS[0].Failed
			} else if sequentialRetries {
				last := sortedS[len(sortedS)-1]
				c.Server = last.ID
				c.Target = last.Service
				c.Paired = true
				c.Failed = c.Failed || last.Failed
				for k := 0; k+1 < len(sortedS); k++ {
					att := sortedS[k]
					r.Calls = append(r.Calls, Call{
						ID:       att.ID,
						Server:   att.ID,
						Source:   x.Service,
						Target:   att.Service,
						Type:     "rpc",
						Paired:   true,
						Failed:   att.Failed,
						Duration: att.End - att.Start,
					})
				}
			} else {
				r.Quality["ambiguous-server"]++
			}
		}
		if c.Target == "" || c.Target == "unknown" {
			c.Target = "unknown"
			r.Quality["unknown"]++
		}
		r.Calls = append(r.Calls, c)
	}
	return r
}
