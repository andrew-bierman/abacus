package graph_test

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/graph"
)

func child(of string) graph.Dependency { return graph.Dependency{ID: of, Type: graph.DepParentChild} }

func tracksOf(r core.InsightsReport) string {
	var parts []string
	for _, t := range r.Tracks {
		parts = append(parts, t.ID+":"+strings.Join(t.Items, ","))
	}
	return strings.Join(parts, " ")
}

// A child inherits its open parent's unmet dependencies: it is not ready while the parent waits on
// something, and is ready once the parent's own dependencies are met (the parent itself need not be
// closed). A closed parent is ignored.
func TestParentChildInheritsTheParentsUnmetDependencies(t *testing.T) {
	blocker := is("blocker", graph.StatusOpen)
	for _, c := range []struct {
		name       string
		parent     graph.Issue
		actionable []string // ids of the ready ones among parent and child
	}{
		{"parent waits on an open blocker", is("parent", graph.StatusOpen, dep("blocker")), []string{"blocker"}},
		{"parent's dependencies are met", is("parent", graph.StatusOpen), []string{"blocker", "child", "parent"}},
		{"a closed parent is ignored", is("parent", graph.StatusClosed, dep("blocker")), []string{"blocker", "child"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := analyze(t, []graph.Issue{blocker, c.parent, is("child", graph.StatusOpen, child("parent"))})
			var got []string
			for _, tr := range r.Tracks {
				got = append(got, tr.Items...)
			}
			if fmt.Sprint(sorted(got)) != fmt.Sprint(c.actionable) {
				t.Fatalf("ready %v, want %v", sorted(got), c.actionable)
			}
		})
	}
	// a loop of parent-child links is never ready
	r := analyze(t, []graph.Issue{is("a", graph.StatusOpen, child("b")), is("b", graph.StatusOpen, child("a"))})
	if r.TotalActionable != 0 {
		t.Fatalf("%+v", r)
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// X "unblocks" the tasks that become ready when X alone is closed: the sole unmet blocker.
func TestUnblocksCountsOnlyTasksWhoseSoleBlockerIsClosed(t *testing.T) {
	r := analyze(t, []graph.Issue{
		is("a", graph.StatusOpen), is("b", graph.StatusOpen),
		is("only-a", graph.StatusOpen, dep("a")),
		is("needs-both", graph.StatusOpen, dep("a"), dep("b")),
		is("blocked-status", graph.StatusBlocked, dep("a")),
		is("deferred", graph.StatusDeferred, dep("a")),
		is("done", graph.StatusClosed, dep("a")),
	})
	byID := map[string]core.Pick{}
	for _, b := range r.Blockers {
		byID[b.ID] = b
	}
	if byID["a"].Unblocks != 1 || byID["b"].Unblocks != 0 || len(r.Blockers) != 1 {
		t.Fatalf("only-a is the one task a alone frees: %+v", r.Blockers)
	}
}

// Closing a parent frees a child that was only held by the parent's own unmet dependencies.
func TestUnblocksThroughParentChild(t *testing.T) {
	r := analyze(t, []graph.Issue{
		is("blocker", graph.StatusOpen),
		is("parent", graph.StatusOpen, dep("blocker")),
		is("child", graph.StatusOpen, child("parent")),
	})
	got := map[string]int{}
	for _, b := range r.Blockers {
		got[b.ID] = b.Unblocks
	}
	// closing blocker frees the parent and, through it, the child; closing the parent alone frees the child
	if got["blocker"] != 2 || got["parent"] != 1 {
		t.Fatalf("%+v", r.Blockers)
	}
}

func TestNextPickEligibility(t *testing.T) {
	epic := is("epic", graph.StatusOpen)
	epic.Type = "epic"
	epic.Priority = 0
	parent := is("parent", graph.StatusOpen)
	parent.Priority = 0
	r := analyze(t, []graph.Issue{
		epic, parent, is("kid", graph.StatusOpen, child("parent")),
		is("claimed", graph.StatusInProgress), is("plain", graph.StatusOpen),
	})
	// the epic, the parent with open work and the claimed task are ready but not picks
	if len(r.TopPicks) != 2 || r.TopPicks[0].ID == "epic" || r.TopPicks[0].ID == "parent" || r.TopPicks[0].ID == "claimed" {
		t.Fatalf("%+v", r.TopPicks)
	}
	got := map[string]bool{}
	for _, p := range r.TopPicks {
		got[p.ID] = true
	}
	if !got["plain"] || !got["kid"] {
		t.Fatalf("%+v", r.TopPicks)
	}
	// with nothing claimable the ready in-progress work is shown instead
	r = analyze(t, []graph.Issue{is("claimed", graph.StatusInProgress), is("later", graph.StatusOpen, dep("claimed"))})
	if len(r.TopPicks) != 1 || r.TopPicks[0].ID != "claimed" {
		t.Fatalf("%+v", r.TopPicks)
	}
	// with nothing ready there is no pick at all, and the blockers say what to clear
	r = analyze(t, []graph.Issue{is("d", graph.StatusDeferred), is("w", graph.StatusOpen, dep("d"))})
	if len(r.TopPicks) != 0 || r.TotalActionable != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestPickScoreAndReasons(t *testing.T) {
	r := analyze(t, load(t, "diamond"))
	p := r.TopPicks[0]
	if p.ID != "dm-1" || p.Unblocks != 2 || p.Score <= 0 || p.Score > 1 || len(p.Reasons) == 0 {
		t.Fatalf("%+v", p)
	}
	for _, why := range p.Reasons {
		if strings.TrimSpace(why) == "" {
			t.Fatalf("empty reason in %v", p.Reasons)
		}
	}
	// the score is a pure function of the graph
	if q := analyze(t, load(t, "diamond")).TopPicks[0]; !reflect.DeepEqual(p, q) {
		t.Fatalf("%+v vs %+v", p, q)
	}
}

func TestTracksAreNamedAndOrdered(t *testing.T) {
	var is27 []graph.Issue
	for i := 0; i < 27; i++ {
		is27 = append(is27, graph.Issue{ID: fmt.Sprintf("t-%02d", i), Title: "t", Status: graph.StatusOpen, Priority: 2})
	}
	r := analyze(t, is27)
	if len(r.Tracks) != 27 || r.Tracks[0].ID != "track-A" || r.Tracks[25].ID != "track-Z" || r.Tracks[26].ID != "track-AA" {
		t.Fatalf("%d tracks, first %q, 26th %q, 27th %q", len(r.Tracks), r.Tracks[0].ID, r.Tracks[25].ID, r.Tracks[26].ID)
	}
	// items sort by priority, then id; a closed issue links its neighbours without being listed
	a, b, c := is("a", graph.StatusOpen), is("b", graph.StatusOpen), is("c", graph.StatusOpen)
	a.Priority, b.Priority, c.Priority = 3, 1, 1
	mid := is("mid", graph.StatusClosed, dep("a"), dep("b"), dep("c"))
	if got := tracksOf(analyze(t, []graph.Issue{a, b, c, mid})); got != "track-A:b,c,a" {
		t.Fatalf("%s", got)
	}
}

func TestRepeatedIDKeepsTheLastRecordAndTombstoneIsClosed(t *testing.T) {
	r := analyze(t, []graph.Issue{is("a", graph.StatusClosed), is("a", graph.StatusOpen), is("b", "tombstone"), is("c", graph.StatusOpen, dep("b"))})
	if r.GraphNodes != 3 || r.TotalActionable != 2 || r.TotalBlocked != 0 {
		t.Fatalf("%+v", r)
	}
}

// Input order never matters: the same tracker shuffled gives the same report, run after run.
func TestReportIsDeterministic(t *testing.T) {
	issues := randomIssues(11, 80, true, true)
	want := analyze(t, issues)
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20; i++ {
		rng.Shuffle(len(issues), func(a, b int) { issues[a], issues[b] = issues[b], issues[a] })
		if got := analyze(t, issues); !reflect.DeepEqual(got, want) {
			t.Fatalf("run %d differs:\n%+v\n%+v", i, got, want)
		}
	}
}

func randomIssues(seed int64, n int, cyclic, parents bool) []graph.Issue {
	rng := rand.New(rand.NewSource(seed))
	statuses := []graph.Status{graph.StatusOpen, graph.StatusOpen, graph.StatusOpen, graph.StatusInProgress, graph.StatusBlocked, graph.StatusClosed, graph.StatusClosed, graph.StatusDeferred}
	is := make([]graph.Issue, n)
	for k := range is {
		is[k] = graph.Issue{ID: fmt.Sprintf("r-%03d", k), Title: fmt.Sprintf("T%d", k), Status: statuses[rng.Intn(len(statuses))], Priority: rng.Intn(5), Type: "task"}
		if rng.Intn(15) == 0 {
			is[k].Type = "epic"
		}
	}
	for u := 1; u < n; u++ {
		for e := rng.Intn(3); e > 0; e-- {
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
			is[u].DependsOn = append(is[u].DependsOn, graph.Dependency{ID: is[rng.Intn(u)].ID, Type: typ})
		}
	}
	if cyclic && n > 3 {
		for e := 1 + rng.Intn(3); e > 0; e-- {
			u := rng.Intn(n - 1)
			is[u].DependsOn = append(is[u].DependsOn, graph.Dependency{ID: is[u+1+rng.Intn(n-u-1)].ID, Type: graph.DepBlocks})
		}
	}
	return is
}

// Cycles: one per group of open issues that wait on each other; closing a member of the loop
// ends it, and the critical path comes back.
func TestCyclesIgnoreClosedIssues(t *testing.T) {
	loop := []graph.Issue{is("a", graph.StatusOpen, dep("b")), is("b", graph.StatusOpen, dep("c")), is("c", graph.StatusOpen, dep("a"))}
	r := analyze(t, loop)
	if len(r.Cycles) != 1 || len(r.Cycles[0]) != 4 || r.CriticalPathNote == "" || len(r.CriticalPath) != 0 {
		t.Fatalf("%+v", r)
	}
	loop[2].Status = graph.StatusClosed
	r = analyze(t, loop)
	if len(r.Cycles) != 0 || r.CriticalPathNote != "" || len(r.CriticalPath) == 0 {
		t.Fatalf("a closed member breaks the loop: %+v", r)
	}
	// a self dependency is a cycle of one
	r = analyze(t, []graph.Issue{is("s", graph.StatusOpen, dep("s"))})
	if len(r.Cycles) != 1 || fmt.Sprint(r.Cycles[0]) != "[s s]" {
		t.Fatalf("%+v", r.Cycles)
	}
}

func TestCriticalPathHeightsOnAHandCheckedGraph(t *testing.T) {
	// a <- b <- c, a <- d: heights a=3 (a, b, c), b=2, d=1, c=1
	r := analyze(t, []graph.Issue{is("a", graph.StatusOpen), is("b", graph.StatusOpen, dep("a")), is("c", graph.StatusOpen, dep("b")), is("d", graph.StatusOpen, dep("a"))})
	got := map[string]float64{}
	for _, k := range r.CriticalPath {
		got[k.ID] = k.Value
	}
	if fmt.Sprint(got) != "map[a:3 b:2 c:1 d:1]" {
		t.Fatalf("%v", got)
	}
	if r.CriticalPath[0].ID != "a" || r.CriticalPath[1].ID != "b" || r.CriticalPath[2].ID != "c" || r.CriticalPath[3].ID != "d" {
		t.Fatalf("value descending, then id: %v", r.CriticalPath)
	}
}

// Past maxIssues the centrality scores are skipped, the rest still runs, and the report says so.
func TestVeryLargeTrackerDegradesWithANote(t *testing.T) {
	issues := make([]graph.Issue, 50_001)
	for i := range issues {
		issues[i] = graph.Issue{ID: fmt.Sprintf("i-%06d", i), Title: "t", Status: graph.StatusOpen, Priority: 2}
		if i > 0 && i%3 != 0 {
			issues[i].DependsOn = []graph.Dependency{dep(fmt.Sprintf("i-%06d", i-1))}
		}
	}
	r := analyze(t, issues)
	if r.State != core.Degraded || !strings.Contains(r.Reason, "50000") || len(r.Bottlenecks) != 0 || len(r.Influencers) != 0 {
		t.Fatalf("%q %q %d %d", r.State, r.Reason, len(r.Bottlenecks), len(r.Influencers))
	}
	if r.TotalActionable == 0 || len(r.CriticalPath) == 0 || len(r.TopPicks) == 0 {
		t.Fatalf("the linear parts must still run: %d actionable, %d critical, %d picks", r.TotalActionable, len(r.CriticalPath), len(r.TopPicks))
	}
	if small := analyze(t, issues[:100]); small.State == core.Degraded {
		t.Fatal("a small tracker is not degraded")
	}
}

// The analysis runs on the caller's goroutine: nothing is left running, even after a cancel.
func TestNoGoroutineIsLeftBehind(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		analyze(t, load(t, "big200"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	if _, err := graph.NewEngine().Analyze(ctx, randomIssues(5, 3000, false, false)); err == nil {
		t.Fatal("an expired context must end the analysis")
	}
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before {
		t.Fatalf("goroutines %d before, %d after", before, after)
	}
}

func BenchmarkAnalyze20k(b *testing.B) {
	rng := rand.New(rand.NewSource(1))
	issues := make([]graph.Issue, 20_000)
	for i := range issues {
		issues[i] = graph.Issue{ID: fmt.Sprintf("b-%05d", i), Title: "t", Status: graph.StatusOpen, Priority: rng.Intn(5)}
		if i > 0 && rng.Intn(4) != 0 {
			issues[i].DependsOn = append(issues[i].DependsOn, dep(fmt.Sprintf("b-%05d", rng.Intn(i))))
			if rng.Intn(3) == 0 {
				issues[i].DependsOn = append(issues[i].DependsOn, dep(fmt.Sprintf("b-%05d", rng.Intn(i))))
			}
		}
		if rng.Intn(5) == 0 {
			issues[i].Status = graph.StatusClosed
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := graph.NewEngine().Analyze(context.Background(), issues); err != nil {
			b.Fatal(err)
		}
	}
}

// A pinned issue is a standing note: as in the task list and bd ready, it holds nothing and is never held. It is not
// closed either, so it does not open an any-children gate.
func TestAPinnedIssueNeitherHoldsNorIsHeld(t *testing.T) {
	const pinned = graph.Status("pinned")
	r := analyze(t, []graph.Issue{
		is("pin", pinned), is("waits", graph.StatusOpen, dep("pin")),
		is("blocker", graph.StatusOpen), is("heldpin", pinned, dep("blocker")), is("childofpin", graph.StatusOpen, child("heldpin")),
	})
	if r.TotalActionable != 3 || r.TotalBlocked != 0 || len(r.Blockers) != 0 {
		t.Errorf("actionable %d, blocked %d, blockers %+v; want waits, blocker and childofpin ready", r.TotalActionable, r.TotalBlocked, r.Blockers)
	}
	gate := graph.Dependency{ID: "epic", Type: graph.DepWaitsFor, Gate: core.GateAnyChildren}
	r = analyze(t, []graph.Issue{is("epic", graph.StatusClosed), is("note", pinned, child("epic")), is("work", graph.StatusOpen, child("epic")), is("waiter", graph.StatusOpen, gate)})
	if r.TotalActionable != 1 || r.TotalBlocked != 1 {
		t.Errorf("a pinned child is not a finished one: actionable %d, blocked %d", r.TotalActionable, r.TotalBlocked)
	}
}
