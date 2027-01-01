package serve_test

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
)

// A project that cannot be read has not lost its tasks: tasks.since does not call them removed, and when the project
// can be read again, which moves no fingerprint, the client is told.
func TestAProjectThatCannotBeReadIsNotReportedAsDeleted(t *testing.T) {
	f := newFixture(t)
	var fp atomic.Value
	fp.Store("1")
	f.cfg.Build = func() *core.Registry {
		return core.NewRegistry(lambe.NewDemo(), f.leases, allProjects{noFPTasks{f.tasks}, &fp}, f.board, fixedAgents{demo.NewAgents()})
	}
	merged := func(title string, unread ...string) {
		f.tasks.mutate(func(s *core.TaskSnapshot) {
			s.Root, s.Unread, s.Issues = "all workspaces", unread, nil
			for _, id := range []string{"a:t-1", "b:t-1", "b:t-2"} {
				if p, _, _ := core.SplitQualifiedID(id); !slices.Contains(unread, p) {
					s.Issues = append(s.Issues, core.TaskIssue{ID: id, Title: title, Status: "open"})
				}
			}
		})
	}
	merged("one")
	c := startClient(t, f.cfg)
	c.init()
	subscribe(t, c, "tasks")
	base := since(t, c, "")

	merged("two", "b") // a changed, and b fails in the read that follows
	fp.Store("2")
	wantNote(t, c, "tasks.changed", "tasks")
	d := since(t, c, base.Fingerprint)
	if d.Kind != core.SinceDelta || len(d.Removed) != 0 || !slices.Equal(rowIDs(d.Rows), []string{"a:t-1"}) || d.Total != 3 {
		t.Fatalf("while b cannot be read: %+v", d)
	}
	noNote(t, c, 100*time.Millisecond) // still unreadable: nothing to say

	merged("two") // b is back, and no fingerprint moved
	wantNote(t, c, "tasks.changed", "tasks")
	d = since(t, c, d.Fingerprint)
	if len(d.Removed) != 0 || !slices.Equal(rowIDs(d.Rows), []string{"b:t-1", "b:t-2"}) || d.Total != 3 {
		t.Fatalf("after b came back: %+v", d)
	}
	noNote(t, c, 100*time.Millisecond)

	f.tasks.mutate(func(s *core.TaskSnapshot) { // a project that is really gone is removed
		s.Root, s.Issues = "all workspaces", []core.TaskIssue{{ID: "a:t-1", Title: "two", Status: "open"}}
	})
	fp.Store("3") // the list of projects is part of their fingerprint
	if d = since(t, c, d.Fingerprint); !slices.Equal(d.Removed, []string{"b:t-1", "b:t-2"}) || d.Total != 1 {
		t.Fatalf("b removed: %+v", d)
	}
}

// A full answer replaces everything the client has, so its total counts the rows it carries and nothing kept from before.
func TestAFullAnswerDoesNotCountTasksItLeavesOut(t *testing.T) {
	c, f := readyClient(t)
	f.tasks.setFP("", core.ErrNoFingerprint)
	set := func(unread []string, ids ...string) {
		f.tasks.mutate(func(s *core.TaskSnapshot) {
			s.Root, s.Unread, s.Issues = "all workspaces", unread, nil
			for _, id := range ids {
				s.Issues = append(s.Issues, core.TaskIssue{ID: id, Title: "x", Status: "open"})
			}
		})
	}
	set(nil, "a:t-1", "b:t-1")
	base := since(t, c, "")
	set([]string{"b"}, "a:t-1", "a:t-1") // an id twice cannot be compared by id
	if d := since(t, c, base.Fingerprint); d.Kind != core.SinceFull || d.Total != len(d.Rows) {
		t.Fatalf("%s: total %d with %d rows", d.Kind, d.Total, len(d.Rows))
	}
}

// A setup step the client applies is recorded as the client's write, like every other.
func TestSetupWritesSayWhichFrontEndAsked(t *testing.T) {
	f := newFixture(t)
	f.withActorGuide()
	c := startClient(t, f.cfg)
	c.init()
	apply(t, c, plan(t, c, "plan.setup", map[string]any{"step": "actor"}).PlanID)
	f.audit.mu.Lock()
	defer f.audit.mu.Unlock()
	if len(f.audit.entries) < 2 {
		t.Fatalf("%d audit entries", len(f.audit.entries))
	}
	for _, e := range f.audit.entries {
		if e.Via != core.ViaServe {
			t.Errorf("%s %s: via %q", e.Domain, strings.Join(e.Argv, " "), e.Via)
		}
	}
}
