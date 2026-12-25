package serve_test

import (
	"fmt"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

func manyTasks(n int) func(*core.TaskSnapshot) {
	return func(s *core.TaskSnapshot) {
		for i := range n {
			s.Issues = append(s.Issues, core.TaskIssue{ID: fmt.Sprintf("big-%d", i), Title: "x", Status: "open"})
		}
	}
}

// The reads of one screen arrive together and are served one at a time. One read that began after they all arrived is
// as fresh as one each.
func TestReadsThatWaitedTogetherShareOneRead(t *testing.T) {
	c, f := readyClient(t)
	c.call("tasks.list", nil) // the tools' first detection drops what was kept before it: let it pass
	reads, started, release := countSnapshots(f, true)
	ids := []string{c.send("tasks.list", nil)}
	<-started
	f.tasks.mutate(func(s *core.TaskSnapshot) { s.Issues = s.Issues[:7] }) // the held read is let go after this, but it began before
	for _, m := range []string{"tasks.list", "tasks.board", "tasks.tree", "tasks.list"} {
		ids = append(ids, c.send(m, nil))
	}
	if m := c.call("version", nil); m.Error != nil { // the lines before this one have been received
		t.Fatal(m.Error)
	}
	close(release)
	for _, id := range ids {
		if m := c.await(id); m.Error != nil {
			t.Fatal(m.Error)
		}
	}
	if n := reads.Load(); n != 2 {
		t.Errorf("%d tracker reads, want 2: the one in flight, and one for the four that waited", n)
	}
	if list(t, c, nil); reads.Load() != 3 { // a request that arrives later is not given that read
		t.Errorf("%d tracker reads after a later request, want 3", reads.Load())
	}
}

// A tracker too big to compare by task is still "unchanged" when its own fingerprint says so: without that every
// poll of the biggest trackers is the whole list again.
func TestTasksSinceOverTheCapIsUnchangedByTheCheapFingerprint(t *testing.T) {
	c, f := readyClient(t)
	f.tasks.setFP("a", nil)
	f.tasks.mutate(manyTasks(5000))
	base := since(t, c, "")
	if base.Kind != core.SinceFull || len(base.Rows) != base.Total || base.Total <= 5000 {
		t.Fatalf("baseline: %s, %d rows of %d", base.Kind, len(base.Rows), base.Total)
	}
	reads, _, _ := countSnapshots(f, false)
	same := since(t, c, base.Fingerprint)
	if same.Kind != core.SinceDelta || len(same.Rows)+len(same.Removed) != 0 || same.Fingerprint != base.Fingerprint || same.Total != base.Total || reads.Load() != 0 {
		t.Fatalf("unchanged: %s, %d rows, total %d, %d reads", same.Kind, len(same.Rows), same.Total, reads.Load())
	}
	f.tasks.setFP("b", nil)
	if got := since(t, c, base.Fingerprint); got.Kind != core.SinceFull || len(got.Rows) != got.Total {
		t.Fatalf("changed: %s, %d rows of %d", got.Kind, len(got.Rows), got.Total)
	}
	f.tasks.mutate(nil) // back under the cap: the token names a state whose rows were not kept, so nothing can be compared with it
	f.tasks.setFP("c", nil)
	if got := since(t, c, base.Fingerprint); got.Kind != core.SinceFull || len(got.Rows) != got.Total {
		t.Fatalf("shrunk: %s, %d rows of %d", got.Kind, len(got.Rows), got.Total)
	}
}

// With every project shown together an unchanged tasks.since costs the projects' fingerprints and no read, unless one
// of them could not be read: that one can come back with no fingerprint moving.
func TestTasksSinceOfAllProjectsUsesTheirFingerprint(t *testing.T) {
	f := newFixture(t)
	var fp atomic.Value
	fp.Store("1")
	f.cfg.Build = func() *core.Registry {
		return core.NewRegistry(lambe.NewDemo(), f.leases, allProjects{noFPTasks{f.tasks}, &fp}, f.board)
	}
	merged := func(unread ...string) {
		f.tasks.mutate(func(s *core.TaskSnapshot) {
			s.Root, s.Unread, s.Issues = "all workspaces", unread, nil
			for _, id := range []string{"a:t-1", "b:t-1"} {
				if p, _, _ := core.SplitQualifiedID(id); !slices.Contains(unread, p) {
					s.Issues = append(s.Issues, core.TaskIssue{ID: id, Title: "x", Status: "open"})
				}
			}
		})
	}
	merged("b")
	c := startClient(t, f.cfg)
	c.init()
	base := since(t, c, "")
	merged()
	d := since(t, c, base.Fingerprint)
	if !slices.Equal(rowIDs(d.Rows), []string{"b:t-1"}) {
		t.Fatalf("b came back with no fingerprint moving: %+v", d)
	}
	reads, _, _ := countSnapshots(f, false)
	if same := since(t, c, d.Fingerprint); same.Kind != core.SinceDelta || len(same.Rows) != 0 || reads.Load() != 0 {
		t.Fatalf("unchanged: %+v, %d reads", same, reads.Load())
	}
	fp.Store("2")
	if since(t, c, d.Fingerprint); reads.Load() != 1 {
		t.Fatalf("a project changed: %d reads", reads.Load())
	}
}

// A state the tracker came back to was handed out again just now, so it is not the next to be forgotten.
func TestTasksSinceKeepsTheStateHandedOutLast(t *testing.T) {
	c, f := readyClient(t)
	title := func(s string) {
		f.tasks.mutate(func(snap *core.TaskSnapshot) { snap.Issues[0].Title = s })
	}
	title("A")
	a := since(t, c, "")
	for i := range 7 {
		title(fmt.Sprint(i))
		since(t, c, "")
	}
	title("A")
	if again := since(t, c, ""); again.Fingerprint != a.Fingerprint {
		t.Fatal("the same state has another token")
	}
	title("next")
	since(t, c, "") // another window's
	if got := since(t, c, a.Fingerprint); got.Kind != core.SinceDelta || len(got.Rows) != 1 {
		t.Fatalf("%s, %d rows", got.Kind, len(got.Rows))
	}
}

// The notice about a tracker too big to compare is "full" whatever a read says, so the watcher does not read it; once a
// client's read shows it is small again, changes are named again.
func TestTheWatcherDoesNotReadATrackerItCannotCompare(t *testing.T) {
	c, f := readyClient(t)
	f.tasks.setFP("0", nil)
	f.tasks.mutate(manyTasks(5000))
	list(t, c, map[string]any{"limit": 1})
	reads, _, _ := countSnapshots(f, false)
	subscribe(t, c, "tasks")
	for i := 1; i <= 3; i++ {
		f.tasks.setFP(fmt.Sprint(i), nil)
		if n := wantNote(t, c, "tasks.changed", "tasks"); n.Kind != "full" || n.Fingerprint != fmt.Sprint(i) {
			t.Fatalf("%+v", n)
		}
	}
	if n := reads.Load(); n != 0 {
		t.Errorf("%d whole reads for three notices that say only \"full\"", n)
	}
	f.tasks.mutate(nil)
	list(t, c, map[string]any{"limit": 1})
	f.tasks.setFP("small", nil)
	wantNote(t, c, "tasks.changed", "tasks") // the baseline to compare with is read here
	time.Sleep(20 * time.Millisecond)
	f.tasks.mutate(closeIssue("ac-15"))
	f.tasks.setFP("closed", nil)
	if n := wantNote(t, c, "tasks.changed", "tasks"); !slices.Equal(n.ChangedIDs, []string{"ac-01", "ac-15", "ac-16"}) {
		t.Fatalf("%+v", n)
	}
}

// A watcher ends with its subscription, whatever it was doing.
func TestSubscribingAgainAndAgainLeavesNothingRunning(t *testing.T) {
	c, f := readyClient(t)
	f.tasks.setFP("a", nil)
	all := map[string]any{"topics": []string{"tasks", "workspace", "agents"}}
	round := func() {
		c.call("subscribe", all)
		c.call("unsubscribe", all)
	}
	round()
	time.Sleep(50 * time.Millisecond)
	before := runtime.NumGoroutine()
	for range 50 {
		round()
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before+5 {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
