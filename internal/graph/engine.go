package graph

// Engine is the Analyzer abacus ships: the graph insights computed in this process from the
// published algorithms in internal/graph/engine. Definitions (each has a test in engine_test.go):
//
//   - Dependencies. An edge from a dependent to what it waits for exists for the blocking types
//     (blocks, conditional-blocks). waits-for is a fanout gate: its edges go to the target's unclosed
//     children (none once a child is closed, with the any-children gate). related, discovered-from and any type abacus does
//     not know never hold an issue back. A parent-child link is not an edge of the graph; it
//     makes a child inherit its open parent's unmet dependencies (and, while it is open, its
//     parent counts as having open work).
//   - Ready: status open or in_progress and every dependency met. A dependency is met when the
//     issue it names is closed (status closed or tombstone) or pinned: a pinned issue is a standing
//     note, which holds nothing and is never held or ready, as in bd ready. Blocked: not closed, not ready, and
//     either status blocked or status open/in_progress with an unmet dependency. Deferred and
//     custom statuses are in neither count.
//   - Unblocks of X: the ready-able tasks (open or in progress, not ready now) that become ready
//     when X alone is closed.
//   - Blockers to clear: open work that unblocks something, most unblocked first.
//   - Next picks: ready work with status open, not an epic and not a parent with open children,
//     ranked by score (below). When nothing qualifies the ready in-progress work is ranked the
//     same way, so a project with only claimed work still shows something.
//   - Longest chain (critical path): per open issue, the number of issues in the longest chain
//     that starts at it and runs through the issues waiting on it. Closed issues are left out of
//     the graph first. A dependency cycle among open issues has no chains, so the list is empty
//     and CriticalPathNote says why.
//   - Bottlenecks: betweenness centrality over the open issues. Influence: eigenvector centrality
//     over all issues, listed for the open ones. A score of zero is never listed. Cycles: one per group of open issues that wait on
//     each other, shortest first.
//   - Tracks: groups of issues linked by dependencies or parent-child links, listing the ready
//     issues of each (priority, then id).
//
// Score of a next pick, in [0,1]: 0.25 unblocks (relative to the most any issue unblocks) +
// 0.20 priority (P0 is 1, P4 is 0) + 0.40 PageRank (relative to the highest) + 0.15 chain length
// (relative to the longest). Ties break on priority, then id.
//
// Bounds: betweenness uses every issue as a source up to maxExactSources issues and an evenly
// spread sample of that many sources above it. Past maxIssues the centrality scores are skipped
// and the report says so; everything else is linear and still runs.

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/graph/engine"
)

const (
	// Section sizes of the report.
	maxPicks    = 3
	maxBlockers = 5
	maxRanked   = 5
	maxCycles   = 100

	maxIssues       = 50_000
	maxExactSources = 1_000
)

// Engine is the in-process Analyzer. The zero value is ready to use.
type Engine struct{}

func NewEngine() Engine { return Engine{} }

// Analyze computes the insights report. It runs on the caller's goroutine and stops with ctx's
// error when ctx ends. No issues is core.EmptyInsights(). A panic is returned as an error.
func (Engine) Analyze(ctx context.Context, issues []Issue) (r core.InsightsReport, err error) {
	if len(issues) == 0 {
		return core.EmptyInsights(), nil
	}
	defer func() {
		if p := recover(); p != nil {
			r, err = core.InsightsReport{}, fmt.Errorf("graph analysis failed: %v", p)
		}
	}()
	return newModel(issues).report(ctx)
}

// dag is the issues as numbered nodes (ascending id) with the edges the definitions use.
type dag struct {
	is       []Issue
	idx      map[string]int
	closed   []bool    // finished, or pinned: takes no part in holding (see settled)
	deps     [][]int32 // blocking dependencies of each issue
	parents  [][]int32 // parent-child: the issues this one is a child of
	children [][]int32
	edges    [][2]int // blocking edges: dependent -> dependency
}

func isClosed(s Status) bool { return s == StatusClosed || s == "tombstone" }

// settled reports whether an issue neither holds others nor is held: a closed one, or a pinned one, which is a standing
// note and not work (internal/taskview and bd ready read it the same way).
func settled(s Status) bool { return isClosed(s) || s == "pinned" }

// workable reports whether a status can become ready work.
func workable(s Status) bool { return s == StatusOpen || s == StatusInProgress }

func newModel(issues []Issue) *dag {
	last := map[string]Issue{}
	for _, i := range issues {
		last[i.ID] = i // a repeated id keeps its last record
	}
	m := &dag{idx: make(map[string]int, len(last))}
	for _, i := range last {
		m.is = append(m.is, i)
	}
	slices.SortFunc(m.is, func(a, b Issue) int { return cmp.Compare(a.ID, b.ID) })
	n := len(m.is)
	m.closed = make([]bool, n)
	m.deps, m.parents, m.children = make([][]int32, n), make([][]int32, n), make([][]int32, n)
	for k, i := range m.is {
		m.idx[i.ID] = k
		m.closed[k] = settled(i.Status)
	}
	seen := map[[2]int]bool{}
	block := func(u, v int) {
		if !seen[[2]int{u, v}] {
			seen[[2]int{u, v}] = true
			m.deps[u] = append(m.deps[u], int32(v))
			m.edges = append(m.edges, [2]int{u, v})
		}
	}
	var waits [][2]int
	for _, e := range Edges(m.is) { // the kept records only: a superseded duplicate's dependencies are gone with it
		u, v := m.idx[e.Dependent], m.idx[e.DependsOn]
		switch e.Type {
		case DepBlocks, DepConditionalBlocks:
			block(u, v)
		case DepWaitsFor:
			waits = append(waits, [2]int{u, v})
		case DepParentChild:
			m.parents[u] = append(m.parents[u], int32(v))
			m.children[v] = append(m.children[v], int32(u))
		}
	}
	// after the loop: every child is known
	for _, w := range waits {
		u, spawner := w[0], w[1]
		if m.anyChildGate(u, m.is[spawner].ID) && slices.ContainsFunc(m.children[spawner], func(c int32) bool { return isClosed(m.is[c].Status) }) {
			continue
		}
		for _, c := range m.children[spawner] {
			if int(c) != u && !m.closed[c] {
				block(u, int(c))
			}
		}
	}
	return m
}

// anyChildGate is whether u's waits-for on spawner opens at the first closed child.
func (m *dag) anyChildGate(u int, spawner string) bool {
	return slices.ContainsFunc(m.is[u].DependsOn, func(d Dependency) bool {
		return d.ID == spawner && d.Type == DepWaitsFor && d.Gate == core.GateAnyChildren
	})
}

// depsMet reports whether every dependency of u is met, treating x as closed (x < 0: none).
// Parent-child links are followed through open parents; a loop of them is never met.
func (m *dag) depsMet(u, x int, memo []int8) bool {
	switch memo[u] {
	case 2:
		return true
	case 3, 1:
		return false
	}
	memo[u] = 1
	ok := true
	for _, v := range m.deps[u] {
		if int(v) != x && !m.closed[v] {
			ok = false
			break
		}
	}
	for _, p := range m.parents[u] {
		if !ok {
			break
		}
		if int(p) != x && !m.closed[p] {
			ok = m.depsMet(int(p), x, memo)
		}
	}
	memo[u] = 3
	if ok {
		memo[u] = 2
	}
	return ok
}

// forget zeroes the marks depsMet(u, ...) left. It only reaches an issue through marked children, so
// this costs what that call visited and not the size of the graph.
func (m *dag) forget(u int, memo []int8) {
	if memo[u] == 0 {
		return
	}
	memo[u] = 0
	for _, p := range m.parents[u] {
		m.forget(int(p), memo)
	}
}

func (m *dag) hasOpenChildren(u int) bool {
	for _, c := range m.children[u] {
		if !m.closed[c] {
			return true
		}
	}
	return false
}

// freers appends to out the issues that make c, which is not ready, ready when one of them alone is
// closed: every open dependency c waits for is that issue, or is inherited only through it. at holds
// one mark per issue (n of them, any value but c+1), so a call costs the open ancestors it looks at
// and not the size of the graph. memo is n zeroed depsMet marks, left zeroed.
func (m *dag) freers(ctx context.Context, c int, at []int32, memo []int8, out []int) ([]int, error) {
	first := len(out)
	mark, dep := int32(c+1), -1
	for u := c; ; {
		at[u] = mark
		if u != c && (dep < 0 || dep == u) {
			out = append(out, u) // closing u cuts off everything above it
		}
		for _, v := range m.deps[u] {
			if m.closed[v] || int(v) == dep {
				continue
			}
			if dep >= 0 {
				return out, nil // two things to wait for: nothing further up frees c alone
			}
			dep = int(v)
		}
		up := -1
		for _, p := range m.parents[u] {
			if m.closed[p] {
				continue
			}
			if up >= 0 {
				return m.freersAmongParents(ctx, c, memo, out[:first])
			}
			up = int(p)
		}
		if up < 0 {
			break
		}
		if at[up] == mark {
			return out, nil // a loop of parents is never met, whatever it waits for
		}
		u = up
	}
	if dep >= 0 && at[dep] != mark { // one on the way up was added there
		out = append(out, dep)
	}
	return out, nil
}

// freersAmongParents is freers for an issue with an ancestor that has several open parents. Only an
// issue on the way to the first unmet dependency can free c, so those are the ones tried.
func (m *dag) freersAmongParents(ctx context.Context, c int, memo []int8, out []int) ([]int, error) {
	seen := map[int]bool{}
	var way []int
	var unmet func(u int) bool // leaves the way to what is unmet in way
	unmet = func(u int) bool {
		seen[u] = true
		way = append(way, u)
		for _, v := range m.deps[u] {
			if !m.closed[v] {
				way = append(way, int(v))
				return true
			}
		}
		for _, p := range m.parents[u] {
			if m.closed[p] {
				continue
			}
			// Seen and still being looked at is a loop. Seen and done is met, or the search had ended.
			if seen[int(p)] {
				if slices.Contains(way, int(p)) {
					return true
				}
				continue
			}
			if unmet(int(p)) {
				return true
			}
		}
		way = way[:len(way)-1]
		return false
	}
	unmet(c)
	slices.Sort(way)
	for _, x := range slices.Compact(way) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if x != c {
			if m.depsMet(c, x, memo) {
				out = append(out, x)
			}
			m.forget(c, memo)
		}
	}
	return out, nil
}

type scored struct {
	i     int
	score float64
}

func (m *dag) report(ctx context.Context) (core.InsightsReport, error) {
	n := len(m.is)
	r := core.InsightsReport{Header: core.Header{Source: core.SourceGraph}, GraphNodes: n, GraphEdges: len(m.edges)}

	// readiness
	memo := make([]int8, n)
	ready := make([]bool, n)
	for u := range m.is {
		if err := ctx.Err(); err != nil {
			return core.InsightsReport{}, err
		}
		ready[u] = !m.closed[u] && workable(m.is[u].Status) && m.depsMet(u, -1, memo)
		switch {
		case ready[u]:
			r.TotalActionable++
		case m.closed[u]:
		case m.is[u].Status == StatusBlocked || workable(m.is[u].Status):
			r.TotalBlocked++
		}
	}

	// unblocks
	unblocks := make([]int, n)
	marks := make([]int32, n)
	scratch := make([]int8, n)
	var free []int
	for c := range m.is {
		if m.closed[c] || ready[c] || !workable(m.is[c].Status) {
			continue
		}
		err := ctx.Err()
		if err == nil {
			free, err = m.freers(ctx, c, marks, scratch, free[:0])
		}
		if err != nil {
			return core.InsightsReport{}, err
		}
		for _, x := range free {
			unblocks[x]++
		}
	}

	r.Tracks = m.tracks(ready)

	// blockers to clear
	bl := make([]scored, 0, maxBlockers)
	for x := range m.is {
		if unblocks[x] > 0 && !m.closed[x] {
			bl = insertTopScored(bl, scored{x, float64(unblocks[x])}, maxBlockers)
		}
	}
	for _, b := range bl {
		r.Blockers = append(r.Blockers, core.Pick{ID: core.Sanitize(m.is[b.i].ID), Title: core.Sanitize(m.is[b.i].Title), Unblocks: unblocks[b.i]})
	}

	// graph metrics
	g := engine.New(n, m.edges)
	active := make([]bool, n)
	for u := range active {
		active[u] = !m.closed[u]
	}
	ga := g.Induced(active)
	var (
		cycles  [][]int
		heights []float64
		acyclic bool
		bc      []float64
		ev      []float64
		pr      []float64
		bcErr   error
		evErr   error
		prErr   error
	)
	if n > maxIssues {
		cycles = ga.Cycles(maxCycles)
		heights, acyclic = ga.Heights()
		r.Header.State = core.Degraded
		r.Header.Reason = fmt.Sprintf("%d issues is more than the %d the engine ranks by centrality, so bottlenecks and most-depended-on are not shown", n, maxIssues)
	} else if n < 64 {
		cycles = ga.Cycles(maxCycles)
		heights, acyclic = ga.Heights()
		if bc, bcErr = ga.Betweenness(ctx, maxExactSources); bcErr != nil {
			return core.InsightsReport{}, bcErr
		}
		if ev, evErr = g.Eigenvector(ctx); evErr != nil {
			return core.InsightsReport{}, evErr
		}
		if pr, prErr = g.PageRank(ctx, 0.85, 100); prErr != nil {
			return core.InsightsReport{}, prErr
		}
	} else {
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			cycles = ga.Cycles(maxCycles)
			heights, acyclic = ga.Heights()
		}()
		go func() {
			defer wg.Done()
			ev, evErr = g.Eigenvector(ctx)
		}()
		go func() {
			defer wg.Done()
			pr, prErr = g.PageRank(ctx, 0.85, 100)
		}()
		bc, bcErr = ga.Betweenness(ctx, maxExactSources)
		wg.Wait()
		if bcErr != nil {
			return core.InsightsReport{}, bcErr
		}
		if evErr != nil {
			return core.InsightsReport{}, evErr
		}
		if prErr != nil {
			return core.InsightsReport{}, prErr
		}
	}
	for _, c := range cycles {
		cyc := make([]string, len(c))
		for k, u := range c {
			cyc[k] = core.Sanitize(m.is[u].ID)
		}
		r.Cycles = append(r.Cycles, cyc)
	}
	if acyclic {
		r.CriticalPath = m.top(heights, active, true)
	} else {
		r.CriticalPathNote = "critical path skipped: dependency graph contains a cycle; topological order unavailable"
	}
	if n <= maxIssues {
		r.Bottlenecks = m.top(bc, active, true)
		r.Influencers = m.top(ev, active, true)
	}

	r.TopPicks = m.picks(ready, unblocks, pr, heights)
	return r, nil
}

// insertTopScored maintains up to k items sorted by descending score, then ascending node index.
func insertTopScored(top []scored, item scored, k int) []scored {
	if k <= 0 {
		return top
	}
	better := func(a, b scored) bool {
		if a.score != b.score {
			return a.score > b.score
		}
		return a.i < b.i
	}
	if len(top) == k && !better(item, top[k-1]) {
		return top
	}
	pos := len(top)
	for pos > 0 && better(item, top[pos-1]) {
		pos--
	}
	if len(top) < k {
		top = append(top, scored{})
	}
	copy(top[pos+1:], top[pos:])
	top[pos] = item
	return top
}

// top ranks the issues where keep is set by value (descending, then id), at most maxRanked. With
// skipZero a zero or missing value is left out.
func (m *dag) top(vals []float64, keep []bool, skipZero bool) []core.Ranked {
	top := make([]scored, 0, maxRanked)
	for u, v := range vals {
		if keep[u] && (!skipZero || v != 0) {
			top = insertTopScored(top, scored{u, v}, maxRanked)
		}
	}
	var out []core.Ranked
	for _, s := range top {
		out = append(out, core.Ranked{ID: core.Sanitize(m.is[s.i].ID), Value: s.score})
	}
	return out
}

// tracks groups issues joined by blocking or parent-child links (either direction) and lists the
// ready issues of each group, groups in order of their smallest id, named track-A, track-B, ...
func (m *dag) tracks(ready []bool) []core.Track {
	n := len(m.is)
	root := make([]int, n)
	for i := range root {
		root[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for root[x] != x {
			root[x] = root[root[x]]
			x = root[x]
		}
		return x
	}
	union := func(a, b int) {
		if ra, rb := find(a), find(b); ra != rb {
			root[max(ra, rb)] = min(ra, rb)
		}
	}
	for u := range m.is {
		for _, v := range m.deps[u] {
			union(u, int(v))
		}
		for _, p := range m.parents[u] {
			union(u, int(p))
		}
	}
	groups := map[int][]int{}
	for u := range m.is {
		if ready[u] {
			groups[find(u)] = append(groups[find(u)], u)
		}
	}
	roots := make([]int, 0, len(groups))
	for k := range groups {
		roots = append(roots, k)
	}
	slices.Sort(roots)
	var out []core.Track
	for k, rt := range roots {
		items := groups[rt]
		slices.SortFunc(items, func(a, b int) int {
			return cmp.Or(cmp.Compare(m.is[a].Priority, m.is[b].Priority), cmp.Compare(m.is[a].ID, m.is[b].ID))
		})
		t := core.Track{ID: trackName(k)}
		for _, u := range items {
			t.Items = append(t.Items, core.Sanitize(m.is[u].ID))
		}
		out = append(out, t)
	}
	return out
}

// trackName is track-A .. track-Z, track-AA, ... for the k-th track (from 0).
func trackName(k int) string {
	var b []byte
	for k++; k > 0; k = (k - 1) / 26 {
		b = append([]byte{byte('A' + (k-1)%26)}, b...)
	}
	return "track-" + string(b)
}

// picks ranks the next work. pr and heights may be nil (no score for that part).
func (m *dag) picks(ready []bool, unblocks []int, pr, heights []float64) []core.Pick {
	maxU, maxPR, maxH := 1, 0.0, 0.0
	for _, u := range unblocks {
		maxU = max(maxU, u)
	}
	for _, v := range pr {
		maxPR = max(maxPR, v)
	}
	for _, v := range heights {
		maxH = max(maxH, v)
	}
	rate := func(u int) (float64, []string) {
		is := m.is[u]
		p := float64(4-min(max(is.Priority, 0), 4)) / 4
		s := 0.25*float64(unblocks[u])/float64(maxU) + 0.20*p
		var why []string
		if unblocks[u] > 0 {
			why = append(why, fmt.Sprintf("Unblocks %d %s", unblocks[u], plural(unblocks[u], "task", "tasks")))
		}
		if is.Priority <= 1 {
			why = append(why, fmt.Sprintf("Priority P%d", max(is.Priority, 0)))
		}
		if maxPR > 0 {
			rel := pr[u] / maxPR
			s += 0.40 * rel
			if rel >= 0.75 && len(m.is) > 2 {
				why = append(why, "Many tasks depend on it")
			}
		}
		if maxH > 0 && heights[u] > 0 {
			s += 0.15 * heights[u] / maxH
			if heights[u] >= 2 {
				why = append(why, fmt.Sprintf("Starts a chain of %d tasks", int(heights[u])))
			}
		}
		if len(why) == 0 {
			why = []string{"Ready to start"}
		}
		return math.Round(s*1000) / 1000, why
	}
	rank := func(claimable bool) []scored {
		var out []scored
		for u := range m.is {
			if !ready[u] {
				continue
			}
			if claimable && (m.is[u].Status != StatusOpen || strings.EqualFold(m.is[u].Type, "epic") || m.hasOpenChildren(u)) {
				continue
			}
			s, _ := rate(u)
			out = append(out, scored{u, s})
		}
		slices.SortFunc(out, func(a, b scored) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(m.is[a.i].Priority, m.is[b.i].Priority), cmp.Compare(m.is[a.i].ID, m.is[b.i].ID))
		})
		return out
	}
	ranked := rank(true)
	if len(ranked) == 0 {
		ranked = rank(false)
	}
	var out []core.Pick
	for _, s := range ranked[:min(len(ranked), maxPicks)] {
		_, why := rate(s.i)
		p := core.Pick{ID: core.Sanitize(m.is[s.i].ID), Title: core.Sanitize(m.is[s.i].Title), Score: s.score, Unblocks: unblocks[s.i]}
		for _, w := range why {
			p.Reasons = append(p.Reasons, core.Sanitize(w))
		}
		out = append(out, p)
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
