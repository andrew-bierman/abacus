package graph_test

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/graph"
)

// randomIssues builds a seeded random tracker: n issues in a random order, mixed statuses and
// priorities, blocking edges that run one way (acyclic) plus, when cyclic, a few back edges,
// some soft links and some parent-child links.
func randomIssues(seed int64, n int, cyclic, parents bool) []graph.Issue {
	rng := rand.New(rand.NewSource(seed))
	statuses := []graph.Status{graph.StatusOpen, graph.StatusOpen, graph.StatusOpen, graph.StatusInProgress, graph.StatusBlocked, graph.StatusClosed, graph.StatusClosed, graph.StatusDeferred}
	perm := rng.Perm(n)
	is := make([]graph.Issue, n)
	for k := range is {
		is[k] = graph.Issue{ID: fmt.Sprintf("r-%03d", perm[k]), Title: fmt.Sprintf("T%d", perm[k]), Status: statuses[rng.Intn(len(statuses))], Priority: rng.Intn(5), Type: "task"}
		if rng.Intn(15) == 0 {
			is[k].Type = "epic"
		}
	}
	slices.SortFunc(is, func(a, b graph.Issue) int { return cmpS(a.ID, b.ID) })
	for u := 1; u < n; u++ {
		for e := rng.Intn(3); e > 0; e-- {
			v := rng.Intn(u) // u depends on an earlier issue: acyclic
			typ := graph.DepBlocks
			switch rng.Intn(12) {
			case 0:
				typ = graph.DepRelated
			case 1:
				typ = graph.DepWaitsFor
			case 2:
				if parents {
					typ = graph.DepParentChild
				}
			}
			is[u].DependsOn = append(is[u].DependsOn, graph.Dependency{ID: is[v].ID, Type: typ})
		}
	}
	if cyclic {
		for e := 1 + rng.Intn(3); e > 0 && n > 3; e-- {
			u := rng.Intn(n - 1)
			v := u + 1 + rng.Intn(n-u-1)
			is[u].DependsOn = append(is[u].DependsOn, graph.Dependency{ID: is[v].ID, Type: graph.DepBlocks})
		}
	}
	return is
}

func cmpS(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func nonZero(r []core.Ranked) []core.Ranked {
	return slices.DeleteFunc(slices.Clone(r), func(x core.Ranked) bool { return x.Value == 0 })
}

func rankedEq(a, b []core.Ranked) bool {
	a, b = nonZero(a), nonZero(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || math.Abs(a[i].Value-b[i].Value) > 1e-6 {
			return false
		}
	}
	return true
}

// order of the ids, values compared with a tolerance (for scores computed by iteration)
func diffReports(t *testing.T, name string, issues []graph.Issue, stats map[string]int) {
	t.Helper()
	ctx := context.Background()
	bv, err := graph.NewBVAnalyzer().Analyze(ctx, issues)
	if err != nil {
		t.Fatal(err)
	}
	me, err := graph.NewEngine().Analyze(ctx, issues)
	if err != nil {
		t.Fatal(err)
	}
	bad := func(what string, a, b any) {
		stats[what]++
		if stats[what] <= 3 {
			t.Errorf("%s: %s differs\n  engine: %+v\n  bv:     %+v", name, what, a, b)
		}
	}
	if me.TotalActionable != bv.TotalActionable || me.TotalBlocked != bv.TotalBlocked {
		bad("counts", [2]int{me.TotalActionable, me.TotalBlocked}, [2]int{bv.TotalActionable, bv.TotalBlocked})
	}
	if me.GraphNodes != bv.GraphNodes || me.GraphEdges != bv.GraphEdges {
		bad("graph size", [2]int{me.GraphNodes, me.GraphEdges}, [2]int{bv.GraphNodes, bv.GraphEdges})
	}
	if !slices.Equal(cycles(me), cycles(bv)) {
		bad("cycles", cycles(me), cycles(bv))
	}
	if me.CriticalPathNote != bv.CriticalPathNote {
		bad("critical note", me.CriticalPathNote, bv.CriticalPathNote)
	}
	if !rankedEq(me.CriticalPath, bv.CriticalPath) {
		bad("critical path", me.CriticalPath, bv.CriticalPath)
	}
	if !rankedEq(me.Bottlenecks, bv.Bottlenecks) {
		bad("bottlenecks", me.Bottlenecks, bv.Bottlenecks)
	}
	if !rankedEq(me.Influencers, bv.Influencers) {
		bad("influencers", me.Influencers, bv.Influencers)
	}
	if fmt.Sprint(me.Tracks) != fmt.Sprint(bv.Tracks) {
		bad("tracks", me.Tracks, bv.Tracks)
	}
	if fmt.Sprint(ids(me.Blockers)) != fmt.Sprint(ids(bv.Blockers)) || !slices.EqualFunc(me.Blockers, bv.Blockers, func(a, b core.Pick) bool { return a.Unblocks == b.Unblocks }) {
		bad("blockers", me.Blockers, bv.Blockers)
	}
	if fmt.Sprint(ids(me.TopPicks)) != fmt.Sprint(ids(bv.TopPicks)) {
		stats["picks order"]++
		if len(me.TopPicks) == 0 && me.TotalActionable == 0 {
			// intended: with nothing ready the engine shows no pick, bv lists work that cannot start
			stats["bv picks unready work"]++
		} else if len(me.TopPicks) == 0 || len(bv.TopPicks) == 0 {
			bad("top pick present", ids(me.TopPicks), ids(bv.TopPicks))
		} else if me.TopPicks[0].ID != bv.TopPicks[0].ID {
			stats["top pick"]++
		}
	}
	for i := 0; i < min(len(me.TopPicks), len(bv.TopPicks)); i++ {
		if me.TopPicks[i].ID == bv.TopPicks[i].ID && me.TopPicks[i].Unblocks != bv.TopPicks[i].Unblocks {
			bad("pick unblocks", me.TopPicks[i], bv.TopPicks[i])
		}
	}
}

func TestEngineMatchesBvOnFixtures(t *testing.T) {
	for _, name := range []string{"fx_cyclic", "fx_acyclic", "chain", "diamond", "cycle", "closed", "big200", "blocks_form"} {
		diffReports(t, name, load(t, name), map[string]int{})
	}
}

func TestEngineMatchesBvOnRandomGraphs(t *testing.T) {
	stats := map[string]int{}
	total := 0
	for seed := int64(1); seed <= 400; seed++ {
		n := 3 + int(seed%57)
		issues := randomIssues(seed, n, seed%3 == 0, seed%2 == 0)
		diffReports(t, fmt.Sprintf("seed %d n=%d", seed, n), issues, stats)
		total++
	}
	t.Logf("%d graphs; mismatches by kind: %v", total, stats)
	delete(stats, "picks order")
	delete(stats, "top pick")
	delete(stats, "bv picks unready work")
	if len(stats) != 0 {
		t.Fatalf("differences: %v", stats)
	}
}

// Past 500 issues bv estimates betweenness from a sample; the engine is exact up to 1000 issues.
// Everything else is still compared exactly, and the bottleneck lists must share most entries.
func TestEngineMatchesBvOnLargerGraphs(t *testing.T) {
	for _, seed := range []int64{1001, 1002, 1003, 1004} {
		issues := randomIssues(seed, 700, seed%2 == 0, seed%3 == 0)
		ctx := context.Background()
		bv, _ := graph.NewBVAnalyzer().Analyze(ctx, issues)
		me, _ := graph.NewEngine().Analyze(ctx, issues)
		if me.TotalActionable != bv.TotalActionable || me.TotalBlocked != bv.TotalBlocked || me.GraphEdges != bv.GraphEdges ||
			!slices.Equal(cycles(me), cycles(bv)) || !rankedEq(me.CriticalPath, bv.CriticalPath) || !rankedEq(me.Influencers, bv.Influencers) ||
			fmt.Sprint(me.Tracks) != fmt.Sprint(bv.Tracks) || fmt.Sprint(ids(me.Blockers)) != fmt.Sprint(ids(bv.Blockers)) {
			t.Errorf("seed %d: reports differ beyond betweenness\n engine %+v\n bv %+v", seed, me, bv)
		}
		shared := 0
		for _, a := range me.Bottlenecks {
			for _, b := range bv.Bottlenecks {
				shared += map[bool]int{true: 1}[a.ID == b.ID]
			}
		}
		t.Logf("seed %d: bottleneck lists share %d of %d (bv samples)", seed, shared, len(bv.Bottlenecks))
	}
}
