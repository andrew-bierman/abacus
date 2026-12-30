package engine

import (
	"context"
	"math"
	"math/rand"
	"slices"
	"testing"
)

var bg = context.Background()

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// diamond: 3 -> 1, 3 -> 2, 1 -> 0, 2 -> 0 ("3 depends on 1 and 2, which depend on 0").
func diamond() *Graph { return New(4, [][2]int{{3, 1}, {3, 2}, {1, 0}, {2, 0}}) }

func TestNewCollapsesDuplicatesAndDropsStrays(t *testing.T) {
	g := New(3, [][2]int{{0, 1}, {0, 1}, {1, 1}, {5, 0}, {0, -1}})
	if g.N() != 3 || g.Edges() != 2 || !slices.Equal(g.Out(0), []int32{1}) || !slices.Equal(g.In(1), []int32{0, 1}) {
		t.Fatalf("%d nodes %d edges out0=%v in1=%v", g.N(), g.Edges(), g.Out(0), g.In(1))
	}
}

func TestSCCs(t *testing.T) {
	// 0 <-> 1, 2 -> 3 -> 4 -> 2, 5 alone, 6 with a self edge
	g := New(7, [][2]int{{0, 1}, {1, 0}, {2, 3}, {3, 4}, {4, 2}, {1, 5}, {6, 6}})
	want := [][]int{{0, 1}, {2, 3, 4}, {5}, {6}}
	if got := g.SCCs(); !equalComps(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}

func equalComps(a, b [][]int) bool {
	return slices.EqualFunc(a, b, func(x, y []int) bool { return slices.Equal(x, y) })
}

func TestCyclesOnePerComponentShortestFirst(t *testing.T) {
	g := New(8, [][2]int{{0, 1}, {1, 2}, {2, 0}, {3, 4}, {4, 3}, {5, 5}, {6, 7}})
	got := g.Cycles(0)
	want := [][]int{{5, 5}, {3, 4, 3}, {0, 1, 2, 0}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Fatalf("%v, want %v", got, want)
		}
	}
	if len(g.Cycles(2)) != 2 {
		t.Fatalf("limit not applied: %v", g.Cycles(2))
	}
	// in a component with a chord the search starts at the smallest node and takes the lowest edge first
	chord := New(3, [][2]int{{0, 1}, {0, 2}, {1, 2}, {2, 0}})
	if c := chord.Cycles(0); len(c) != 1 || !slices.Equal(c[0], []int{0, 1, 2, 0}) {
		t.Fatalf("%v", c)
	}
}

func TestTopoAndHeights(t *testing.T) {
	g := diamond()
	order, ok := g.Topo()
	pos := map[int]int{}
	for i, v := range order {
		pos[v] = i
	}
	if !ok || len(order) != 4 || pos[3] > pos[1] || pos[3] > pos[2] || pos[1] > pos[0] || pos[2] > pos[0] {
		t.Fatalf("%v %v: a node must come before what it depends on", order, ok)
	}
	h, ok := g.Heights()
	// 3 has no dependents (1), 1 and 2 are under 3 (2), 0 is under both (3)
	if !ok || !slices.Equal(h, []float64{3, 2, 2, 1}) {
		t.Fatalf("%v %v", h, ok)
	}
	if _, ok := New(2, [][2]int{{0, 1}, {1, 0}}).Heights(); ok {
		t.Fatal("a cycle has no heights")
	}
	if _, ok := New(1, [][2]int{{0, 0}}).Topo(); ok {
		t.Fatal("a self edge is a cycle")
	}
}

func TestInduced(t *testing.T) {
	g := diamond().Induced([]bool{true, true, false, true})
	if g.N() != 4 || g.Edges() != 2 || len(g.Out(2)) != 0 {
		t.Fatalf("%d edges", g.Edges())
	}
}

func TestBetweennessHandChecked(t *testing.T) {
	bc, err := diamond().Betweenness(bg, 0)
	if err != nil || !slices.Equal(bc, []float64{0, 0.5, 0.5, 0}) {
		t.Fatalf("diamond %v %v", bc, err)
	}
	// 2 -> 1 -> 0: only the middle node lies on a path between two others
	chain, _ := New(3, [][2]int{{2, 1}, {1, 0}}).Betweenness(bg, 0)
	if !slices.Equal(chain, []float64{0, 1, 0}) {
		t.Fatalf("chain %v", chain)
	}
	// a 4-chain: node 1 sits on 3->0 and 2->0 ... pairs (3,0),(3,1)? only through nodes strictly between
	long, _ := New(4, [][2]int{{3, 2}, {2, 1}, {1, 0}}).Betweenness(bg, 0)
	if !slices.Equal(long, []float64{0, 2, 2, 0}) {
		t.Fatalf("long chain %v", long)
	}
}

// Brute force: for every ordered pair, count shortest paths and the share through each node.
func bruteBetweenness(g *Graph) []float64 {
	n := g.N()
	dist := make([][]int, n)
	cnt := make([][]float64, n)
	for s := 0; s < n; s++ {
		dist[s], cnt[s] = make([]int, n), make([]float64, n)
		for i := range dist[s] {
			dist[s][i] = -1
		}
		dist[s][s], cnt[s][s] = 0, 1
		q := []int{s}
		for len(q) > 0 {
			u := q[0]
			q = q[1:]
			for _, v := range g.Out(u) {
				if dist[s][v] < 0 {
					dist[s][v] = dist[s][u] + 1
					q = append(q, int(v))
				}
				if dist[s][v] == dist[s][u]+1 {
					cnt[s][v] += cnt[s][u]
				}
			}
		}
	}
	bc := make([]float64, n)
	for s := 0; s < n; s++ {
		for t := 0; t < n; t++ {
			if s == t || dist[s][t] < 0 {
				continue
			}
			for v := 0; v < n; v++ {
				if v != s && v != t && dist[s][v] >= 0 && dist[v][t] >= 0 && dist[s][v]+dist[v][t] == dist[s][t] {
					bc[v] += cnt[s][v] * cnt[v][t] / cnt[s][t]
				}
			}
		}
	}
	return bc
}

func randomGraph(rng *rand.Rand, n int, p float64, acyclic bool) *Graph {
	var e [][2]int
	for u := 0; u < n; u++ {
		for v := 0; v < n; v++ {
			if (acyclic && v >= u) || (!acyclic && u == v) {
				continue
			}
			if rng.Float64() < p {
				e = append(e, [2]int{u, v})
			}
		}
	}
	return New(n, e)
}

func TestPropertiesOnRandomGraphs(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for k := 0; k < 300; k++ {
		n := 2 + rng.Intn(11)
		g := randomGraph(rng, n, 0.05+rng.Float64()*0.3, k%2 == 0)

		// betweenness equals the brute-force definition
		bc, _ := g.Betweenness(bg, 0)
		for v, want := range bruteBetweenness(g) {
			if !near(bc[v], want) {
				t.Fatalf("graph %d node %d: brandes %v, brute force %v", k, v, bc[v], want)
			}
		}

		// SCCs: u and v share a component exactly when each reaches the other
		reach := closure(g)
		comp := map[int]int{}
		for i, c := range g.SCCs() {
			for _, v := range c {
				comp[v] = i
			}
		}
		for u := 0; u < n; u++ {
			for v := 0; v < n; v++ {
				if (comp[u] == comp[v]) != (u == v || (reach[u][v] && reach[v][u])) {
					t.Fatalf("graph %d: scc of %d and %d wrong", k, u, v)
				}
			}
		}

		// cycles: each is a real closed walk without a repeated inner node, in its own component
		cyclic := 0
		for _, c := range g.SCCs() {
			if len(c) > 1 || slices.Contains(g.Out(c[0]), int32(c[0])) {
				cyclic++
			}
		}
		cycles := g.Cycles(0)
		if len(cycles) != cyclic {
			t.Fatalf("graph %d: %d cycles for %d cyclic components", k, len(cycles), cyclic)
		}
		for _, c := range cycles {
			if c[0] != c[len(c)-1] || len(slices.Compact(slices.Sorted(slices.Values(c[:len(c)-1])))) != len(c)-1 {
				t.Fatalf("graph %d: not a simple cycle %v", k, c)
			}
			for i := 0; i+1 < len(c); i++ {
				if !slices.Contains(g.Out(c[i]), int32(c[i+1])) {
					t.Fatalf("graph %d: missing edge in %v", k, c)
				}
			}
		}

		// heights: brute-force longest chain upward; only defined without cycles
		h, ok := g.Heights()
		if ok != (cyclic == 0) {
			t.Fatalf("graph %d: heights ok=%v with %d cyclic components", k, ok, cyclic)
		}
		if ok {
			for v := 0; v < n; v++ {
				if want := float64(longestUp(g, v)); h[v] != want {
					t.Fatalf("graph %d node %d: height %v, want %v", k, v, h[v], want)
				}
			}
		}
	}
}

func closure(g *Graph) [][]bool {
	n := g.N()
	r := make([][]bool, n)
	for s := range r {
		r[s] = make([]bool, n)
		stack := []int{s}
		for len(stack) > 0 {
			u := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, v := range g.Out(u) {
				if !r[s][v] {
					r[s][v] = true
					stack = append(stack, int(v))
				}
			}
		}
	}
	return r
}

func longestUp(g *Graph, v int) int {
	best := 0
	for _, d := range g.In(v) {
		best = max(best, longestUp(g, int(d)))
	}
	return 1 + best
}

func TestPageRank(t *testing.T) {
	// 1 -> 0 and 2 -> 0: node 0 is depended on by both and must lead
	g := New(3, [][2]int{{1, 0}, {2, 0}})
	r, err := g.PageRank(bg, 0.85, 100)
	if err != nil {
		t.Fatal(err)
	}
	sum := r[0] + r[1] + r[2]
	if !near(sum, 1) || !(r[0] > r[1]) || !near(r[1], r[2]) {
		t.Fatalf("%v sum %v", r, sum)
	}
	// hand-solved: r1 = r2 = (1-d)/n + d*dangling/n with dangling = r0, r0 = base + d*(r1+r2)
	d := 0.85
	// unknowns: a = r0, b = r1 = r2; a + 2b = 1; b = (1-d)/3 + d*a/3
	b := (1 - d) / 3 / (1 - 2*d/3*0) // placeholder replaced below
	_ = b
	// with a = r0 and b = r1 = r2: a + 2b = 1 and b = (1-d)/3 + d*a/3, so b*(1+2d/3) = 1/3
	bb := (1.0 / 3) / (1 + 2*d/3)
	if math.Abs(r[1]-bb) > 1e-6 {
		t.Fatalf("r1 = %v, hand-solved %v", r[1], bb)
	}
	// a ring is symmetric
	ring, _ := New(4, [][2]int{{0, 1}, {1, 2}, {2, 3}, {3, 0}}).PageRank(bg, 0.85, 100)
	for _, v := range ring {
		if !near(v, 0.25) {
			t.Fatalf("%v", ring)
		}
	}
	if r, err := New(0, nil).PageRank(bg, 0.85, 10); r != nil || err != nil {
		t.Fatal("empty graph")
	}
}

func TestEigenvector(t *testing.T) {
	// two nodes depending on each other converge to equal unit-length scores
	ev, _ := New(2, [][2]int{{0, 1}, {1, 0}}).Eigenvector(bg)
	if !near(ev[0], ev[1]) || !near(ev[0]*ev[0]+ev[1]*ev[1], 1) {
		t.Fatalf("%v", ev)
	}
	// 2 -> 1 -> 0 drains: the last non-zero vector stays, with all the weight on node 0
	chain, _ := New(3, [][2]int{{2, 1}, {1, 0}}).Eigenvector(bg)
	if !near(chain[0], 1) || chain[1] != 0 || chain[2] != 0 {
		t.Fatalf("%v", chain)
	}
}

func TestCancelledContextStopsEveryIterativeAlgorithm(t *testing.T) {
	ctx, cancel := context.WithCancel(bg)
	cancel()
	g := diamond()
	if _, err := g.Betweenness(ctx, 0); err == nil {
		t.Error("betweenness")
	}
	if _, err := g.PageRank(ctx, 0.85, 10); err == nil {
		t.Error("pagerank")
	}
	if _, err := g.Eigenvector(ctx); err == nil {
		t.Error("eigenvector")
	}
}

func TestSampledBetweennessIsDeterministicAndScaled(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	g := randomGraph(rng, 60, 0.08, true)
	a, _ := g.Betweenness(bg, 20)
	b, _ := g.Betweenness(bg, 20)
	if !slices.Equal(a, b) {
		t.Fatal("same sources every run")
	}
	exact, _ := g.Betweenness(bg, 0)
	sa, se := 0.0, 0.0
	for i := range a {
		sa += a[i]
		se += exact[i]
	}
	if se == 0 || sa < se/3 || sa > se*3 {
		t.Fatalf("estimate total %v far from exact %v", sa, se)
	}
}

func TestLongChainDoesNotOverflowTheStack(t *testing.T) {
	const n = 200_000
	e := make([][2]int, 0, n)
	for i := 1; i < n; i++ {
		e = append(e, [2]int{i, i - 1})
	}
	g := New(n, e)
	if len(g.SCCs()) != n {
		t.Fatal("every node of a chain is its own component")
	}
	if h, ok := g.Heights(); !ok || h[0] != n {
		t.Fatalf("height of the chain head %v", h[0])
	}
}

func TestInducedPreservesSortedAdjacencyAndEdgeCount(t *testing.T) {
	edges := [][2]int{
		{0, 2}, {0, 1}, {0, 2}, {1, 3}, {2, 3}, {3, 4}, {4, 1}, {2, 2},
	}
	g := New(5, edges)
	keep := []bool{true, true, false, true, true}
	got := g.Induced(keep)
	want := New(5, [][2]int{{0, 1}, {1, 3}, {3, 4}, {4, 1}})
	if got.Edges() != want.Edges() {
		t.Fatalf("Induced edges=%d, want %d", got.Edges(), want.Edges())
	}
	for u := 0; u < 5; u++ {
		if !slices.Equal(got.Out(u), want.Out(u)) {
			t.Fatalf("Out(%d)=%v, want %v", u, got.Out(u), want.Out(u))
		}
		if !slices.Equal(got.In(u), want.In(u)) {
			t.Fatalf("In(%d)=%v, want %v", u, got.In(u), want.In(u))
		}
	}
}
