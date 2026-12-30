package taskview

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"slices"
	"strings"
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

func refRowStateFingerprint(s RowState) string {
	lines := make([]string, 0, len(s.hashes)+1)
	lines = append(lines, "tracker\x00"+s.ident)
	for id, h := range s.hashes {
		lines = append(lines, id+"\x00"+h)
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:16])
}

func TestRowStateFingerprintMatchesReference(t *testing.T) {
	cases := []RowState{
		{ident: "abc123", hashes: map[string]string{}},
		{ident: "abc123", hashes: map[string]string{"a-1": "h1", "z-9": "h2"}},
		{ident: "mmm", hashes: map[string]string{"tracker": "aaa", "a-1": "h1", "zzz": "h2"}},
		{ident: "mmm", hashes: map[string]string{"tracker": "zzz", "a-1": "h1"}},
		{ident: "abc123", hashes: map[string]string{"a": "z", "a\x00a": "x", "tracker": "b"}},
	}
	for i, s := range cases {
		if got, want := s.Fingerprint(), refRowStateFingerprint(s); got != want {
			t.Errorf("case %d: Fingerprint() = %q, want %q", i, got, want)
		}
	}
}

func TestCmpNullPairMatchesStringCompare(t *testing.T) {
	pairs := [][4]string{
		{"blocks", "a-1", "blocks", "a-2"},
		{"a", "z", "a\x00a", "x"},
		{"ab", "c", "a", "bc"},
		{"", "x", "a", ""},
		{"parent-child", "t-1", "blocks", "t-9"},
	}
	for _, p := range pairs {
		got := cmpNullPair(p[0], p[1], p[2], p[3])
		want := strings.Compare(p[0]+"\x00"+p[1], p[2]+"\x00"+p[3])
		if (got < 0) != (want < 0) || (got > 0) != (want > 0) || (got == 0) != (want == 0) {
			t.Errorf("cmpNullPair(%q,%q,%q,%q) = %d, want %d", p[0], p[1], p[2], p[3], got, want)
		}
	}
}

func TestTaskIssueEqualMatchesAllFields(t *testing.T) {
	base := issue("a-1", nil)
	if !taskIssueEqual(&base, &base) {
		t.Fatal("identical issue must compare equal")
	}
	// Different timezone location for the same instant must conservatively return false so IssueHash decides.
	otherTZ := base
	otherTZ.UpdatedAt = base.UpdatedAt.In(time.FixedZone("UTC+2", 2*3600))
	if taskIssueEqual(&base, &otherTZ) {
		t.Error("different time.Location should return false in taskIssueEqual")
	}
	// Nil vs empty slice differs in json.Marshal ("null" vs "[]").
	nilLbl := base
	nilLbl.Labels = nil
	emptyLbl := base
	emptyLbl.Labels = []string{}
	if taskIssueEqual(&nilLbl, &emptyLbl) {
		t.Error("nil vs empty Labels must not compare equal")
	}

	mut := map[string]func(*core.TaskIssue){
		"ID":               func(i *core.TaskIssue) { i.ID = "a-2" },
		"Title":            func(i *core.TaskIssue) { i.Title = "u" },
		"Description":      func(i *core.TaskIssue) { i.Description = "d" },
		"Design":           func(i *core.TaskIssue) { i.Design = "d" },
		"Notes":            func(i *core.TaskIssue) { i.Notes = "n" },
		"Acceptance":       func(i *core.TaskIssue) { i.Acceptance = "a" },
		"Status":           func(i *core.TaskIssue) { i.Status = "closed" },
		"Priority":         func(i *core.TaskIssue) { i.Priority = 0 },
		"Type":             func(i *core.TaskIssue) { i.Type = "bug" },
		"Assignee":         func(i *core.TaskIssue) { i.Assignee = "mei" },
		"Labels":           func(i *core.TaskIssue) { i.Labels = append(slices.Clone(i.Labels), "c") },
		"CreatedAt":        func(i *core.TaskIssue) { i.CreatedAt = i.UpdatedAt },
		"UpdatedAt":        func(i *core.TaskIssue) { i.UpdatedAt = i.UpdatedAt.Add(time.Second) },
		"ClosedAt":         func(i *core.TaskIssue) { i.ClosedAt = i.UpdatedAt },
		"DeferUntil":       func(i *core.TaskIssue) { i.DeferUntil = i.UpdatedAt },
		"CloseReason":      func(i *core.TaskIssue) { i.CloseReason = "done" },
		"Deps":             func(i *core.TaskIssue) { i.Deps = i.Deps[:1] },
		"Comments":         func(i *core.TaskIssue) { i.Comments = []core.TaskComment{{Author: "ada", Text: "hi"}} },
		"Workspace":        func(i *core.TaskIssue) { i.Workspace = "other" },
		"ReportedDeps":     func(i *core.TaskIssue) { i.ReportedDeps = 9 },
		"ReportedComments": func(i *core.TaskIssue) { i.ReportedComments = 9 },
		"HasReportedDeps":  func(i *core.TaskIssue) { i.HasReportedDeps = true },
		"HasDescription":   func(i *core.TaskIssue) { i.HasDescription = true },
		"CommentCount":     func(i *core.TaskIssue) { i.CommentCount = 3 },
	}
	rt := reflect.TypeOf(core.TaskIssue{})
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i).Name
		m, ok := mut[f]
		if !ok {
			t.Errorf("field %s of TaskIssue missing from taskIssueEqual test", f)
			continue
		}
		changed := issue("a-1", m)
		if taskIssueEqual(&base, &changed) {
			t.Errorf("mutating %s kept taskIssueEqual true", f)
		}
	}
}

func TestKeepUnreadLargeProjectSetAndNoOp(t *testing.T) {
	prev := RowState{
		ident: "id",
		hashes: map[string]string{
			"p1:a": "h1", "p2:b": "h2", "p3:c": "h3", "p4:d": "h4", "p5:e": "h5",
		},
	}
	cur := RowState{ident: "id", hashes: map[string]string{"p1:a": "h1-new"}}
	out, kept := cur.KeepUnread(prev, []string{"p2", "p3", "p4"})
	if kept != 3 || len(out.hashes) != 4 || out.hashes["p1:a"] != "h1-new" || out.hashes["p4:d"] != "h4" || out.hashes["p5:e"] != "" {
		t.Fatalf("KeepUnread = (%+v, %d)", out.hashes, kept)
	}
	// No-op carries zero tasks without mutating or failing.
	same, k0 := cur.KeepUnread(prev, []string{"p9", "p10", "p11"})
	if k0 != 0 || len(same.hashes) != 1 {
		t.Fatalf("no-op KeepUnread = (%+v, %d)", same.hashes, k0)
	}
	// Empty receiver map must not panic when carrying unread tasks.
	empty := RowState{ident: "id"}
	carried, k1 := empty.KeepUnread(prev, []string{"p2", "p3", "p4"})
	if k1 != 3 || len(carried.hashes) != 3 {
		t.Fatalf("nil-hashes KeepUnread = (%+v, %d)", carried.hashes, k1)
	}
}

func BenchmarkScale20kStateFingerprint(b *testing.B) {
	h := make(map[string]string, 20000)
	for i := range 20000 {
		h[fmt.Sprintf("ws%02d:ac-%05d", i%20, i)] = "0123456789abcdef0123456789ab"
	}
	st := RowState{ident: "tracker01", hashes: h}
	b.ReportAllocs()
	for b.Loop() {
		if len(st.Fingerprint()) != 32 {
			b.Fatal("bad fingerprint")
		}
	}
}

func BenchmarkScale20kDiffUnchanged(b *testing.B) {
	s := scaleSnapshot(20000)
	b.ReportAllocs()
	for b.Loop() {
		if !Diff(s, s).Empty() {
			b.Fatal("expected empty diff")
		}
	}
}
