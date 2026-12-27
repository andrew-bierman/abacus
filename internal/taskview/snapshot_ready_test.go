package taskview

import (
	"fmt"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The rules here are bd 1.3.4's: `bd ready` and `bd blocked` were run in a throwaway tracker holding a child and a
// grandchild of a deferred epic, a child of a closed deferred one, a task that waits on a pinned one, a task with two
// parents, a gate and a molecule. The other types and the pinned parent are read from its source.

func deferredUntil(i core.TaskIssue, at time.Time) core.TaskIssue { i.DeferUntil = at; return i }

func typed(i core.TaskIssue, kind string) core.TaskIssue { i.Type = kind; return i }

func wantState(t *testing.T, v *View, id string, blocked, ready bool) {
	t.Helper()
	if r := getRow(t, v, id); r.Blocked != blocked || r.Ready != ready {
		t.Errorf("%s: blocked %v ready %v, want %v %v (%+v)", id, r.Blocked, r.Ready, blocked, ready, r)
	}
}

// A deferral reaches the direct children of the deferred task and no further, whatever the parent's status.
func TestAChildOfADeferredParentIsNotReady(t *testing.T) {
	later := fixedNow.Add(time.Hour)
	issues := []core.TaskIssue{
		deferredUntil(iss("epic", "deferred", 1), later), iss("child", "open", 1, parent("epic")), iss("grandchild", "open", 1, parent("child")),
		deferredUntil(iss("done", "closed", 1), later), iss("child of done", "open", 1, parent("done")),
		deferredUntil(iss("past", "open", 1), fixedNow.Add(-time.Hour)), iss("child of past", "open", 1, parent("past")),
	}
	v := view(issues...)
	wantState(t, v, "child", false, false)
	wantState(t, v, "grandchild", false, true)
	wantState(t, v, "child of done", false, false)
	wantState(t, v, "child of past", false, true)
	wantState(t, Build(core.TaskSnapshot{Issues: issues}, later), "child", false, true) // the deferral ended
}

// A pinned task is a standing note, not work to finish: it holds nothing, and nothing holds it.
func TestAPinnedTaskNeitherHoldsNorIsHeld(t *testing.T) {
	v := view(
		iss("pin", "pinned", 1), iss("waits on pin", "open", 1, blk("pin")),
		iss("open", "open", 1), iss("held pin", "pinned", 1, blk("open")), iss("child of held pin", "open", 1, parent("held pin")),
	)
	wantState(t, v, "waits on pin", false, true)
	wantState(t, v, "held pin", false, false)
	wantState(t, v, "child of held pin", false, true)
	if r := getRow(t, v, "waits on pin"); r.BlockedBy != 0 {
		t.Errorf("counted as held by %d", r.BlockedBy)
	}
}

// A task can have two parents, and the order of an export is not stable: a hold on either reaches it.
func TestAHoldIsInheritedFromEveryParent(t *testing.T) {
	for _, deps := range [][]core.TaskDep{{parent("free"), parent("held")}, {parent("held"), parent("free")}} {
		v := view(iss("blocker", "open", 1), iss("free", "open", 1), iss("held", "open", 1, blk("blocker")),
			iss("child", "open", 1, deps...), iss("grandchild", "open", 1, parent("child")))
		wantState(t, v, "child", true, false)
		wantState(t, v, "grandchild", true, false)
		if r := getRow(t, v, "child"); r.HeldBy != "held" || r.Parent != deps[0].DependsOn {
			t.Errorf("held by %q, parent %q", r.HeldBy, r.Parent)
		}
	}
}

// Parent links that double at every level, and close into a loop, are still walked once each.
func TestTwoParentsAtEveryLevelDoNotMultiplyTheWalk(t *testing.T) {
	var issues []core.TaskIssue
	const levels = 40
	for i := 0; i < levels; i++ {
		up := (i + 1) % levels
		for _, side := range []string{"a", "b"} {
			issues = append(issues, iss(fmt.Sprintf("%s%d", side, i), "open", 1, parent(fmt.Sprintf("a%d", up)), parent(fmt.Sprintf("b%d", up))))
		}
	}
	wantState(t, view(issues...), "a0", false, true)
}

// These types are bd's own bookkeeping, not work to pick up: bd ready never lists them.
func TestBookkeepingTypesAreNeverReady(t *testing.T) {
	for kind, ready := range map[string]bool{"gate": false, "molecule": false, "merge-request": false, "rig": false,
		"agent": false, "role": false, "message": false, "epic": true, "task": true, "": true} {
		v := view(typed(iss("x", "open", 1), kind))
		if r := getRow(t, v, "x"); r.Ready != ready || r.Blocked {
			t.Errorf("type %q: %+v, want ready %v", kind, r, ready)
		}
	}
}
