package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A command line is a new process every time: the failure of a broken workspace is kept on disk, so the next
// `doctor` or `status` does not run its tool again. It ends after DiskFailureTTL, when the folder changes, and
// when the workspace is read successfully.
func TestFailedReadsAreRememberedAcrossProcesses(t *testing.T) {
	var reads atomic.Int32
	src := func(core.Project) core.TaskSource { return brokenSrc{fp: "", delay: time.Millisecond, reads: &reads} }
	dir := t.TempDir()
	proj := filepath.Join(dir, "p")
	if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	ps := []core.Project{{Name: "p", Dir: proj}}
	now := time.Unix(5000, 0)
	run := func() error { // a fresh store value each time: no memory is shared, only the folder
		st := core.DiskSnapshotStore{Dir: filepath.Join(dir, "cache"), Version: "t", Now: func() time.Time { return now }}
		return core.ReadProjectsCached(context.Background(), ps, src, st, nil)[0].Err
	}
	if err := run(); err == nil || reads.Load() != 1 {
		t.Fatalf("first run: %d reads, err %v", reads.Load(), err)
	}
	if err := run(); err == nil || err.Error() != "server unreachable" || reads.Load() != 1 {
		t.Errorf("second process read again: %d reads, err %v", reads.Load(), err)
	}
	now = now.Add(core.DiskFailureTTL - time.Second)
	run()
	if reads.Load() != 1 {
		t.Errorf("forgotten early: %d reads", reads.Load())
	}
	now = now.Add(2 * time.Second)
	run()
	if reads.Load() != 2 {
		t.Errorf("not read again after the memory ended: %d reads", reads.Load())
	}
	if err := os.WriteFile(filepath.Join(proj, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil { // the folder changed
		t.Fatal(err)
	}
	run()
	if reads.Load() != 3 {
		t.Errorf("a changed folder did not end the memory: %d reads", reads.Load())
	}
}

// The scan of the roots is reused for DiscoveryTTL by the next process, and only for the same roots.
func TestDiscoveryIsReusedForAMinute(t *testing.T) {
	root := t.TempDir()
	mk := func(name string) {
		d := filepath.Join(root, name, ".beads")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "metadata.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("one")
	now := time.Unix(9000, 0)
	st := func() core.SnapshotStore {
		return core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "x"), Version: "t", Now: func() time.Time { return now }}
	}()
	scan := func(roots ...string) int { return len(core.DiscoverProjectsCached(st, roots, nil).Projects) }
	if n := scan(root); n != 1 {
		t.Fatalf("first scan found %d", n)
	}
	mk("two")
	if n := scan(root); n != 1 {
		t.Errorf("a scan inside the minute was not reused: %d projects", n)
	}
	now = now.Add(core.DiscoveryTTL + time.Second)
	if n := scan(root); n != 2 {
		t.Errorf("a scan after the minute was reused: %d projects", n)
	}
	if n := core.DiscoverProjectsCached(nil, []string{root}, nil); len(n.Projects) != 2 {
		t.Errorf("no store must scan: %d", len(n.Projects))
	}
}

// Counts are read without any task: a broken workspace is one entry, asked once, and the rest are summed.
func TestReadCountsCachedSumsAndRemembersFailures(t *testing.T) {
	var calls atomic.Int32
	count := func(_ context.Context, p core.Project) (core.TaskCounts, error) {
		calls.Add(1)
		if p.Name == "bad" {
			return core.TaskCounts{}, errors.New("no beads project found")
		}
		return core.TaskCounts{Total: 3, Open: 2}, nil
	}
	st := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "c"), Version: "t"}
	ps := []core.Project{{Name: "a", Dir: t.TempDir()}, {Name: "bad", Dir: t.TempDir()}, {Name: "b", Dir: t.TempDir()}}
	for range 2 {
		rs := core.ReadCountsCached(context.Background(), ps, count, st)
		if rs[0].Counts.Total != 3 || rs[1].Err == nil || rs[2].Counts.Open != 2 {
			t.Fatalf("counts: %+v", rs)
		}
	}
	if calls.Load() != 5 { // 3 first time, then the two good ones; the broken one is not asked again
		t.Errorf("%d count calls, want 5", calls.Load())
	}
}

// The vague error of the cheap count read (doctor) must not be shown for a project when the whole read would say more:
// the two reads remember their failures apart, even for a tracker with no fingerprint.
func TestCountFailureIsNotReusedByTheWholeRead(t *testing.T) {
	var reads atomic.Int32
	dir := t.TempDir()
	proj := filepath.Join(dir, "p")
	if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	ps := []core.Project{{Name: "p", Dir: proj}}
	st := core.DiskSnapshotStore{Dir: filepath.Join(dir, "cache"), Version: "t"}
	core.ReadCountsCached(context.Background(), ps, func(context.Context, core.Project) (core.TaskCounts, error) {
		return core.TaskCounts{}, errors.New("no tracker found here")
	}, st)
	src := func(core.Project) core.TaskSource { return brokenSrc{fp: "", delay: time.Millisecond, reads: &reads} }
	if err := core.ReadProjectsCached(context.Background(), ps, src, st, nil)[0].Err; err == nil || err.Error() != "server unreachable" {
		t.Errorf("the whole read showed the count read's error: %v", err)
	}
}
