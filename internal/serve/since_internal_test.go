package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// editable is a bigTracker whose cheap fingerprint moves with every edit.
type editable struct {
	bigTracker
	rev int
}

func (t *editable) Fingerprint(context.Context) (string, error) {
	return fmt.Sprint("rev ", t.rev), nil
}

func (t *editable) edit(i int, title string) {
	t.snap.Issues = slices.Clone(t.snap.Issues) // what was read before is not changed under its reader
	t.snap.Issues[i].Title = title
	t.rev++
}

// sinceOver is a tracker of n tasks and tasks.since asked of an engine over it.
func sinceOver(t testing.TB, n int) (*editable, func(fp string) core.TasksSince) {
	t.Helper()
	tr := &editable{bigTracker: bigTracker{Fake: &modtest.Fake{IDStr: "big", Det: core.Detection{State: core.Ready}}}}
	for i := range n {
		tr.snap.Issues = append(tr.snap.Issues, core.TaskIssue{ID: fmt.Sprintf("t-%d", i), Title: "a task with a title", Status: "open"})
	}
	e := engineOver(t, tr, quiet)
	return tr, func(fp string) core.TasksSince {
		t.Helper()
		return must(t, e.tasksSince, `{"fingerprint":`+string(quoted(fp))+`}`).(core.TasksSince)
	}
}

func quoted(s string) []byte { b, _ := json.Marshal(s); return b }

func sinceBounds(t *testing.T, tasks, rows int) {
	t.Helper()
	oldT, oldR := maxSinceTasks, maxSinceRows
	maxSinceTasks, maxSinceRows = tasks, rows
	t.Cleanup(func() { maxSinceTasks, maxSinceRows = oldT, oldR })
}

func wantSince(t *testing.T, what string, got core.TasksSince, kind core.SinceKind, rows int) {
	t.Helper()
	if got.Kind != kind || len(got.Rows) != rows {
		t.Fatalf("%s: %s with %d rows, want %s with %d", what, got.Kind, len(got.Rows), kind, rows)
	}
}

// Exactly at the bound a state is kept; one task more and a change is "full", though what the tracker's own
// fingerprint says is unchanged still costs no read.
func TestTasksSinceBound(t *testing.T) {
	sinceBounds(t, 20, 100)
	tr, ask := sinceOver(t, 20)
	base := ask("")
	tr.edit(3, "edited")
	wantSince(t, "at the bound", ask(base.Fingerprint), core.SinceDelta, 1)

	tr, ask = sinceOver(t, 21)
	base = ask("")
	wantSince(t, "baseline", base, core.SinceFull, 21)
	reads := tr.n
	same := ask(base.Fingerprint)
	wantSince(t, "unchanged", same, core.SinceDelta, 0)
	if same.Total != 21 || same.Fingerprint != base.Fingerprint || tr.n != reads {
		t.Fatalf("unchanged: total %d, %d reads", same.Total, tr.n-reads)
	}
	tr.edit(3, "edited")
	wantSince(t, "changed", ask(base.Fingerprint), core.SinceFull, 21)
	tr.snap.Issues = tr.snap.Issues[:5] // within the bound again: the token names a state whose digests were never kept
	tr.rev++
	wantSince(t, "shrunk", ask(base.Fingerprint), core.SinceFull, 5)
}

// The digests of all the states together are bounded: the oldest are let go first, never the newest, and a state that
// the tracker comes back to is whole again.
func TestTasksSinceLetsTheOldestDigestsGo(t *testing.T) {
	sinceBounds(t, 10, 25) // room for two states of ten tasks
	tr, ask := sinceOver(t, 10)
	a := ask("").Fingerprint
	tr.edit(0, "b")
	b := ask(a).Fingerprint
	tr.edit(1, "c")
	c := ask(b).Fingerprint // lets a go
	tr.edit(2, "d")
	wantSince(t, "the newest", ask(c), core.SinceDelta, 1) // lets b go
	wantSince(t, "one before", ask(c), core.SinceDelta, 1)
	wantSince(t, "the oldest", ask(a), core.SinceFull, 10)

	for i := range 3 {
		tr.edit(i, "a task with a title")
	}
	if back := ask(""); back.Fingerprint != a {
		t.Fatal("the same state has another token")
	}
	tr.edit(5, "e")
	wantSince(t, "a state come back to", ask(a), core.SinceDelta, 1)

	sinceBounds(t, 10, 5) // not even one fits: the newest is kept all the same
	tr, ask = sinceOver(t, 10)
	a = ask("").Fingerprint
	tr.edit(0, "b")
	wantSince(t, "over the budget alone", ask(a), core.SinceDelta, 1)
}
