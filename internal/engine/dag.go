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
	AlignedServers    map[string]int64  `json:",omitempty"`
	ReconciledSpans   map[string]int64  `json:",omitempty"`
	ReattachedOrphans map[string]string `json:",omitempty"`
	CollapsedInternal int               `json:",omitempty"`
	Nodes             []Node
	Response        int
	Bounds          map[string]Interval
	Observed        int64
	Reason          string
	ClockBoundary   *ClockBoundary `json:",omitempty"`
	// These branches outlive the observed response. Timing cannot establish
	// how much of each operation the caller waited for before responding.
	Overrunning     []string          `json:",omitempty"`
	UncertainCalls  []string          `json:",omitempty"`
	OmittedBranches map[string]string `json:",omitempty"`
	InferredJoins   []string          `json:",omitempty"`
	AsyncBranches   map[string]string `json:",omitempty"`
	AsyncCalls      []string          `json:",omitempty"`
	RecoveredRoot   bool              `json:",omitempty"`
}

func (d DAG) Partial() bool {
	return len(d.OmittedBranches) > 0 || len(d.Overrunning) > 0 || len(d.AsyncBranches) > 0 || d.RecoveredRoot
}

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
	spanStart := make(map[string]int64, len(d.Bounds))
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
		if v.Role == "start" {
			spanStart[v.Span] = r.Finish[i]
		}
		add := extra[v.Charge]
		switch v.Role {
		case "request":
			add /= 2
		case "response":
			add -= add / 2
		case "db":
			if v.NS+add < 0 {
				add = -v.NS
			}
		default:
			add = 0
		}
		weight[i] = v.NS + add
		r.Finish[i] += weight[i]
		if v.Role == "end" && p >= 0 {
			if minEnd, ok := spanStart[v.Span]; ok && r.Finish[i] < minEnd {
				weight[i] += minEnd - r.Finish[i]
				r.Finish[i] = minEnd
			}
		}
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
	d            DAG
	r            Record
	spans        map[string]Span
	children     map[string][]Span
	calls        map[string]Call
	revision     int
	capped       map[string]int64
	inferredSeen map[string]bool
	asyncSeen    map[string]bool
}

func Compile(r Record) DAG {
	return CompileRevision(r, 9)
}

// CompileRevision preserves the response model used by previously published runs.
func CompileRevision(r Record, revision int) DAG {
	spans := make(map[string]Span, len(r.Spans))
	for id, sp := range r.Spans {
		spans[id] = sp
	}
	c := compiler{
		d:            DAG{Bounds: map[string]Interval{}},
		r:            r,
		spans:        spans,
		children:     map[string][]Span{},
		calls:        map[string]Call{},
		revision:     revision,
		capped:       map[string]int64{},
		inferredSeen: map[string]bool{},
		asyncSeen:    map[string]bool{},
	}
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
	c.rebuildChildren()
	// Parent pointers have at most one outgoing parent; color all components, including disconnected cycles.
	color := map[string]int{}
	for id := range c.spans {
		p := id
		for p != "" && color[p] == 0 {
			color[p] = 1
			p = c.spans[p].Parent
		}
		if color[p] == 1 {
			c.d.Reason = "cycle"
			return c.d
		}
		for p = id; p != "" && color[p] == 1; p = c.spans[p].Parent {
			color[p] = 2
		}
	}
	root, ok := c.spans[r.Root]
	if !ok {
		c.d.Reason = "missing-root"
		return c.d
	}
	c.d.Observed = root.End - root.Start
	if revision >= 6 {
		c.d.RecoveredRoot = r.RecoveredRoot
	}
	for _, call := range r.Calls {
		c.calls[call.ID] = call
	}
	detachedSet := map[string]bool{}
	if revision >= 6 {
		for _, id := range r.DetachedRoots {
			detachedSet[id] = true
			c.recordAsyncBranch(id, "detached-root")
		}
	}
	if revision >= 9 {
		c.reattachOrphans(r.Root, detachedSet)
		c.rebuildChildren()
		root = c.spans[r.Root]
	}
	if revision >= 8 {
		c.collapseInternalSpans(r.Root)
		c.rebuildChildren()
		root = c.spans[r.Root]
	}
	if revision >= 7 {
		c.reconcileSyncSubtree(r.Root, r.Root)
		c.rebuildChildren()
		root = c.spans[r.Root]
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
			if id == r.Root || detachedSet[id] || c.d.ReattachedOrphans[id] != "" {
				continue
			}
			if _, ok := r.Spans[span.Parent]; span.Parent != "" && !ok {
				c.omitBranch(id, "orphan")
			}
		}
	}
	sort.Strings(c.d.Overrunning)
	sort.Strings(c.d.UncertainCalls)
	sort.Strings(c.d.AsyncCalls)
	sort.Strings(c.d.InferredJoins)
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

func (c *compiler) recordAsyncBranch(id, reason string) {
	if c.d.AsyncBranches == nil {
		c.d.AsyncBranches = map[string]string{}
	}
	c.d.AsyncBranches[id] = reason
	c.recordAsyncCalls(id)
}

func (c *compiler) recordAsyncCalls(id string) {
	if _, ok := c.calls[id]; ok && !c.asyncSeen[id] {
		c.asyncSeen[id] = true
		c.d.AsyncCalls = append(c.d.AsyncCalls, id)
	}
	for _, child := range c.children[id] {
		if !child.Detached {
			c.recordAsyncCalls(child.ID)
		}
	}
}

func (c *compiler) recordInferredJoin(id string) {
	if !c.inferredSeen[id] {
		c.inferredSeen[id] = true
		c.d.InferredJoins = append(c.d.InferredJoins, id)
	}
}

func (c *compiler) rebuildChildren() {
	c.children = make(map[string][]Span, len(c.spans))
	for _, x := range c.spans {
		c.children[x.Parent] = append(c.children[x.Parent], x)
	}
	for k, list := range c.children {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Start == list[j].Start {
				return list[i].ID < list[j].ID
			}
			return list[i].Start < list[j].Start
		})
		c.children[k] = list
	}
}

func (c *compiler) recordReconciled(id string, delta int64) {
	if c.d.ReconciledSpans == nil {
		c.d.ReconciledSpans = map[string]int64{}
	}
	c.d.ReconciledSpans[id] = delta
}

func hasMessagingPrefix(op string) bool {
	lower := strings.ToLower(strings.TrimSpace(op))
	return strings.HasPrefix(lower, "publish ") || strings.HasPrefix(lower, "send ")
}

func (c *compiler) hasSyncRPCDescendant(id string) bool {
	for _, ch := range c.children[id] {
		if ch.Detached || ch.Kind == "CONSUMER" {
			continue
		}
		if call, ok := c.calls[ch.ID]; ok && call.Type == "rpc" {
			return true
		}
		if c.hasSyncRPCDescendant(ch.ID) {
			return true
		}
	}
	return false
}

func (c *compiler) isAsyncProducer(parent, child Span) bool {
	if child.Kind != "PRODUCER" || child.Join == "all" {
		return false
	}
	if child.End > parent.End {
		return true
	}
	return (child.Messaging != "" || hasMessagingPrefix(child.Op)) && !c.hasSyncRPCDescendant(child.ID)
}

func (c *compiler) hasForegroundExternalCall(id string, svcRoot Span, rootTol int64) bool {
	s, ok := c.spans[id]
	if !ok || s.Detached || s.Kind == "CONSUMER" {
		return false
	}
	if _, isCall := c.calls[id]; isCall || s.Kind == "SERVER" {
		return true
	}
	for _, ch := range c.children[id] {
		if ch.Detached || ch.Kind == "CONSUMER" || c.isAsyncProducer(s, ch) {
			continue
		}
		if ch.Service == svcRoot.Service && ch.End > svcRoot.End+rootTol && ch.Join == "" {
			continue
		}
		if ch.Service != s.Service {
			return true
		}
		if c.hasForegroundExternalCall(ch.ID, svcRoot, rootTol) {
			return true
		}
	}
	return false
}

func (c *compiler) collectForegroundCalls(id string, svcRoot Span, rootTol int64, out *[]Span) {
	s, ok := c.spans[id]
	if !ok || s.Detached || s.Kind == "CONSUMER" {
		return
	}
	if _, isCall := c.calls[id]; isCall {
		*out = append(*out, s)
		return
	}
	for _, ch := range c.children[id] {
		if ch.Detached || ch.Kind == "CONSUMER" || c.isAsyncProducer(s, ch) {
			continue
		}
		if ch.Service == svcRoot.Service && ch.End > svcRoot.End+rootTol && ch.Join == "" {
			continue
		}
		if ch.Service != s.Service {
			*out = append(*out, ch)
			continue
		}
		c.collectForegroundCalls(ch.ID, svcRoot, rootTol, out)
	}
}

func (c *compiler) hasSequentialForegroundCalls(id string, svcRoot Span, rootTol int64) bool {
	var calls []Span
	c.collectForegroundCalls(id, svcRoot, rootTol, &calls)
	if len(calls) < 2 {
		return false
	}
	sort.Slice(calls, func(i, j int) bool {
		if calls[i].Start == calls[j].Start {
			return calls[i].End < calls[j].End
		}
		return calls[i].Start < calls[j].Start
	})
	minEnd := calls[0].End
	for i := 1; i < len(calls); i++ {
		if calls[i].Start >= minEnd {
			return true
		}
		if calls[i].End < minEnd {
			minEnd = calls[i].End
		}
	}
	return false
}

func (c *compiler) isWellBoundedInternal(parent, s Span) bool {
	if s.Start < parent.Start || s.End > parent.End {
		return false
	}
	for _, ch := range c.children[s.ID] {
		if ch.Detached || ch.Kind == "CONSUMER" || c.isAsyncProducer(s, ch) {
			continue
		}
		if ch.Service == s.Service && (ch.Start < s.Start || ch.End > s.End) {
			return false
		}
	}
	return true
}

func (c *compiler) overlapsForegroundExternalSibling(parent, s, svcRoot Span, rootTol int64) bool {
	svcDur := max(int64(1), svcRoot.End-svcRoot.Start)
	// An outer request-wide container/filter (>= 85% of service duration) is not a parallel fork branch.
	if c.revision >= 9 && (s.End-s.Start)*100 >= svcDur*85 {
		return false
	}
	for _, sib := range c.children[parent.ID] {
		if sib.ID == s.ID || sib.Detached || sib.Kind == "CONSUMER" || c.isAsyncProducer(parent, sib) {
			continue
		}
		if sib.Service == svcRoot.Service && sib.End > svcRoot.End+rootTol && sib.Join == "" {
			continue
		}
		if s.Start < sib.End && sib.Start < s.End && c.hasForegroundExternalCall(sib.ID, svcRoot, rootTol) {
			return true
		}
	}
	return false
}

func (c *compiler) recordReattachedOrphan(orphanID, parentID string) {
	if c.d.ReattachedOrphans == nil {
		c.d.ReattachedOrphans = map[string]string{}
	}
	c.d.ReattachedOrphans[orphanID] = parentID
}

func (c *compiler) reattachOrphans(rootID string, detachedSet map[string]bool) {
	root, ok := c.spans[rootID]
	if !ok {
		return
	}
	rootDur := max(int64(1), root.End-root.Start)
	rootTol := max(int64(15e6), rootDur/10)

	connected := map[string]bool{}
	var markConnected func(id string)
	markConnected = func(id string) {
		if connected[id] {
			return
		}
		connected[id] = true
		for _, ch := range c.children[id] {
			markConnected(ch.ID)
		}
	}
	markConnected(rootID)

	var orphans []Span
	for id, sp := range c.spans {
		if id == rootID || connected[id] || detachedSet[id] || sp.Detached || sp.Kind == "CONSUMER" {
			continue
		}
		if sp.Parent != "" {
			if _, exists := c.spans[sp.Parent]; !exists {
				orphans = append(orphans, sp)
			}
		}
	}
	if len(orphans) == 0 {
		return
	}
	sort.Slice(orphans, func(i, j int) bool {
		if orphans[i].Start == orphans[j].Start {
			return orphans[i].ID < orphans[j].ID
		}
		return orphans[i].Start < orphans[j].Start
	})

	usedClient := map[string]bool{}
	for _, o := range orphans {
		if connected[o.ID] {
			continue
		}
		oDur := o.End - o.Start
		// Priority 1: match orphan to an unpaired connected RPC CLIENT on a different service.
		bestClient := ""
		bestScore := int64(1<<62 - 1)
		bestExact := false
		for cid, call := range c.calls {
			if call.Type != "rpc" || call.Paired || usedClient[cid] || !connected[cid] {
				continue
			}
			cl, exists := c.spans[cid]
			if !exists || cl.Service == o.Service {
				continue
			}
			clDur := cl.End - cl.Start
			tol := max(int64(20e6), clDur/4)
			if oDur > clDur+tol {
				continue
			}
			exact := call.Target == o.Service || (shortPeerLabel(call.Target) != "" && shortPeerLabel(call.Target) == shortPeerLabel(o.Service))
			// Require either service match (cross-host clock skew may shift Start/End)
			// or time containment within client window + tol.
			timeFits := o.Start >= cl.Start-tol && o.End <= cl.End+tol
			if !exact && !timeFits {
				continue
			}
			score := clDur
			if exact && !bestExact {
				bestExact = true
				bestScore = score
				bestClient = cid
			} else if exact == bestExact && (score < bestScore || (score == bestScore && cid < bestClient)) {
				bestScore = score
				bestClient = cid
			}
		}
		if bestClient != "" {
			o.Parent = bestClient
			c.spans[o.ID] = o
			usedClient[bestClient] = true
			call := c.calls[bestClient]
			call.Paired = true
			call.Server = o.ID
			call.Target = o.Service
			c.calls[bestClient] = call
			// Avoid double-charging the synthetic orphan-server call when paired to CLIENT.
			delete(c.calls, o.ID)
			c.recordReattachedOrphan(o.ID, bestClient)
			markConnected(o.ID)
			continue
		}

		// Priority 2: foreground orphan SERVER whose execution falls within the root request window.
		if o.Kind == "SERVER" && oDur <= rootDur && o.Start >= root.Start-rootTol && o.End <= root.End+rootTol {
			bestParent := rootID
			bestDur := rootDur
			for cid := range connected {
				cand := c.spans[cid]
				if cand.Detached || cand.Kind == "CONSUMER" || cand.Kind == "PRODUCER" || cand.DB != "" {
					continue
				}
				if call, isCall := c.calls[cid]; isCall && call.Type == "db" {
					continue
				}
				cDur := cand.End - cand.Start
				if cDur < oDur || cDur >= bestDur {
					continue
				}
				if o.Start >= cand.Start-rootTol && o.End <= cand.End+rootTol {
					bestDur = cDur
					bestParent = cid
				}
			}
			o.Parent = bestParent
			c.spans[o.ID] = o
			c.recordReattachedOrphan(o.ID, bestParent)
			markConnected(o.ID)
		}
	}
}

func isInternalKind(k string) bool {
	return k == "INTERNAL" || k == "" || k == "0" || k == "UNSPECIFIED"
}

func (c *compiler) collapseInternalSpans(rootID string) {
	collapsed := map[string]bool{}
	origParent := make(map[string]string, len(c.spans))
	for id, sp := range c.spans {
		origParent[id] = sp.Parent
	}
	var walk func(id, svcRootID string)
	walk = func(id, svcRootID string) {
		s, ok := c.spans[id]
		if !ok {
			return
		}
		svcRoot := c.spans[svcRootID]
		svcDur := max(int64(1), svcRoot.End-svcRoot.Start)
		rootTol := min(int64(5e6), max(int64(1e6), svcDur/50))
		parent, hasParent := c.spans[s.Parent]

		// Collapse same-service INTERNAL/UNSPECIFIED/wrapper spans unless one of the 4 safety rules applies:
		// 1. Root span (id == rootID)
		// 2. Cross-service boundary or orphan (!hasParent || parent.Service != s.Service)
		// 3. Detached, explicit join, call-bearing, or overrunning async (s.End > svcRoot.End + rootTol)
		// 4. Multi-call parallel fork branch (overlaps foreground external sibling AND >=2 sequential calls)
		_, isCall := c.calls[id]
		postFlush := c.revision >= 9 &&
			s.End > svcRoot.End+rootTol &&
			s.Start <= svcRoot.Start+svcDur/4 &&
			s.End <= svcRoot.End+max(int64(15e6), svcDur/10)
		sameSvcServerWrapper := c.revision >= 9 && s.Kind == "SERVER" && hasParent && parent.Service == s.Service
		preserveFork := !postFlush &&
			c.overlapsForegroundExternalSibling(parent, s, svcRoot, rootTol) &&
			c.hasSequentialForegroundCalls(id, svcRoot, rootTol) &&
			(c.revision < 9 || c.isWellBoundedInternal(parent, s))
		if id != rootID &&
			(isInternalKind(s.Kind) || s.Wrapper || sameSvcServerWrapper) &&
			!isCall &&
			hasParent &&
			parent.Service == s.Service &&
			!s.Detached &&
			s.Join == "" &&
			(s.End <= svcRoot.End+rootTol || postFlush) &&
			!preserveFork {
			collapsed[id] = true
		}

		for _, ch := range c.children[id] {
			nextSvcRoot := svcRootID
			if ch.Service != s.Service {
				nextSvcRoot = ch.ID
			}
			walk(ch.ID, nextSvcRoot)
		}
	}
	walk(rootID, rootID)
	if len(collapsed) == 0 {
		return
	}
	for id, sp := range c.spans {
		if collapsed[id] {
			continue
		}
		p := sp.Parent
		if !collapsed[p] {
			continue
		}
		for p != "" && collapsed[p] {
			p = origParent[p]
		}
		sp.Parent = p
		c.spans[id] = sp
	}
	for id := range collapsed {
		delete(c.spans, id)
	}
	c.d.CollapsedInternal = len(collapsed)
}

func (c *compiler) windowFit(s Span, capDur int64) (int64, bool) {
	var minCh, maxCh int64
	has := false
	for _, ch := range c.children[s.ID] {
		if ch.Detached || ch.Kind == "CONSUMER" || c.isAsyncProducer(s, ch) || ch.Join == "all" {
			continue
		}
		if !has {
			minCh, maxCh = ch.Start, ch.End
			has = true
		} else {
			minCh = min(minCh, ch.Start)
			maxCh = max(maxCh, ch.End)
		}
	}
	if !has {
		return s.Start, true
	}
	if maxCh-minCh > capDur {
		return 0, false
	}
	winStart := max(s.Start, min(minCh, s.End-capDur))
	if winStart > minCh {
		winStart = minCh
	}
	if winStart+capDur < maxCh {
		winStart = maxCh - capDur
	}
	return winStart, true
}

func (c *compiler) reconcileSyncSubtree(id, serviceRootID string) {
	p := c.spans[id]
	childList := append([]Span{}, c.children[id]...)
	for _, ch := range childList {
		nextSvcRoot := serviceRootID
		if ch.Service != p.Service {
			nextSvcRoot = ch.ID
		}
		c.reconcileSyncSubtree(ch.ID, nextSvcRoot)
	}

	p = c.spans[id]
	svcRoot := c.spans[serviceRootID]
	svcDur := max(int64(1), svcRoot.End-svcRoot.Start)
	rootTol := min(int64(5e6), max(int64(1e6), svcDur/50))
	pDur := max(int64(1), p.End-p.Start)
	syncTol := max(int64(15e6), pDur/4)

	fgChildren := 0
	for _, ch := range c.children[id] {
		curr := c.spans[ch.ID]
		if !curr.Detached && curr.Kind != "CONSUMER" && !c.isAsyncProducer(p, curr) {
			fgChildren++
		}
	}

	changed := false
	for _, rawCh := range c.children[id] {
		ch := c.spans[rawCh.ID]
		if ch.Detached || ch.Kind == "CONSUMER" || c.isAsyncProducer(p, ch) || ch.Service != p.Service {
			continue
		}
		early := max(int64(0), p.Start-ch.Start)
		late := max(int64(0), ch.End-p.End)
		if early == 0 && late == 0 {
			continue
		}
		chDur := ch.End - ch.Start
		if id == serviceRootID {
			if early <= rootTol && late <= rootTol {
				if chDur <= svcDur {
					newStart := max(svcRoot.Start, min(ch.Start, svcRoot.End-chDur))
					ch.Start, ch.End = newStart, newStart+chDur
					c.spans[ch.ID] = ch
					c.recordReconciled(ch.ID, early+late)
				} else if winStart, ok := c.windowFit(ch, svcDur); ok {
					ch.Start, ch.End = winStart, winStart+svcDur
					c.spans[ch.ID] = ch
					c.capped[ch.ID] = ch.End
					c.recordReconciled(ch.ID, early+late)
				}
			}
			continue
		}

		// Check if child fits inside this service's root boundary within rootTol.
		if ch.Start < svcRoot.Start-rootTol || ch.End > svcRoot.End+rootTol {
			continue
		}
		effTol := syncTol
		if p.Kind == "INTERNAL" && fgChildren == 1 {
			effTol = svcDur
		}
		if early > effTol || late > effTol {
			continue
		}
		if ch.Start < svcRoot.Start || ch.End > svcRoot.End {
			if chDur <= svcDur {
				newStart := max(svcRoot.Start, min(ch.Start, svcRoot.End-chDur))
				ch.Start, ch.End = newStart, newStart+chDur
				c.spans[ch.ID] = ch
			} else {
				continue
			}
		}
		if ch.Start < p.Start {
			p.Start = ch.Start
			changed = true
		}
		if ch.End > p.End {
			p.End = ch.End
			changed = true
		}
		c.recordReconciled(ch.ID, early+late)
	}
	if changed {
		c.spans[id] = p
	}
}

func (c *compiler) recordAlignment(id string, offset int64) {
	if c.d.AlignedServers == nil {
		c.d.AlignedServers = map[string]int64{}
	}
	c.d.AlignedServers[id] = offset
}

func (c *compiler) canFitWithin(s Span, capDur int64) bool {
	limit := s.Start + capDur
	for _, ch := range c.children[s.ID] {
		if ch.Detached || ch.Kind == "CONSUMER" {
			continue
		}
		if ch.End > limit && ch.Join == "" {
			return false
		}
	}
	return true
}

func (d DAG) ScenarioReason(r Record, rules map[EdgeKey]Match) string {
	return d.ScenarioReasonWithMode(r, rules, false, false)
}

func (d DAG) ScenarioReasonWithOptions(r Record, rules map[EdgeKey]Match, strictAsync bool) string {
	return d.ScenarioReasonWithMode(r, rules, strictAsync, false)
}

func (d DAG) ScenarioReasonWithMode(r Record, rules map[EdgeKey]Match, strictAsync, bestEffort bool) string {
	if d.Reason != "" {
		return d.Reason
	}
	for _, call := range r.Calls {
		if rules[Key(call)].NS > 0 {
			if !bestEffort && len(d.UncertainCalls) > 0 {
				i := sort.SearchStrings(d.UncertainCalls, call.ID)
				if i < len(d.UncertainCalls) && d.UncertainCalls[i] == call.ID {
					return "uncertain-response-dependency"
				}
			}
			if strictAsync && len(d.AsyncCalls) > 0 {
				i := sort.SearchStrings(d.AsyncCalls, call.ID)
				if i < len(d.AsyncCalls) && d.AsyncCalls[i] == call.ID {
					return "uncertain-response-dependency"
				}
			}
		}
	}
	return ""
}

func (c *compiler) span(x Span, pred []int) (int, error) {
	if end, ok := c.capped[x.ID]; ok {
		x.End = end
	}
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
	root := c.spans[c.r.Root]
	xDur := x.End - x.Start
	children := make([]Span, 0, len(candidates))
	for _, s := range candidates {
		if s.Detached {
			continue
		}
		if c.revision >= 6 && s.Kind == "CONSUMER" && root.Kind != "CONSUMER" {
			c.recordAsyncBranch(s.ID, "async-consumer")
			continue
		}
		if c.revision >= 7 && c.isAsyncProducer(x, s) {
			c.recordAsyncBranch(s.ID, "async-producer")
			continue
		}
		if c.revision < 6 && s.Service == x.Service && s.Service == root.Service && !strings.HasSuffix(s.Service, "/") &&
			s.Start >= x.Start && s.Start < x.End && s.End > root.End && s.Join == "" {
			c.d.Overrunning = append(c.d.Overrunning, s.ID)
			c.recordUncertainCalls(s.ID)
			continue
		}
		if c.revision >= 7 {
			sDur := s.End - s.Start
			crossCapTol := max(int64(10e6), xDur/5)
			if c.revision >= 9 {
				crossCapTol = max(int64(20e6), xDur/4)
			}
			_, childIsCall := c.calls[s.ID]
			sameTol := int64(2e6)
			if c.revision >= 9 && childIsCall {
				sameTol = max(int64(15e6), xDur/10)
			}
			if x.Service != s.Service && s.Kind != "CONSUMER" && s.Kind != "PRODUCER" && (s.Start < x.Start || s.End > x.End) {
				if sDur <= xDur {
					start := max(x.Start, min(s.Start, x.End-sDur))
					c.recordAlignment(s.ID, start-s.Start)
					s.Start, s.End = start, start+sDur
				} else if (s.Kind == "SERVER" || (call.Paired && call.Server == s.ID)) && sDur-xDur <= crossCapTol {
					if winStart, ok := c.windowFit(s, xDur); ok {
						c.recordAlignment(s.ID, x.Start-winStart)
						sCopy := c.spans[s.ID]
						sCopy.Start = winStart
						c.spans[s.ID] = sCopy
						c.capped[s.ID] = winStart + xDur
						s.Start, s.End = x.Start, x.End
					}
				}
			} else if x.Service == s.Service && (s.Start < x.Start || s.End > x.End) &&
				max(int64(0), x.Start-s.Start) <= sameTol && max(int64(0), s.End-x.End) <= sameTol {
				if sDur <= xDur {
					start := max(x.Start, min(s.Start, x.End-sDur))
					c.recordAlignment(s.ID, start-s.Start)
					s.Start, s.End = start, start+sDur
				} else if c.revision >= 9 && childIsCall && sDur-xDur <= sameTol {
					if winStart, ok := c.windowFit(s, xDur); ok {
						c.recordAlignment(s.ID, x.Start-winStart)
						sCopy := c.spans[s.ID]
						sCopy.Start = winStart
						c.spans[s.ID] = sCopy
						c.capped[s.ID] = winStart + xDur
						s.Start, s.End = x.Start, x.End
					}
				}
			}
			if s.Kind != "SERVER" && !(call.Paired && call.Server == s.ID) && s.Start >= x.Start && s.Start < x.End && s.End > x.End && s.Join == "" {
				if s.Service == x.Service && s.Service == root.Service && !strings.HasSuffix(s.Service, "/") && s.End > root.End {
					c.d.Overrunning = append(c.d.Overrunning, s.ID)
				}
				c.recordAsyncBranch(s.ID, "overrunning-async")
				continue
			}
		} else if c.revision >= 6 {
			sDur := s.End - s.Start
			if x.Service != s.Service && (s.Kind == "SERVER" || (call.Paired && call.Server == s.ID)) && (s.Start < x.Start || s.End > x.End) {
				if sDur <= xDur {
					start := max(x.Start, min(s.Start, x.End-sDur))
					c.recordAlignment(s.ID, start-s.Start)
					s.Start, s.End = start, start+sDur
				} else if excess := sDur - xDur; excess <= max(int64(10e6), xDur/5) && c.canFitWithin(s, xDur) {
					c.recordAlignment(s.ID, x.Start-s.Start)
					c.capped[s.ID] = s.Start + xDur
					s.Start, s.End = x.Start, x.End
				}
			} else if x.Service == s.Service && (s.Start < x.Start || s.End > x.End) && sDur <= xDur &&
				max(int64(0), x.Start-s.Start) <= 2e6 && max(int64(0), s.End-x.End) <= 2e6 {
				start := max(x.Start, min(s.Start, x.End-sDur))
				c.recordAlignment(s.ID, start-s.Start)
				s.Start, s.End = start, start+sDur
			}
			if s.Kind != "SERVER" && !(call.Paired && call.Server == s.ID) && s.Start >= x.Start && s.Start < x.End && s.End > x.End && s.Join == "" {
				if s.Service == x.Service && s.Service == root.Service && !strings.HasSuffix(s.Service, "/") && s.End > root.End {
					c.d.Overrunning = append(c.d.Overrunning, s.ID)
				}
				c.recordAsyncBranch(s.ID, "overrunning-async")
				continue
			}
		} else if c.revision >= 5 && call.Paired && call.Server == s.ID && x.Service != s.Service &&
			len(candidates) == 1 && len(s.Links) == 0 && (s.Start < x.Start || s.End > x.End) &&
			s.End-s.Start <= x.End-x.Start {
			// With a unique synchronous RPC pair and no competing child, total
			// transport overhead is client duration minus server duration. Align
			// only the parent-local scheduling interval; recurse in the server clock.
			start := max(x.Start, min(s.Start, x.End-(s.End-s.Start)))
			offset := start - s.Start
			c.recordAlignment(s.ID, offset)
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
		if c.revision < 6 && (s.Kind == "PRODUCER" || s.Kind == "CONSUMER" || len(s.Links) > 0) {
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
				if c.revision < 6 {
					return 0, fmt.Errorf("unresolved-join")
				}
				c.recordInferredJoin(x.ID)
			}
			spawn := at
			if s.Start > a.Start {
				spawn = c.node(x, "spawn-delay", s.Start-a.Start, []int{at}, "")
			}
			last, e := c.span(c.spans[s.ID], []int{spawn})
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
