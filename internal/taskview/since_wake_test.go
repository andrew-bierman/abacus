package taskview

import (
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A closed parent's deferral still holds its children back, so its end is a change the clock alone makes.
func TestNextWakeCountsTheDeferralOfAClosedParent(t *testing.T) {
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	until := now.Add(time.Hour)
	snap := core.TaskSnapshot{Issues: []core.TaskIssue{
		{ID: "t-1", Title: "Parent", Status: "closed", DeferUntil: until},
		{ID: "t-2", Title: "Child", Status: "open", Deps: []core.TaskDep{{DependsOn: "t-1", Type: "parent-child"}}},
	}}
	if got := Build(snap, now).NextWake(); !got.Equal(until) {
		t.Fatalf("next wake %v, want %v", got, until)
	}
	snap.Issues = snap.Issues[:1]
	if got := Build(snap, now).NextWake(); !got.IsZero() {
		t.Fatalf("a closed task nothing hangs under wakes at %v", got)
	}
}
