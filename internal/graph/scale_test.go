package graph_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/graph"
)

// The shapes that make a naive analysis superlinear, each about n issues.
var scaleShapes = []struct {
	name  string
	build func(n int) []graph.Issue
}{
	{"random", func(n int) []graph.Issue { return randomIssues(1, n, false, true) }},
	{"chain", func(n int) []graph.Issue { // each waits on the one before
		return linked(n, func(i int) []graph.Dependency { return []graph.Dependency{dep(scaleID(i - 1))} })
	}},
	{"hub", func(n int) []graph.Issue { // everything waits on one
		return linked(n, func(int) []graph.Dependency { return []graph.Dependency{dep(scaleID(0))} })
	}},
	{"dense-cycle", func(n int) []graph.Issue { // everything reaches everything, 20 links each
		return linked(n, func(i int) []graph.Dependency {
			var ds []graph.Dependency
			for k := 1; k <= 20; k++ {
				ds = append(ds, dep(scaleID((i+k*k)%n)))
			}
			return ds
		})
	}},
	{"blocked-epic", blockedEpic},
	{"nested-epics", func(n int) []graph.Issue { return nestedEpics(n, 100) }},
}

func scaleID(i int) string { return fmt.Sprintf("ab-%06d", i) }

func linked(n int, deps func(i int) []graph.Dependency) []graph.Issue {
	out := []graph.Issue{is(scaleID(0), graph.StatusOpen)}
	for i := 1; i < n; i++ {
		out = append(out, is(scaleID(i), graph.StatusOpen, deps(i)...))
	}
	return out
}

// blockedEpic is one epic that waits on n/2 issues and has n/2 children.
func blockedEpic(n int) []graph.Issue {
	epic := is("ab-epic", graph.StatusOpen)
	var out []graph.Issue
	for i := 0; i < n/2; i++ {
		b := scaleID(i)
		epic.DependsOn = append(epic.DependsOn, dep(b))
		out = append(out, is(b, graph.StatusOpen), is("ab-child-"+b, graph.StatusOpen, child("ab-epic")))
	}
	return append(out, epic)
}

// nestedEpics is n issues in parent-child chains depth deep, the top of each waiting on one issue.
func nestedEpics(n, depth int) []graph.Issue {
	out := []graph.Issue{is("ab-gate", graph.StatusOpen)}
	for i := 0; i < n; i++ {
		d := child(scaleID(i - 1))
		if i%depth == 0 {
			d = dep("ab-gate")
		}
		out = append(out, is(scaleID(i), graph.StatusOpen, d))
	}
	return out
}

func BenchmarkAnalyzeShapes(b *testing.B) {
	for _, s := range scaleShapes {
		for _, n := range []int{2_000, 20_000} {
			b.Run(fmt.Sprintf("%s/%d", s.name, n), func(b *testing.B) {
				issues := s.build(n)
				b.ReportAllocs()
				for b.Loop() {
					if _, err := graph.NewEngine().Analyze(context.Background(), issues); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// readySet is the ready tasks of a report: the tracks list each of them once.
func readySet(r core.InsightsReport) map[string]bool {
	out := map[string]bool{}
	for _, t := range r.Tracks {
		for _, id := range t.Items {
			out[id] = true
		}
	}
	return out
}

// What closing one issue unblocks is, by definition, the ready tasks gained by closing it: check the
// blockers list against exactly that, on small trackers with several parents, loops of parents,
// issues that wait on themselves or on an ancestor, and closed work in between.
func TestUnblocksIsWhatClosingTheIssueFrees(t *testing.T) {
	statuses := []graph.Status{graph.StatusOpen, graph.StatusOpen, graph.StatusOpen, graph.StatusInProgress, graph.StatusBlocked, graph.StatusClosed}
	listed := 0
	for seed := int64(0); seed < 3000; seed++ {
		rng := rand.New(rand.NewSource(seed))
		n := 2 + rng.Intn(8)
		issues := make([]graph.Issue, n)
		for i := range issues {
			issues[i] = is(scaleID(i), statuses[rng.Intn(len(statuses))])
			for k := rng.Intn(3); k > 0; k-- {
				issues[i].DependsOn = append(issues[i].DependsOn, child(scaleID(rng.Intn(n))))
			}
			if rng.Intn(3) == 0 {
				issues[i].DependsOn = append(issues[i].DependsOn, dep(scaleID(rng.Intn(n))))
			}
		}
		r := analyze(t, issues)
		before := readySet(r)
		type gain struct {
			id string
			n  int
		}
		var want, got []gain
		for i := range issues {
			was := issues[i].Status
			if was == graph.StatusClosed {
				continue
			}
			issues[i].Status = graph.StatusClosed
			g := gain{id: issues[i].ID}
			for id := range readySet(analyze(t, issues)) {
				if !before[id] {
					g.n++
				}
			}
			issues[i].Status = was
			if g.n > 0 {
				want = append(want, g)
			}
		}
		slices.SortStableFunc(want, func(a, b gain) int { return cmp.Compare(b.n, a.n) })
		want = want[:min(len(want), 5)]
		for _, b := range r.Blockers {
			got = append(got, gain{b.ID, b.Unblocks})
		}
		if !slices.Equal(got, want) {
			t.Fatalf("seed %d: blockers %v, closing each issue frees %v\n%+v", seed, got, want, issues)
		}
		listed += len(got)
	}
	if listed < 1000 {
		t.Fatalf("only %d blockers in all: the trackers are too simple to check anything", listed)
	}
}

// Finding what each issue unblocks takes memory in proportion to the tracker, also when many
// children inherit many dependencies or a long line of parents: four times the issues must not
// allocate much more than four times as much (it was sixteen for a blocked epic).
func TestUnblocksAllocatesInProportion(t *testing.T) {
	for _, s := range scaleShapes {
		if s.name == "dense-cycle" {
			continue // slow, and has no parents
		}
		alloc := func(n int) float64 {
			issues := s.build(n)
			var a, b runtime.MemStats
			runtime.ReadMemStats(&a)
			analyze(t, issues)
			runtime.ReadMemStats(&b)
			return float64(b.TotalAlloc-a.TotalAlloc) / float64(n)
		}
		small, large := alloc(1_000), alloc(4_000)
		if large > 2*small || large > 20_000 {
			t.Errorf("%s: %.0f bytes an issue at 1,000 issues, %.0f at 4,000", s.name, small, large)
		}
	}
}

// endingContext ends after its Err has been asked a number of times, at the same point on every run.
type endingContext struct {
	context.Context
	left int
}

func (c *endingContext) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// Past the size where centrality is skipped, finding what each issue unblocks is the last long step:
// a context that ends in it must end the analysis there.
func TestCancelDuringUnblocksEndsTheAnalysis(t *testing.T) {
	issues := blockedEpic(50_100)
	_, err := graph.NewEngine().Analyze(&endingContext{context.Background(), len(issues) + 10}, issues)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v, want the context's", err)
	}
}
