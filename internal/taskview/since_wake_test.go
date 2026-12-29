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

// A large view digests its rows on several cores; the result must equal the one-by-one digests.
func TestStateParallelMatchesSerial(t *testing.T) {
	s := scaleSnapshot(3 * parallelRows)
	v := Build(s, s.ReadAt)
	got := v.State()
	for i, r := range v.rows {
		if want := v.rowDigest(i); got.hashes[r.ID] != want {
			t.Fatalf("row %s: parallel %q, serial %q", r.ID, got.hashes[r.ID], want)
		}
	}
	if len(got.hashes) != len(v.rows) {
		t.Fatalf("%d digests for %d rows", len(got.hashes), len(v.rows))
	}
}

func TestIssueHashesMatchesIssueHash(t *testing.T) {
	s := scaleSnapshot(3 * parallelRows)
	for i, h := range IssueHashes(s.Issues) {
		if want := IssueHash(s.Issues[i]); h != want {
			t.Fatalf("issue %d: %q != %q", i, h, want)
		}
	}
}

func BenchmarkScale20kIssueHashes(b *testing.B) {
	s := scaleSnapshot(20000)
	b.ReportAllocs()
	for b.Loop() {
		IssueHashes(s.Issues)
	}
}
