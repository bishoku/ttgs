package engine

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"ttgs/internal/model"
)

type Span struct {
	ID, Parent, Service, Op, Kind, DC, DB, Peer, Join string
	Start, End                                        int64
	Detached, Failed, Wrapper                         bool
	Links                                             []string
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
		prefix := model.Get(a, "deployment.environment.name", "deployment.environment") + "/" + model.Get(a, "service.namespace") + "/"
		svc := prefix + model.Get(a, "service.name")
		for _, sc := range append(append([]model.Scope{}, b.Scopes...), b.Old...) {
			for _, w := range sc.Spans {
				x := Span{ID: w.ID, Parent: w.Parent, Service: svc, Op: w.Name, Kind: kind(w.Kind), DC: model.Get(a, "ttgs.dc", "cloud.availability_zone"), Start: w.Start, End: w.End, Join: model.Get(w.Attributes, "ttgs.join"), Detached: model.Get(w.Attributes, "ttgs.detached") == "true", Wrapper: model.Get(w.Attributes, "ttgs.db.level") == "wrapper", Failed: fmt.Sprint(w.Status.Code) == "2" || fmt.Sprint(w.Status.Code) == "STATUS_CODE_ERROR"}
				if route := model.Get(w.Attributes, "http.route", "rpc.method"); route != "" {
					x.Op = route
				}
				for _, l := range w.Links {
					x.Links = append(x.Links, l.Trace+"/"+l.Span)
				}
				if model.Get(w.Attributes, "db.system.name", "db.system") != "" {
					x.Op = "db.operation"
					db := model.Get(w.Attributes, "db.namespace", "db.name")
					addr := model.Get(w.Attributes, "server.address")
					if db == "" && addr == "" {
						x.DB = "unknown"
					} else {
						x.DB = "db/" + prefix + addr + "/" + db
					}
				}
				if peer := model.Get(w.Attributes, "peer.service", "server.address"); peer != "" {
					x.Peer = prefix + peer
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
	for _, id := range ids {
		x := r.Spans[id]
		if x.End < x.Start {
			r.Quality["negative"]++
		}
		if x.Parent == "" {
			if r.Root != "" {
				r.Quality["multiple-roots"]++
			} else {
				r.Root = id
				r.Endpoint = x.Service + " · " + x.Op
			}
		} else if _, ok := r.Spans[x.Parent]; !ok {
			r.Quality["orphan"]++
		}
		if x.Kind == "SERVER" {
			servers[x.Parent] = append(servers[x.Parent], x)
		}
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
		} else if len(s) > 1 {
			r.Quality["ambiguous-server"]++
		}
		if c.Target == "" || c.Target == "unknown" {
			c.Target = "unknown"
			r.Quality["unknown"]++
		}
		r.Calls = append(r.Calls, c)
	}
	return r
}
