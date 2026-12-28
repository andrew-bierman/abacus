package core_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// flakySrc is a tracker that fails while broken is set, and counts its reads.
type flakySrc struct {
	fp     string
	broken *atomic.Bool
	reads  *atomic.Int32
}

func (s flakySrc) Fingerprint(context.Context) (string, error) {
	if s.fp == "" {
		return "", core.ErrNoFingerprint
	}
	return s.fp, nil
}
func (s flakySrc) Snapshot(context.Context) (core.TaskSnapshot, error) {
	s.reads.Add(1)
	if s.broken.Load() {
		return core.TaskSnapshot{}, errors.New("server unreachable")
	}
	return core.TaskSnapshot{Issues: []core.TaskIssue{{ID: "t-1", Status: "open"}}}, nil
}

// A server-mode tracker has no fingerprint, so its snapshot is not kept on disk, but reading it does prove the
// remembered failure wrong: the next command line must read it, not repeat the old error for ten minutes.
func TestAGoodReadEndsTheFailureOfATrackerWithNoFingerprint(t *testing.T) {
	now := time.Unix(5000, 0)
	disk := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "cache"), Version: "t", Now: func() time.Time { return now }}
	var reads atomic.Int32
	var broken atomic.Bool
	ps := []core.Project{{Name: "p", Dir: "/w/p"}}
	read := func(st core.SnapshotStore) error {
		src := func(core.Project) core.TaskSource { return flakySrc{broken: &broken, reads: &reads} }
		return core.ReadProjectsCached(context.Background(), ps, src, st, nil)[0].Err
	}
	broken.Store(true)
	if read(disk) == nil {
		t.Fatal("the broken tracker was read")
	}
	broken.Store(false)
	now = now.Add(core.FailureMemoTTL + time.Second)
	if err := read(core.RetrySoon(disk)); err != nil { // the process that stays up tries again and succeeds
		t.Fatal(err)
	}
	if err := read(disk); err != nil {
		t.Errorf("a command line repeats a failure that is over: %v", err)
	}
}

// doctor (counts) and tasks --all (whole reads) keep their failures apart, so running one after the other does
// not make each forget what the other learned.
func TestCountAndWholeReadFailuresDoNotReplaceEachOther(t *testing.T) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "cache"), Version: "t"}
	for name, st := range map[string]core.SnapshotStore{"memory": &core.MemorySnapshotStore{}, "disk": disk} {
		var reads, counts atomic.Int32
		ps := brokenProjects(5)
		src := func(core.Project) core.TaskSource { return brokenSrc{fp: "a", reads: &reads} }
		for range 3 {
			core.ReadCountsCached(context.Background(), ps, func(context.Context, core.Project) (core.TaskCounts, error) {
				counts.Add(1)
				return core.TaskCounts{}, errors.New("no")
			}, st)
			core.ReadProjectsCached(context.Background(), ps, src, st, nil)
			if d, ok := st.(core.DiskSnapshotStore); ok {
				d.Prune([]string{"/b/00", "/b/01", "/b/02", "/b/03", "/b/04"}) // what a complete command does
			}
		}
		if reads.Load() != 5 || counts.Load() != 5 {
			t.Errorf("%s: %d whole reads and %d counts of 5 broken trackers, want 5 and 5", name, reads.Load(), counts.Load())
		}
	}
	disk.Prune(nil)
	if ents, _ := os.ReadDir(disk.Dir); len(ents) != 0 {
		t.Errorf("%d files left of workspaces that are gone", len(ents))
	}
}

// A remembered failure whose stamp is in the future (the clock was set back behind it) has no known age: the
// workspace is tried again at once, as the disk store already does, instead of waiting for the clock to pass.
func TestAFailureFromAfterAClockSetBackIsNotRemembered(t *testing.T) {
	now := time.Unix(5000, 0)
	mem := &core.MemorySnapshotStore{Now: func() time.Time { return now }}
	mem.SaveFailure("/w/a", "fp", errors.New("locked"))
	now = now.Add(-time.Hour)
	if _, kept := mem.LoadFailure("/w/a", "fp"); kept {
		t.Error("a failure stamped after the clock was set back is still remembered")
	}
	now = now.Add(time.Hour)
	if _, kept := mem.LoadFailure("/w/a", "fp"); !kept {
		t.Error("the failure was forgotten for good, not just for the clock going backwards")
	}
}

// Retain forgets everything about a workspace that went away, its failure too.
func TestRetainForgetsFailures(t *testing.T) {
	mem := &core.MemorySnapshotStore{}
	mem.SaveFailure("/w/gone", "a", errors.New("x"))
	mem.SaveFailure("/w/kept", "a", errors.New("x"))
	mem.Retain([]string{"/w/kept"})
	if _, ok := mem.LoadFailure("/w/gone", "a"); ok {
		t.Error("the failure of a workspace that is gone is still held")
	}
	if _, ok := mem.LoadFailure("/w/kept", "a"); !ok {
		t.Error("the failure of a listed workspace was dropped")
	}
}

// The broken trackers are started last also when their failures have to be tried again, the only time they cost
// anything, and also when they have a fingerprint.
func TestTrackersThatFailedAreRetriedAfterTheWorkingOnes(t *testing.T) {
	root := t.TempDir()
	var ps []core.Project
	old := time.Now().Add(-time.Hour)
	for i := range 40 { // the first 20 are broken, and the most recently touched
		d := filepath.Join(root, fmt.Sprintf("p%02d", i))
		if err := os.MkdirAll(filepath.Join(d, ".beads", "embeddeddolt"), 0o755); err != nil {
			t.Fatal(err)
		}
		at := old.Add(-time.Duration(i) * time.Minute)
		if err := os.Chtimes(filepath.Join(d, ".beads"), at, at); err != nil {
			t.Fatal(err)
		}
		ps = append(ps, core.Project{Name: fmt.Sprintf("p%02d", i), Dir: d})
	}
	now := time.Unix(5000, 0)
	clock := func() time.Time { return now }
	disk := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "cache"), Version: "t", Now: clock}
	for name, st := range map[string]core.SnapshotStore{"disk": disk, "layered": core.NewLayeredStore(&core.MemorySnapshotStore{Now: clock}, nil)} {
		var mu sync.Mutex
		var started []string
		src := func(p core.Project) core.TaskSource {
			mu.Lock()
			started = append(started, p.Name)
			mu.Unlock()
			var broken atomic.Bool
			broken.Store(p.Name < "p20")
			return flakySrc{fp: fmt.Sprint("fp", now.Unix()), broken: &broken, reads: new(atomic.Int32)}
		}
		core.ReadProjectsCached(context.Background(), ps, src, st, nil)
		now, started = now.Add(core.DiskFailureTTL+time.Second), nil // the memory is over: every one is read again
		core.ReadProjectsCached(context.Background(), ps, src, st, nil)
		for i, n := range started[:20-core.ProjectReaders] {
			if n < "p20" {
				t.Errorf("%s: broken %s was started %d of 40, before working ones", name, n, i+1)
				break
			}
		}
	}
}

// The kept copy of a tracker that changed is a miss that costs its header, not a decode of every task.
func TestDiskMissOnAMovedFingerprintDoesNotDecodeTheTasks(t *testing.T) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "cache"), Version: "t"}
	const dir = "/w/a <b> \"é\"" // characters JSON escapes
	disk.Save(dir, "fp", bigSnapshot(2000))
	if s, ok := disk.Load(dir, "fp"); !ok || len(s.Issues) != 2000 {
		t.Fatalf("hit: %v, %d issues", ok, len(s.Issues))
	}
	for _, fp := range []string{"fp2", "f", "other"} {
		if _, ok := disk.Load(dir, fp); ok {
			t.Fatalf("a copy read at fp answered %q", fp)
		}
	}
	r := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			disk.Load(dir, "fp2")
		}
	})
	if r.AllocedBytesPerOp() > 64<<10 {
		t.Errorf("a miss allocated %d bytes", r.AllocedBytesPerOp())
	}
}

func bigSnapshot(n int) core.TaskSnapshot {
	is := make([]core.TaskIssue, n)
	for i := range is {
		is[i] = core.TaskIssue{ID: fmt.Sprintf("t-%d", i), Title: "A task of some length to be stored", Description: "Some description text.\nAnother line.", Status: "open"}
	}
	return core.TaskSnapshot{Tracker: "a", ReadAt: time.Unix(5, 0), Issues: is}
}

// BenchmarkDiskMiss is the look-up of a tracker that changed since its copy (2,700 tasks) was kept.
func BenchmarkDiskMiss(b *testing.B) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(b.TempDir(), "cache"), Version: "t"}
	disk.Save("/w/a", "old", bigSnapshot(2700))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, ok := disk.Load("/w/a", "new"); ok {
			b.Fatal("hit")
		}
	}
}

// BenchmarkDiskHit is the same look-up when it did not change.
func BenchmarkDiskHit(b *testing.B) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(b.TempDir(), "cache"), Version: "t"}
	disk.Save("/w/a", "old", bigSnapshot(2700))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, ok := disk.Load("/w/a", "old"); !ok {
			b.Fatal("miss")
		}
	}
}
