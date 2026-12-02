package engine

import (
	"fmt"
	"sort"
	"strings"
)

type Node struct {
	Span, Service, Op, Role, Charge string
	NS                              int64
	Pred                            []int
}
type Interval struct{ First, Last int }
type ClockBoundary struct {
	Parent, Child             string
	StartsEarlyNS, EndsLateNS int64
}

type DAG struct {
	AlignedServers map[string]int64 `json:",omitempty"`
	Nodes          []Node
	Response       int
	Bounds         map[string]Interval
	Observed       int64
	Reason         string
	ClockBoundary  *ClockBoundary `json:",omitempty"`
	// These branches outlive the observed response. Timing cannot establish
	// how much of each operation the caller waited for before responding.
	Overrunning     []string          `json:",omitempty"`
	UncertainCalls  []string          `json:",omitempty"`
	OmittedBranches map[string]string `json:",omitempty"`
}

func (d DAG) Partial() bool { return len(d.OmittedBranches) > 0 || len(d.Overrunning) > 0 }

type Replay struct {
	NS            int64
	Path          []int
	Finish, Slack []int64
	Ties          map[int][]int
}

func (d DAG) Replay(extra map[string]int64) Replay {
	n := len(d.Nodes)
	r := Replay{Finish: make([]int64, n), Slack: make([]int64, n), Ties: map[int][]int{}}
	parent := make([]int, n)
	weight := make([]int64, n)
	for i, v := range d.Nodes {
		p := -1
		for _, j := range v.Pred {
			if p < 0 || r.Finish[j] > r.Finish[p] {
				p = j
			}
		}
		parent[i] = p
		if p >= 0 {
			r.Finish[i] = r.Finish[p]
			for _, j := range v.Pred {
				if j != p && r.Finish[j] == r.Finish[p] {
					r.Ties[i] = append(r.Ties[i], j)
				}
			}
		}
		add := extra[v.Charge]
		switch v.Role {
		case "request":
			add /= 2
		case "response":
			add -= add / 2
		case "db":
		default:
			add = 0
		}
		weight[i] = v.NS + add
		r.Finish[i] += weight[i]
	}
	r.NS = r.Finish[d.Response]
	for p := d.Response; p >= 0; p = parent[p] {
		r.Path = append(r.Path, p)
	}
	for i, j := 0, len(r.Path)-1; i < j; i, j = i+1, j-1 {
		r.Path[i], r.Path[j] = r.Path[j], r.Path[i]
	}
	latest := make([]int64, n)
	for i := range latest {
		latest[i] = r.NS
	}
	for i := n - 1; i >= 0; i-- {
		r.Slack[i] = latest[i] - r.Finish[i]
		for _, p := range d.Nodes[i].Pred {
			latest[p] = min(latest[p], latest[i]-weight[i])
		}
	}
	return r
}

type compiler struct {
	d        DAG
	r        Record
	children map[string][]Span
	calls    map[string]Call
	revision int
}

func Compile(r Record) DAG {
	return CompileRevision(r, 5)
}

// CompileRevision preserves the response model used by previously published runs.
func CompileRevision(r Record, revision int) DAG {
	c := compiler{d: DAG{Bounds: map[string]Interval{}}, r: r, children: map[string][]Span{}, calls: map[string]Call{}, revision: revision}
	for _, k := range []string{"conflict", "negative", "multiple-roots", "ambiguous-server"} {
		if r.Quality[k] > 0 {
			c.d.Reason = k
			return c.d
		}
	}
	if revision < 3 && r.Quality["orphan"] > 0 {
		c.d.Reason = "orphan"
		return c.d
	}
	for _, x := range r.Spans {
		c.children[x.Parent] = append(c.children[x.Parent], x)
	}
	// Parent pointers have at most one outgoing parent; color all components, including disconnected cycles.
	color := map[string]int{}
	for id := range r.Spans {
		p := id
		for p != "" && color[p] == 0 {
			color[p] = 1
			p = r.Spans[p].Parent
		}
		if color[p] == 1 {
			c.d.Reason = "cycle"
			return c.d
		}
		for p = id; p != "" && color[p] == 1; p = r.Spans[p].Parent {
			color[p] = 2
		}
	}
	root, ok := r.Spans[r.Root]
	if !ok {
		c.d.Reason = "missing-root"
		return c.d
	}
	c.d.Observed = root.End - root.Start
	for _, call := range r.Calls {
		c.calls[call.ID] = call
	}
	last, e := c.span(root, nil)
	if e != nil {
		c.d.Reason = e.Error()
		return c.d
	}
	if (revision >= 3 && r.Quality["orphan"] > 0) || (revision >= 4 && c.d.ClockBoundary != nil) {
		// Require an observed call on the connected path before estimating RTT.
		// A root with only disconnected calls can still be viewed as a waterfall.
		connectedCall := false
		for id := range c.calls {
			if _, ok := c.d.Bounds[id]; ok {
				connectedCall = true
				break
			}
		}
		if !connectedCall {
			c.d.Reason = "orphan"
			if revision >= 4 && c.d.ClockBoundary != nil {
				c.d.Reason = "clock-boundary"
			}
			return c.d
		}
		for id, span := range r.Spans {
			if _, ok := r.Spans[span.Parent]; span.Parent != "" && !ok {
				c.omitBranch(id, "orphan")
			}
		}
	}
	sort.Strings(c.d.Overrunning)
	sort.Strings(c.d.UncertainCalls)
	c.d.Response = last
	if diff := c.d.Replay(nil).NS - c.d.Observed; diff > max(int64(1e6), c.d.Observed/100) || -diff > max(int64(1e6), c.d.Observed/100) {
		c.d.Reason = "baseline-error"
	}
	return c.d
}
func (c *compiler) node(x Span, role string, ns int64, pred []int, charge string) int {
	id := len(c.d.Nodes)
	c.d.Nodes = append(c.d.Nodes, Node{x.ID, x.Service, x.Op, role, charge, ns, pred})
	return id
}

func (c *compiler) omitBranch(id, reason string) {
	if c.d.OmittedBranches == nil {
		c.d.OmittedBranches = map[string]string{}
	}
	c.d.OmittedBranches[id] = reason
	c.recordUncertainCalls(id)
}

// Keep the observed foreground duration, without attributing any of it to
// a branch whose response dependency cannot be recovered from timestamps.
func (c *compiler) recordUncertainCalls(id string) {
	if _, ok := c.calls[id]; ok {
		c.d.UncertainCalls = append(c.d.UncertainCalls, id)
	}
	for _, child := range c.children[id] {
		if !child.Detached {
			c.recordUncertainCalls(child.ID)
		}
	}
}

func (d DAG) ScenarioReason(r Record, rules map[EdgeKey]Match) string {
	if d.Reason != "" || len(d.UncertainCalls) == 0 {
		return d.Reason
	}
	for _, call := range r.Calls {
		if rules[Key(call)].NS > 0 {
			i := sort.SearchStrings(d.UncertainCalls, call.ID)
			if i < len(d.UncertainCalls) && d.UncertainCalls[i] == call.ID {
				return "uncertain-response-dependency"
			}
		}
	}
	return ""
}

func (c *compiler) span(x Span, pred []int) (int, error) {
	first := c.node(x, "start", 0, pred, "")
	at := first
	cursor := x.Start
	call, charged := c.calls[x.ID]
	if charged && call.Type == "rpc" {
		at = c.node(x, "request", 0, []int{at}, x.ID)
	}
	candidates := c.children[x.ID]
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.Start == b.Start {
			return a.ID < b.ID
		}
		return a.Start < b.Start
	})
	children := make([]Span, 0, len(candidates))
	for _, s := range candidates {
		if s.Detached {
			continue
		}
		root := c.r.Spans[c.r.Root]
		if s.Service == x.Service && s.Service == root.Service && !strings.HasSuffix(s.Service, "/") &&
			s.Start >= x.Start && s.Start < x.End && s.End > root.End && s.Join == "" {
			c.d.Overrunning = append(c.d.Overrunning, s.ID)
			c.recordUncertainCalls(s.ID)
			continue
		}
		// With a unique synchronous RPC pair and no competing child, total
		// transport overhead is client duration minus server duration. Align
		// only the parent-local scheduling interval; recurse in the server clock.
		if c.revision >= 5 && call.Paired && call.Server == s.ID && x.Service != s.Service &&
			len(candidates) == 1 && len(s.Links) == 0 && (s.Start < x.Start || s.End > x.End) &&
			s.End-s.Start <= x.End-x.Start {
			start := max(x.Start, min(s.Start, x.End-(s.End-s.Start)))
			offset := start - s.Start
			if c.d.AlignedServers == nil {
				c.d.AlignedServers = map[string]int64{}
			}
			c.d.AlignedServers[s.ID] = offset
			s.Start, s.End = start, start+(s.End-s.Start)
		}
		if s.Start < x.Start || s.End > x.End {
			recoverable := c.revision >= 4 && s.Join == ""
			if c.d.ClockBoundary == nil || !recoverable {
				c.d.ClockBoundary = &ClockBoundary{
					Parent: x.ID, Child: s.ID,
					StartsEarlyNS: max(int64(0), x.Start-s.Start),
					EndsLateNS:    max(int64(0), s.End-x.End),
				}
			}
			if recoverable {
				c.omitBranch(s.ID, "clock-boundary")
				continue
			}
			return 0, fmt.Errorf("clock-boundary")
		}
		if s.Kind == "PRODUCER" || s.Kind == "CONSUMER" || len(s.Links) > 0 {
			if c.revision >= 3 && s.Join == "" {
				c.omitBranch(s.ID, "unresolved-async")
				continue
			}
			return 0, fmt.Errorf("unresolved-async")
		}
		children = append(children, s)
	}
	for i := 0; i < len(children); {
		a := children[i]
		end := a.End
		j := i + 1
		for j < len(children) && children[j].Start < end {
			end = max(end, children[j].End)
			j++
		}
		if d := a.Start - cursor; d > 0 {
			at = c.node(x, "local", d, []int{at}, "")
		}
		done := []int{}
		for _, s := range children[i:j] {
			if j-i > 1 && s.Join != "all" {
				return 0, fmt.Errorf("unresolved-join")
			}
			spawn := at
			if s.Start > a.Start {
				spawn = c.node(x, "spawn-delay", s.Start-a.Start, []int{at}, "")
			}
			last, e := c.span(c.r.Spans[s.ID], []int{spawn})
			if e != nil {
				return 0, e
			}
			done = append(done, last)
		}
		at = c.node(x, "join", 0, done, "")
		cursor = end
		i = j
	}
	role, charge := "local", ""
	if charged && call.Type == "db" {
		role, charge = "db", x.ID
	}
	at = c.node(x, role, x.End-cursor, []int{at}, charge)
	if charged && call.Type == "rpc" {
		at = c.node(x, "response", 0, []int{at}, x.ID)
	}
	last := c.node(x, "end", 0, []int{at}, "")
	c.d.Bounds[x.ID] = Interval{first, last}
	return last, nil
}
