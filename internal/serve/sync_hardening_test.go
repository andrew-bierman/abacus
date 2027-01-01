package serve_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
)

func closeIssue(id string) func(*core.TaskSnapshot) {
	return func(s *core.TaskSnapshot) {
		for i := range s.Issues {
			if s.Issues[i].ID == id {
				s.Issues[i].Status, s.Issues[i].ClosedAt = "closed", s.ReadAt
			}
		}
	}
}

// A deferral that ends makes a task ready with nothing written: the tracker's unchanged fingerprint must not hide it.
func TestTasksSinceReportsADeferralThatEnded(t *testing.T) {
	c, f := readyClient(t)
	f.tasks.setFP("a", nil)
	f.tasks.mutate(func(s *core.TaskSnapshot) {
		s.Issues = append(s.Issues, core.TaskIssue{ID: "ac-90", Title: "later", Status: "open", DeferUntil: fixedNow.Add(time.Hour)})
	})
	base := since(t, c, "")
	if d := since(t, c, base.Fingerprint); len(d.Rows) != 0 {
		t.Fatalf("before the hour is over: %+v", d.Rows)
	}
	f.advance(2 * time.Hour)
	d := since(t, c, base.Fingerprint)
	if d.Kind != core.SinceDelta || len(d.Rows) != 1 || d.Rows[0].ID != "ac-90" || !d.Rows[0].Ready {
		t.Fatalf("after it: %+v", d)
	}
	reads, _, _ := countSnapshots(f, false)
	if again := since(t, c, d.Fingerprint); len(again.Rows) != 0 || reads.Load() != 0 {
		t.Fatalf("nothing waits any more, so the shortcut holds: %d rows, %d reads", len(again.Rows), reads.Load())
	}
}

// Closing a blocker makes another task ready and moves its epic's count: a client that refetches only the listed
// ids must be told about all three.
func TestTasksChangedNamesTheTasksWhoseDerivedStateMoved(t *testing.T) {
	c, f := readyClient(t)
	f.tasks.setFP("a", nil)
	reads, _, _ := countSnapshots(f, false)
	subscribe(t, c, "tasks")
	for reads.Load() == 0 { // the baseline read
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	f.tasks.mutate(closeIssue("ac-15"))
	f.tasks.setFP("b", nil)
	n := wantNote(t, c, "tasks.changed", "tasks")
	if n.Kind != "full" && !slices.Equal(n.ChangedIDs, []string{"ac-01", "ac-15", "ac-16"}) {
		t.Fatalf("%+v", n)
	}
}

// A tracker that goes past the size the watcher compares by task, and back to exactly what it was, changed twice.
func TestCrossingTheSizeLimitAndBackIsAnnouncedBothWays(t *testing.T) {
	f := newFixture(t)
	f.cfg.Build = func() *core.Registry {
		return core.NewRegistry(lambe.NewDemo(), f.leases, noFPTasks{f.tasks}, f.board, fixedAgents{demo.NewAgents()})
	}
	c := startClient(t, f.cfg)
	c.init()
	c.call("tasks.list", nil)
	subscribe(t, c, "tasks")
	wantNote(t, c, "tasks.changed", "tasks") // the baseline
	f.tasks.mutate(func(s *core.TaskSnapshot) {
		for i := range 5001 {
			s.Issues = append(s.Issues, core.TaskIssue{ID: fmt.Sprintf("big-%d", i), Title: "x", Status: "open"})
		}
	})
	wantNote(t, c, "tasks.changed", "tasks")
	f.tasks.mutate(nil)
	wantNote(t, c, "tasks.changed", "tasks")
	noNote(t, c, 100*time.Millisecond)
}

// A tracker with no cheap fingerprint is read whole at each look; once it has one (a workspace was set up) it is not.
func TestTheWatcherReturnsToTheCheapFingerprint(t *testing.T) {
	c, f := readyClient(t)
	f.tasks.setFP("", core.ErrNoFingerprint)
	reads, _, _ := countSnapshots(f, false)
	subscribe(t, c, "tasks")
	for reads.Load() < 3 {
		time.Sleep(time.Millisecond)
	}
	f.tasks.setFP("a", nil)
	time.Sleep(150 * time.Millisecond) // settle: the switch reads once more for its baseline
	before := reads.Load()
	time.Sleep(150 * time.Millisecond)
	if n := reads.Load() - before; n != 0 {
		t.Fatalf("%d whole reads of a tracker whose fingerprint stands still", n)
	}
	f.tasks.setFP("b", nil)
	wantNote(t, c, "tasks.changed", "tasks")
}

// The all-projects watcher reads nothing itself, so what a client kept with max_age_ms must go when it says "changed".
func TestAChangeDropsTheKeptRead(t *testing.T) {
	f := newFixture(t)
	var fp atomic.Value
	fp.Store("a")
	f.cfg.Build = func() *core.Registry {
		return core.NewRegistry(lambe.NewDemo(), f.leases, allProjects{noFPTasks{f.tasks}, &fp}, f.board, fixedAgents{demo.NewAgents()})
	}
	c := startClient(t, f.cfg)
	c.init()
	total := func() int {
		var r struct {
			Total int `json:"total"`
		}
		c.call("tasks.list", map[string]any{"max_age_ms": 60000}).into(t, &r)
		return r.Total
	}
	total() // the tools' first detection drops what was kept before it: let it pass
	was := total()
	subscribe(t, c, "tasks")
	f.tasks.mutate(func(s *core.TaskSnapshot) { s.Issues = s.Issues[1:] })
	fp.Store("b")
	wantNote(t, c, "tasks.changed", "tasks")
	if now := total(); now != was-1 {
		t.Fatalf("%d tasks after the notice, want %d: the read from before the change was served", now, was-1)
	}
}

// partialTasks answers like the merge of every project: a read that is cut off part way is no error, only incomplete.
type partialTasks struct {
	*tasksMod
	hang *atomic.Bool
}

func (p partialTasks) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	s, err := p.tasksMod.Snapshot(ctx)
	if p.hang.Load() {
		<-ctx.Done()
		s.Issues = s.Issues[:1]
	}
	return s, err
}

func TestAReadCutOffPartWayIsNotKept(t *testing.T) {
	f := newFixture(t)
	var hang atomic.Bool
	f.cfg.Build = func() *core.Registry {
		return core.NewRegistry(lambe.NewDemo(), f.leases, partialTasks{f.tasks, &hang}, f.board)
	}
	c := startClient(t, f.cfg)
	c.init()
	c.call("tasks.list", nil) // the tools' first detection drops what was kept before it: let it pass
	hang.Store(true)
	c.call("tasks.list", nil, 150).wantErr(t, core.CodeTimeout)
	hang.Store(false)
	var r struct {
		Total int `json:"total"`
	}
	c.call("tasks.list", map[string]any{"max_age_ms": 60000}).into(t, &r)
	if r.Total < 2 {
		t.Fatalf("%d tasks: the part that was read before the timeout was served as the whole", r.Total)
	}
}

// A request whose one bad member is of the wrong type is answered under its id, or its caller waits for ever.
func TestAWronglyTypedMemberIsAnsweredUnderTheRequestsID(t *testing.T) {
	c, _ := readyClient(t)
	for i, member := range []string{`"method":"version","deadline_ms":1.5`, `"method":"version","deadline_ms":"5"`, `"method":"version","deadline_ms":9223372036854775808`, `"method":7`} {
		key := c.expect(fmt.Sprint(700 + i))
		c.raw(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,%s}`, key, member))
		c.await(key).wantErr(t, core.CodeUsage)
	}
}

func TestAnUnknownMethodBeforeInitializeIsNotInitialized(t *testing.T) {
	c := startClient(t, newFixture(t).cfg)
	if e := c.call("no.such", nil).wantErr(t, core.CodeRefused); e.Code != -32002 {
		t.Errorf("%+v", e)
	}
}

// One subscribe that waits for a slow detection holds up no other.
func TestUnsubscribeDoesNotWaitForAnotherSubscribe(t *testing.T) {
	c, b := blockedDetectClient(t)
	id := c.send("subscribe", map[string]any{"topics": []string{"tasks"}})
	<-b.entered
	start := time.Now()
	if m := c.call("unsubscribe", map[string]any{"topics": []string{"agents"}}); m.Error != nil {
		t.Fatal(m.Error)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("answered after %v", d)
	}
	c.await(id)
}

// null is not a way to skip the digest check.
func TestANullExpectedDigestIsRefused(t *testing.T) {
	c, f := readyClient(t)
	p := plan(t, c, "plan.task.priority", map[string]any{"id": "ac-12", "priority": 3})
	c.call("apply", map[string]any{"plan_id": p.PlanID, "expected_digest": json.RawMessage("null")}).wantErr(t, core.CodeUsage)
	if f.tasks.runs() != 0 {
		t.Error("it wrote")
	}
	apply(t, c, p.PlanID, p.PlanDigest) // the plan is still held
}

// A batch the audit log stops before anything is sent fails like a single write does, and its plan is not "applied".
func TestABatchTheAuditLogStopsIsAuditFailed(t *testing.T) {
	c, f := readyClient(t)
	p := plan(t, c, "plan.tasks.bulk", map[string]any{"ids": []string{"ac-12", "ac-15"}, "op": "priority", "value": "4"})
	f.audit.mu.Lock()
	f.audit.err = fmt.Errorf("disk full")
	f.audit.mu.Unlock()
	c.call("apply", map[string]any{"plan_id": p.PlanID}).wantErr(t, core.CodeAuditFailed)
	c.call("apply", map[string]any{"plan_id": p.PlanID}).wantErr(t, core.CodeChanged)
	if f.tasks.runs() != 0 {
		t.Error("it wrote")
	}
}
