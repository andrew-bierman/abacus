package core_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// brokenSrc is a tracker whose read always fails after a pause (a stopped server): it counts its reads.
type brokenSrc struct {
	fp    string
	delay time.Duration
	reads *atomic.Int32
}

func (s brokenSrc) Fingerprint(context.Context) (string, error) { return s.fp, nil }
func (s brokenSrc) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	s.reads.Add(1)
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
	}
	return core.TaskSnapshot{}, errors.New("server unreachable")
}

func brokenProjects(n int) []core.Project {
	var ps []core.Project
	for i := 0; i < n; i++ {
		ps = append(ps, core.Project{Name: fmt.Sprintf("b%02d", i), Dir: fmt.Sprintf("/b/%02d", i)})
	}
	return ps
}

// A broken workspace is asked once, not at every refresh: with 80 of them a refresh is otherwise 80 failing
// tool runs. The memory ends after FailureMemoTTL on the store's clock, and when the fingerprint moves.
func TestFailedReadsAreRememberedUntilTheyCouldHaveChanged(t *testing.T) {
	var reads atomic.Int32
	fp := "a"
	src := func(core.Project) core.TaskSource { return brokenSrc{fp: fp, delay: time.Millisecond, reads: &reads} }
	now := time.Unix(1000, 0)
	mem := &core.MemorySnapshotStore{Now: func() time.Time { return now }}
	ps := brokenProjects(80)
	read := func() []core.ProjectRead {
		return core.ReadProjectsCached(context.Background(), ps, src, core.NewLayeredStore(mem, nil), nil)
	}

	rs := read()
	if reads.Load() != 80 || rs[0].Err == nil {
		t.Fatalf("first read: %d reads, err %v", reads.Load(), rs[0].Err)
	}
	rs = read()
	if reads.Load() != 80 || rs[79].Err == nil || rs[79].Err.Error() != "server unreachable" {
		t.Errorf("a second read asked the broken workspaces again: %d reads, err %v", reads.Load(), rs[79].Err)
	}
	now = now.Add(core.FailureMemoTTL - time.Second)
	read()
	if reads.Load() != 80 {
		t.Errorf("forgotten early: %d reads", reads.Load())
	}
	now = now.Add(2 * time.Second)
	read()
	if reads.Load() != 160 {
		t.Errorf("not asked again after the memory ended: %d reads", reads.Load())
	}
	fp = "b" // the tracker was written to: it may work now
	read()
	if reads.Load() != 240 {
		t.Errorf("a changed fingerprint did not end the memory: %d reads", reads.Load())
	}
}

// A read the caller cut short is no fault of the workspace and is never remembered as one.
func TestCutOffReadIsNotRemembered(t *testing.T) {
	var reads atomic.Int32
	src := func(core.Project) core.TaskSource { return brokenSrc{fp: "a", delay: time.Hour, reads: &reads} }
	mem := &core.MemorySnapshotStore{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	rs := core.ReadProjectsCached(ctx, brokenProjects(3), src, core.NewLayeredStore(mem, nil), nil)
	if !errors.Is(rs[0].Err, core.ErrNotRead) {
		t.Fatalf("err %v", rs[0].Err)
	}
	if _, ok := mem.LoadFailure("/b/00", "a"); ok {
		t.Error("a cut-off read was remembered as a failure")
	}
}

// LastGood paints a first screen with no read: memory first, then the files of an earlier run, whatever their
// fingerprints say, merged under qualified ids like a real read.
func TestLastGoodMergesMemoryAndDiskWithoutReading(t *testing.T) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "cache"), Version: "v1"}
	if _, ok := core.LastGood(&core.MemorySnapshotStore{}, disk); ok {
		t.Fatal("nothing kept, yet LastGood answered")
	}
	snap := func(name string) core.TaskSnapshot {
		return core.TaskSnapshot{Tracker: name, ReadAt: time.Unix(5, 0), Issues: []core.TaskIssue{{ID: "t-1", Title: name, Status: "open"}}}
	}
	disk.Save("/w/a", "fp1", snap("a"))
	disk.Save("/w/b", "fp1", snap("b"))
	mem := &core.MemorySnapshotStore{}
	mem.Save("/w/b", "fp2", snap("b")) // newer in memory: used once, not twice
	mem.Save("/w/c", "fp1", snap("c"))
	got, ok := core.LastGood(mem, disk)
	if !ok || len(got.Issues) != 3 {
		t.Fatalf("ok %v, %d issues", ok, len(got.Issues))
	}
	ids := []string{got.Issues[0].ID, got.Issues[1].ID, got.Issues[2].ID}
	if ids[0] != core.QualifiedID("a", "t-1") || ids[2] != core.QualifiedID("c", "t-1") || got.Issues[0].Workspace != "a" {
		t.Errorf("ids %v", ids)
	}
	if other, ok := core.LastGood(nil, core.DiskSnapshotStore{Dir: disk.Dir, Version: "v2"}); !ok || len(other.Issues) != 2 {
		t.Errorf("an upgrade lost the saved copies: ok %v, %d issues", ok, len(other.Issues))
	}
}

// A tracker with no cheap fingerprint is read every time (never a cache hit) but its read is still kept, so a
// first paint can show it.
func TestUnfingerprintedReadIsKeptButNeverAHit(t *testing.T) {
	var reads atomic.Int32
	src := func(core.Project) core.TaskSource {
		return countingSrc{reads: &reads, snap: core.TaskSnapshot{Tracker: "hub", Issues: []core.TaskIssue{{ID: "t-1", Status: "open"}}}}
	}
	mem := &core.MemorySnapshotStore{}
	ps := []core.Project{{Name: "hub", Dir: "/w/hub"}}
	for i := 0; i < 2; i++ {
		core.ReadProjectsCached(context.Background(), ps, src, core.NewLayeredStore(mem, nil), nil)
	}
	if reads.Load() != 2 {
		t.Errorf("%d reads, want one per refresh", reads.Load())
	}
	if got, ok := core.LastGood(mem, nil); !ok || len(got.Issues) != 1 {
		t.Errorf("not kept: ok %v, %d issues", ok, len(got.Issues))
	}
}

type countingSrc struct {
	reads *atomic.Int32
	snap  core.TaskSnapshot
}

func (s countingSrc) Fingerprint(context.Context) (string, error) { return "", core.ErrNoFingerprint }
func (s countingSrc) Snapshot(context.Context) (core.TaskSnapshot, error) {
	s.reads.Add(1)
	return s.snap, nil
}

// BenchmarkLastGoodWhileReading is the first-paint answer asked every couple of seconds during a first read, when
// every workspace read so far is in memory and on disk: only the memory copy is used, the files are not decoded.
func BenchmarkLastGoodWhileReading(b *testing.B) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(b.TempDir(), "cache"), Version: "v1"}
	mem := &core.MemorySnapshotStore{}
	for w := 0; w < 100; w++ {
		is := make([]core.TaskIssue, 200)
		for i := range is {
			is[i] = core.TaskIssue{ID: fmt.Sprintf("t-%d", i), Title: "A task of some length to be stored", Description: "Some description text.\nAnother line.", Status: "open"}
		}
		dir := fmt.Sprintf("/w/%d", w)
		snap := core.TaskSnapshot{Tracker: fmt.Sprintf("p%d", w), ReadAt: time.Unix(5, 0), Issues: is}
		disk.Save(dir, "fp", snap)
		mem.Save(dir, "fp", snap)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := core.LastGood(mem, disk); !ok {
			b.Fatal("nothing kept")
		}
	}
}
