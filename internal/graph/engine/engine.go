// Package engine holds the graph algorithms behind abacus's task insights, written from their
// published definitions: Tarjan's strongly connected components, Kahn's topological order,
// longest-path heights, Brandes betweenness, PageRank and power-iteration eigenvector centrality.
//
// A Graph is a directed graph over nodes 0..N-1 where an edge u -> v means "u depends on v".
// Every function is deterministic (adjacency is sorted, ties never depend on map order), takes a
// context and stops with its error when it is done, and starts no goroutine.
package engine

import (
	"context"
	"math"
	"slices"
	"sort"
)

// Graph is an immutable directed graph in adjacency-list form.
type Graph struct {
	out, in [][]int32
	edges   int
}

// New builds a graph of n nodes. Edges outside 0..n-1 are dropped and duplicates collapse; a
// self edge is kept (it is a cycle of one).
func New(n int, edges [][2]int) *Graph {
	g := &Graph{out: make([][]int32, n), in: make([][]int32, n)}
	for _, e := range edges {
		if e[0] < 0 || e[0] >= n || e[1] < 0 || e[1] >= n {
			continue
		}
		g.out[e[0]] = append(g.out[e[0]], int32(e[1]))
	}
	for u := range g.out {
		slices.Sort(g.out[u])
		g.out[u] = slices.Compact(g.out[u])
		g.edges += len(g.out[u])
		for _, v := range g.out[u] {
			g.in[v] = append(g.in[v], int32(u))
		}
	}
	return g
}

// N is the node count and Edges the distinct edge count.
func (g *Graph) N() int     { return len(g.out) }
func (g *Graph) Edges() int { return g.edges }

// Out lists what u depends on and In what depends on u, both ascending. Callers must not modify them.
func (g *Graph) Out(u int) []int32 { return g.out[u] }
func (g *Graph) In(u int) []int32  { return g.in[u] }

// Induced keeps the nodes where keep is true: same numbering, every edge touching a dropped
// node removed. Since g.out is already sorted and unique and u iterates ascending, both out and in
// adjacency lists are populated directly in sorted order without re-sorting.
func (g *Graph) Induced(keep []bool) *Graph {
	n := g.N()
	ig := &Graph{out: make([][]int32, n), in: make([][]int32, n)}
	for u, vs := range g.out {
		if !keep[u] || len(vs) == 0 {
			continue
		}
		var out []int32
		for _, v := range vs {
			if keep[v] {
				out = append(out, v)
				ig.in[v] = append(ig.in[v], int32(u))
			}
		}
		if len(out) > 0 {
			ig.out[u] = out
			ig.edges += len(out)
		}
	}
	return ig
}

// SCCs returns the strongly connected components (Tarjan, iterative so a long chain cannot
// overflow the stack). Each component is ascending; components are ordered by smallest member.
func (g *Graph) SCCs() [][]int {
	n := g.N()
	index := make([]int32, n)
	low := make([]int32, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}
	var (
		next  int32
		stack []int32
		out   [][]int
		call  []frame
	)
	for root := 0; root < n; root++ {
		if index[root] != -1 {
			continue
		}
		call = append(call[:0], frame{v: int32(root)})
		for len(call) > 0 {
			f := &call[len(call)-1]
			v := f.v
			if f.i == 0 {
				index[v], low[v] = next, next
				next++
				stack = append(stack, v)
				onStack[v] = true
			}
			if int(f.i) < len(g.out[v]) {
				w := g.out[v][f.i]
				f.i++
				switch {
				case index[w] == -1:
					call = append(call, frame{v: w})
				case onStack[w]:
					low[v] = min(low[v], index[w])
				}
				continue
			}
			if low[v] == index[v] {
				var comp []int
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					comp = append(comp, int(w))
					if w == v {
						break
					}
				}
				slices.Sort(comp)
				out = append(out, comp)
			}
			call = call[:len(call)-1]
			if len(call) > 0 {
				p := call[len(call)-1].v
				low[p] = min(low[p], low[v])
			}
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a][0] < out[b][0] })
	return out
}

// frame is one level of an iterative depth-first search: node v, next out-edge i. A node is
// entered when i is 0 on its first visit; a frame that has a child pushed keeps i > 0.
type frame struct{ v, i int32 }

// Cycles returns one cycle per cyclic strongly connected component (a component of two or more
// nodes, or one node with a self edge), each written start..start with the start repeated at the
// end. The cycle is the one a depth-first search from the component's smallest node finds first,
// taking out-edges in ascending order. Shortest cycles first, then by node numbers; at most
// limit (0 means no limit).
func (g *Graph) Cycles(limit int) [][]int {
	var out [][]int
	for _, comp := range g.SCCs() {
		if len(comp) == 1 {
			if _, ok := slices.BinarySearch(g.out[comp[0]], int32(comp[0])); ok {
				out = append(out, []int{comp[0], comp[0]})
			}
			continue
		}
		if c := g.cycleIn(comp); c != nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if len(out[a]) != len(out[b]) {
			return len(out[a]) < len(out[b])
		}
		return slices.Compare(out[a], out[b]) < 0
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (g *Graph) cycleIn(comp []int) []int {
	in := make(map[int32]bool, len(comp))
	for _, v := range comp {
		in[int32(v)] = true
	}
	onStack := map[int32]int{} // node -> position on the path
	done := map[int32]bool{}
	path := []int32{int32(comp[0])}
	next := map[int32]int{}
	onStack[int32(comp[0])] = 0
	for len(path) > 0 {
		u := path[len(path)-1]
		adj := g.out[u]
		i := next[u]
		if i == len(adj) {
			done[u] = true
			delete(onStack, u)
			path = path[:len(path)-1]
			continue
		}
		next[u] = i + 1
		v := adj[i]
		if !in[v] {
			continue
		}
		if pos, ok := onStack[v]; ok {
			c := make([]int, 0, len(path)-pos+1)
			for _, p := range path[pos:] {
				c = append(c, int(p))
			}
			return append(c, int(v))
		}
		if !done[v] {
			onStack[v] = len(path)
			path = append(path, v)
		}
	}
	return nil
}

// Topo is Kahn's algorithm: an order in which every node comes before the nodes it depends on
// (dependents first), and false when the graph has a cycle. The order is the same on every run;
// nothing else is promised about nodes that do not depend on each other.
func (g *Graph) Topo() ([]int, bool) {
	n := g.N()
	indeg := make([]int32, n)
	for v := range g.in {
		indeg[v] = int32(len(g.in[v]))
	}
	var ready []int32
	for v := 0; v < n; v++ {
		if indeg[v] == 0 {
			ready = append(ready, int32(v))
		}
	}
	order := make([]int, 0, n)
	for len(ready) > 0 {
		u := ready[len(ready)-1]
		ready = ready[:len(ready)-1]
		order = append(order, int(u))
		for _, v := range g.out[u] {
			if indeg[v]--; indeg[v] == 0 {
				ready = append(ready, v)
			}
		}
	}
	return order, len(order) == n
}

// Heights is the longest-path DP: height(v) = 1 + the largest height among the nodes that
// depend on v, so a node nothing depends on has height 1 and a node heading a chain of k
// dependents-of-dependents has height k+1. ok is false when the graph has a cycle.
func (g *Graph) Heights() (h []float64, ok bool) {
	order, ok := g.Topo()
	if !ok {
		return nil, false
	}
	h = make([]float64, g.N())
	for _, u := range order {
		best := 0.0
		for _, d := range g.in[u] {
			best = max(best, h[d])
		}
		h[u] = 1 + best
	}
	return h, true
}

// Betweenness is Brandes' algorithm on the directed, unweighted graph: for every node, the
// number of shortest paths between other node pairs that pass through it, each pair's paths
// weighing 1 in total. Scores are not normalized.
//
// Every node is a source when the graph has at most maxSources nodes; above that, maxSources
// sources spread evenly over the node numbers are used and the sums are scaled by N/maxSources
// (an estimate, and the same one on every run). maxSources <= 0 means every node.
func (g *Graph) Betweenness(ctx context.Context, maxSources int) ([]float64, error) {
	n := g.N()
	bc := make([]float64, n)
	step, scale := 1.0, 1.0
	if maxSources > 0 && n > maxSources {
		step = float64(n) / float64(maxSources)
		scale = step
	}
	dist := make([]int32, n)
	sigma := make([]float64, n)
	delta := make([]float64, n)
	queue := make([]int32, 0, n)
	for k := 0; ; k++ {
		s := int(float64(k) * step)
		if s >= n {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(g.out[s]) == 0 {
			continue
		}
		for i := range dist {
			dist[i], sigma[i], delta[i] = -1, 0, 0
		}
		dist[s], sigma[s] = 0, 1
		queue = append(queue[:0], int32(s))
		for h := 0; h < len(queue); h++ { // queue doubles as the visit order
			u := queue[h]
			for _, v := range g.out[u] {
				if dist[v] < 0 {
					dist[v] = dist[u] + 1
					queue = append(queue, v)
				}
				if dist[v] == dist[u]+1 {
					sigma[v] += sigma[u]
				}
			}
		}
		for h := len(queue) - 1; h > 0; h-- { // farthest first
			w := queue[h]
			for _, v := range g.in[w] {
				if dist[v] == dist[w]-1 {
					delta[v] += sigma[v] / sigma[w] * (1 + delta[w])
				}
			}
			bc[w] += delta[w]
		}
	}
	if scale != 1 {
		for i := range bc {
			bc[i] *= scale
		}
	}
	return bc, nil
}

// PageRank is the standard random-surfer rank with the given damping (0.85 is customary), run
// until the total change is under 1e-9 or iters rounds. A node's rank flows along its out-edges,
// so on a dependency graph the issues many others depend on rank highest. Ranks sum to 1.
func (g *Graph) PageRank(ctx context.Context, damping float64, iters int) ([]float64, error) {
	n := g.N()
	if n == 0 {
		return nil, nil
	}
	r := make([]float64, n)
	nr := make([]float64, n)
	for i := range r {
		r[i] = 1 / float64(n)
	}
	for it := 0; it < iters; it++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dangling := 0.0
		for u := range r {
			if len(g.out[u]) == 0 {
				dangling += r[u]
			}
		}
		base := (1-damping)/float64(n) + damping*dangling/float64(n)
		change := 0.0
		for v := range nr {
			s := 0.0
			for _, u := range g.in[v] {
				s += r[u] / float64(len(g.out[u]))
			}
			nr[v] = base + damping*s
			change += math.Abs(nr[v] - r[v])
		}
		r, nr = nr, r
		if change < 1e-9 {
			break
		}
	}
	return r, nil
}

// Eigenvector is eigenvector centrality by power iteration: a node's score is the sum of the
// scores of the nodes that depend on it, rescaled to unit length each round, for 50 rounds. When
// a round sums to zero (a graph with no cycle drains to nothing) the last non-zero vector stays.
func (g *Graph) Eigenvector(ctx context.Context) ([]float64, error) {
	n := g.N()
	if n == 0 {
		return nil, nil
	}
	vec := make([]float64, n)
	work := make([]float64, n)
	for i := range vec {
		vec[i] = 1 / float64(n)
	}
	for it := 0; it < 50; it++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sum := 0.0
		for i := range work {
			s := 0.0
			for _, j := range g.in[i] {
				s += vec[j]
			}
			work[i] = s
			sum += s * s
		}
		if sum == 0 {
			break
		}
		norm := 1 / math.Sqrt(sum)
		for i := range work {
			vec[i] = work[i] * norm
		}
	}
	return vec, nil
}
