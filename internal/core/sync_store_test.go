package core

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type keptSrc struct{ fp string }

func (s keptSrc) Fingerprint(context.Context) (string, error) { return s.fp, nil }
func (s keptSrc) Snapshot(context.Context) (TaskSnapshot, error) {
	return TaskSnapshot{}, errors.New("bd export exited 1")
}

func snapNamed(name, title string) TaskSnapshot {
	return TaskSnapshot{Tracker: name, Issues: []TaskIssue{{ID: "t-1", Title: title, Description: "text", Status: "open"}}}
}

// A tracker that has a fingerprint and still cannot be read (a version mismatch, a lock) is a failed one too: it is
// started last at the next read, like one without a fingerprint.
func TestReadOrderStartsAFailedTrackerWithAFingerprintLast(t *testing.T) {
	now := time.Now()
	for name, store := range map[string]SnapshotStore{
		"memory":  &MemorySnapshotStore{},
		"disk":    DiskSnapshotStore{Dir: t.TempDir(), Version: "t"},
		"layered": NewLayeredStore(&MemorySnapshotStore{}, DiskSnapshotStore{Dir: t.TempDir(), Version: "t"}),
	} {
		root := t.TempDir()
		var ps []Project
		for i, n := range []string{"broken", "works"} { // the broken one changed last, so it would go first
			d := filepath.Join(root, n)
			if err := os.MkdirAll(filepath.Join(d, ".beads", "embeddeddolt"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(d, ".beads"), now, now.Add(-time.Duration(i+1)*time.Hour)); err != nil {
				t.Fatal(err)
			}
			ps = append(ps, Project{Name: n, Dir: d})
		}
		rs := ReadProjectsCached(context.Background(), ps[:1], func(Project) TaskSource { return keptSrc{"fp1"} }, store, nil)
		if rs[0].Err == nil {
			t.Fatalf("%s: the read should fail", name)
		}
		if got := readOrder(ps, store); !slices.Equal(got, []int{1, 0}) {
			t.Errorf("%s: order %v, want the failed tracker last", name, got)
		}
		later := func() time.Time { return time.Now().Add(time.Hour) } // too old to answer with, and as slow to read again
		old := store
		switch s := store.(type) {
		case *MemorySnapshotStore:
			s.Now = later
		case DiskSnapshotStore:
			s.Now = later
			old = s
		}
		if got := readOrder(ps, old); !slices.Equal(got, []int{1, 0}) {
			t.Errorf("%s: order %v an hour later, want the failed tracker last", name, got)
		}
		if err := os.Chtimes(filepath.Join(ps[0].Dir, ".beads"), now, now); err != nil { // touched: it may work again
			t.Fatal(err)
		}
		if got := readOrder(ps, store); !slices.Equal(got, []int{0, 1}) {
			t.Errorf("%s: order %v, want a changed tracker to lose its failure", name, got)
		}
	}
}

// Two folders called api, each kept by a run that saw only that one, were both kept as "api". Painted together they
// must stay two workspaces: with one name their task ids would be the same and one task would stand for both.
func TestLastGoodKeepsWorkspacesKeptUnderOneNameApart(t *testing.T) {
	disk := DiskSnapshotStore{Dir: t.TempDir(), Version: "t"}
	disk.Save("/w/one/api", "fp", snapNamed("api", "first"))
	disk.Save("/w/two/api", "fp", snapNamed("api", "second"))
	got, ok := LastGood(nil, disk)
	if !ok || len(got.Issues) != 2 {
		t.Fatalf("ok %v, %d issues", ok, len(got.Issues))
	}
	if a, b := got.Issues[0], got.Issues[1]; a.ID != "api (one):t-1" || a.Title != "first" || b.ID != "api (two):t-1" || b.Title != "second" {
		t.Errorf("ids %q (%s) and %q (%s)", a.ID, a.Title, b.ID, b.Title)
	}
}

// A kept snapshot is reused when its workspace is called something else by now (another folder of the same name
// appeared); the first paint after that must use the name the list uses, or its ids open nothing.
func TestAReusedSnapshotIsKeptUnderTheNameTheWorkspaceHasNow(t *testing.T) {
	disk := DiskSnapshotStore{Dir: t.TempDir(), Version: "t"}
	mem := &MemorySnapshotStore{}
	dir := filepath.Join(t.TempDir(), "api")
	if err := os.MkdirAll(filepath.Join(dir, ".beads", "embeddeddolt"), 0o755); err != nil {
		t.Fatal(err)
	}
	disk.Save(dir, "fp1", snapNamed("api", "first"))
	src := func(Project) TaskSource { return keptSrc{"fp1"} } // a read would fail: only the kept copy can answer
	for _, name := range []string{"api (one)", "api (uno)"} { // from disk, then from memory
		rs := ReadProjectsCached(context.Background(), []Project{{Name: name, Dir: dir}}, src, NewLayeredStore(mem, disk), nil)
		if rs[0].Err != nil || rs[0].Snapshot.Tracker != name {
			t.Fatalf("read: %q, %v", rs[0].Snapshot.Tracker, rs[0].Err)
		}
		got, ok := LastGood(mem, disk)
		if want := QualifiedID(name, "t-1"); !ok || len(got.Issues) != 1 || got.Issues[0].ID != want {
			t.Errorf("first paint %+v, want %s", got.Issues, want)
		}
	}
}

func TestWindowTakesAnyLimit(t *testing.T) {
	r := TaskListReport{Rows: []TaskRow{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	if got := r.Window(1, math.MaxInt); len(got.Rows) != 2 || got.Rows[0].ID != "b" {
		t.Errorf("rows %+v", got.Rows)
	}
	if got := r.Window(1, 1); len(got.Rows) != 1 || got.Rows[0].ID != "b" {
		t.Errorf("rows %+v", got.Rows)
	}
}

// A write that ran out of disk leaves half a line. The next entry must not be glued to it: it would be unreadable, and
// a write whose attempt cannot be read back was not recorded.
func TestTheAuditLogSurvivesATornLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	a := FileAudit(path)
	if err := a.Record(AuditEntry{Verb: "one", Phase: "ok"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"time":"2026-12-25T`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, v := range []string{"two", "three"} {
		if err := a.Record(AuditEntry{Verb: v, Phase: "attempt"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.(AuditReader).Entries()
	if err != nil {
		t.Fatal(err)
	}
	var verbs []string
	for _, e := range got {
		verbs = append(verbs, e.Verb)
	}
	if !slices.Equal(verbs, []string{"one", "two", "three"}) {
		t.Errorf("read back %q", verbs)
	}
}

type oneTask struct{ t Task }

func (o oneTask) ReadTask(context.Context, string) (Task, error) { return o.t, nil }

// bd has no guard for a title or a priority, so the re-read before the write is the only thing that keeps an update
// from silently replacing what someone else wrote after the plan was shown.
func TestAnUpdateIsRefusedWhenItsFieldMovedSinceThePlan(t *testing.T) {
	one := 1
	was := Task{ID: "t-1", Title: "Old", Status: "open", Priority: 2}
	title := TaskChange{Op: TaskUpdate, ID: "t-1", Title: "Mine", Before: was, Expect: "open"}
	prio := TaskChange{Op: TaskUpdate, ID: "t-1", Priority: &one, Before: was, Expect: "open"}
	retitled, moved := was, was
	retitled.Title, moved.Priority = "Theirs", 4
	for name, c := range map[string]struct {
		ch    TaskChange
		cur   Task
		stale bool
	}{
		"title moved":                {title, retitled, true},
		"priority moved":             {prio, moved, true},
		"nothing moved, title":       {title, was, false},
		"nothing moved, priority":    {prio, was, false},
		"another field, title":       {title, moved, false},
		"another field, priority":    {prio, retitled, false},
		"planned without the values": {TaskChange{Op: TaskUpdate, ID: "t-1", Title: "Mine"}, retitled, false},
	} {
		if err := Fresh(context.Background(), oneTask{c.cur}, c.ch); errors.Is(err, ErrChanged) != c.stale || (err != nil) != c.stale {
			t.Errorf("%s: %v", name, err)
		}
	}
}
