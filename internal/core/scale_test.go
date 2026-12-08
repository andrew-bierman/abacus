package core_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The scale limits of the all-workspaces view (docs/scale.md): a tree of many trackers is found whole, the
// decoys beside them are not, reads stay bounded, and a refresh with nothing changed reads nothing. These
// run at 300 workspaces so they are cheap; the numbers for 50, 200 and 1000 real trackers are measured with
// scripts/gen-scale-trackers.sh and scripts/measure-scale.sh.

// scaleTree makes n tracker folders (layout fixed by i, so runs agree) and decoys that must not be listed.
func scaleTree(t *testing.T, n int) string {
	t.Helper()
	root := t.TempDir()
	for i := 0; i < n; i++ {
		mkTracker(t, filepath.Join(root, fmt.Sprintf("g%d", i%25), fmt.Sprintf("s%d", i%7), fmt.Sprintf("proj-%d", i)))
	}
	for _, d := range []string{"node_modules/x", "vendor/x", ".hidden/x", "target/x", "g1/s1/proj-1/inner"} {
		mkTracker(t, filepath.Join(root, "decoy", d))
	}
	return root
}

func TestScaleDiscoveryFindsEveryTrackerAndNoDecoy(t *testing.T) {
	const n = 300
	root := scaleTree(t, n)
	start := time.Now()
	d := core.DiscoverProjects([]string{root}, nil)
	if len(d.Projects) != n || d.Truncated || len(d.Notes) != 0 {
		t.Fatalf("%d projects (want %d), truncated %v, notes %v", len(d.Projects), n, d.Truncated, d.Notes)
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("a scan of %d trackers took %s", n, el)
	}
	if core.MaxProjects < 1000 || core.MaxScanDirs < 5000 {
		t.Errorf("limits MaxProjects=%d MaxScanDirs=%d no longer cover 1000 workspaces", core.MaxProjects, core.MaxScanDirs)
	}
}

func TestScaleDiscoveryNotesAreBounded(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 100; i++ { // trackers a stranger could write to are refused, each with a note
		d := mkTracker(t, filepath.Join(root, fmt.Sprintf("p%d", i)))
		if err := os.Chmod(d, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	d := core.DiscoverProjects([]string{root}, nil)
	if len(d.Notes) > core.MaxScanNotes+1 {
		t.Errorf("%d notes", len(d.Notes))
	}
}

// slowSrc is a tracker that takes a moment to read and counts how many read at once.
type slowSrc struct {
	fp         string
	live, peak *atomic.Int32
	reads      *atomic.Int32
	stop       func(n int32) // called with the count of reads so far; a test cancels its context here
}

func (s slowSrc) Fingerprint(context.Context) (string, error) { return s.fp, nil }
func (s slowSrc) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	if r := s.reads.Add(1); s.stop != nil {
		s.stop(r)
	}
	n := s.live.Add(1)
	for p := s.peak.Load(); n > p && !s.peak.CompareAndSwap(p, n); p = s.peak.Load() {
	}
	defer s.live.Add(-1)
	select {
	case <-time.After(2 * time.Millisecond):
	case <-ctx.Done():
		return core.TaskSnapshot{}, ctx.Err()
	}
	return core.TaskSnapshot{ReadAt: time.Now(), Issues: []core.TaskIssue{{ID: "t-1", Title: "one", Status: "open"}}}, nil
}

type scalePS struct {
	n                 int
	live, peak, reads atomic.Int32
	fps               atomic.Value // string: the fingerprint every workspace has now
	stop              func(n int32)
}

func (p *scalePS) DiscoverProjects(_, _ []string) core.ProjectDiscovery {
	var ps []core.Project
	for i := 0; i < p.n; i++ {
		ps = append(ps, core.Project{Name: fmt.Sprintf("w%04d", i), Dir: fmt.Sprintf("/w/%04d", i)})
	}
	return core.ProjectDiscovery{Projects: ps}
}
func (p *scalePS) SourceFor(core.Project) core.TaskSource {
	return slowSrc{fp: p.fps.Load().(string), live: &p.live, peak: &p.peak, reads: &p.reads, stop: p.stop}
}

func TestScaleColdReadIsBoundedAndWarmReadReadsNothing(t *testing.T) {
	ps := &scalePS{n: 300}
	ps.fps.Store("a")
	g := &core.GlobalSource{Source: ps, Where: func() ([]string, []string, error) { return []string{"/r"}, nil, nil }}
	ctx := context.Background()
	snap, err := g.Snapshot(ctx)
	if err != nil || len(snap.Issues) != 300 || len(snap.Warnings) != 0 {
		t.Fatalf("%d issues, warnings %v, err %v", len(snap.Issues), snap.Warnings, err)
	}
	if ps.reads.Load() != 300 || ps.peak.Load() > core.ProjectReaders || ps.peak.Load() < 2 {
		t.Errorf("cold: %d reads, peak %d (limit %d)", ps.reads.Load(), ps.peak.Load(), core.ProjectReaders)
	}
	start := time.Now()
	for i := 0; i < 3; i++ {
		if s, err := g.Snapshot(ctx); err != nil || len(s.Issues) != 300 {
			t.Fatalf("warm: %d issues, %v", len(s.Issues), err)
		}
	}
	if ps.reads.Load() != 300 {
		t.Errorf("a warm refresh read %d more", ps.reads.Load()-300)
	}
	if el := time.Since(start); el > 3*time.Second {
		t.Errorf("three warm refreshes of 300 took %s", el)
	}
	ps.fps.Store("b") // everything changed: everything is read again
	if _, err := g.Snapshot(ctx); err != nil || ps.reads.Load() != 600 {
		t.Errorf("after a change: %d reads, %v", ps.reads.Load(), err)
	}
}

func TestScaleDiskStoreCarriesAWarmStartAcrossRuns(t *testing.T) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "cache"), Version: "v1"}
	ps := &scalePS{n: 40}
	ps.fps.Store("a")
	read := func(store core.SnapshotStore) []core.ProjectRead {
		d := ps.DiscoverProjects(nil, nil)
		return core.ReadProjectsCached(context.Background(), d.Projects, ps.SourceFor, store, nil)
	}
	read(disk) // a first run: every workspace is read and kept
	if ps.reads.Load() != 40 {
		t.Fatalf("%d reads", ps.reads.Load())
	}
	rs := read(disk) // a second process: nothing is read
	if ps.reads.Load() != 40 || len(rs[0].Snapshot.Issues) != 1 || rs[0].Snapshot.Tracker != "w0000" {
		t.Errorf("second run read %d more; first row %+v", ps.reads.Load()-40, rs[0].Snapshot)
	}
	ents, _ := os.ReadDir(disk.Dir)
	if len(ents) != 40 {
		t.Fatalf("%d files", len(ents))
	}
	if fi, _ := os.Stat(filepath.Join(disk.Dir, ents[0].Name())); fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode())
	}
	if di, _ := os.Stat(disk.Dir); di.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", di.Mode())
	}
	// an upgrade keeps what was read; a changed fingerprint and a damaged file are misses, never errors
	read(core.DiskSnapshotStore{Dir: disk.Dir, Version: "v2"})
	if ps.reads.Load() != 40 {
		t.Errorf("another build did not reuse the files: %d reads", ps.reads.Load())
	}
	ps.fps.Store("b")
	read(disk)
	if ps.reads.Load() != 80 {
		t.Errorf("a changed fingerprint reused the files: %d reads", ps.reads.Load())
	}
	for _, e := range ents[:5] {
		if err := os.WriteFile(filepath.Join(disk.Dir, e.Name()), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read(disk)
	if ps.reads.Load() != 85 {
		t.Errorf("damaged files: %d reads, want 85", ps.reads.Load())
	}
	// prune keeps what is listed and leaves foreign files alone
	if err := os.WriteFile(filepath.Join(disk.Dir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	disk.Prune([]string{"/w/0000", "/w/0001"})
	if ents, _ := os.ReadDir(disk.Dir); len(ents) != 3 {
		t.Errorf("%d files after prune, want 2 workspaces + notes.txt", len(ents))
	}
}

func TestScaleTimeLimitKeepsWhatWasReadAndSaysWhatWasNot(t *testing.T) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "cache"), Version: "v1"}
	ps := &scalePS{n: 200}
	ps.fps.Store("a")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps.stop = func(n int32) {
		if n == 50 {
			cancel()
		}
	}
	var last atomic.Int32
	d := ps.DiscoverProjects(nil, nil)
	reads := core.ReadProjectsCached(ctx, d.Projects, ps.SourceFor, disk, func(done, total int) { last.Store(int32(done)) })
	var ok, late int
	for _, r := range reads {
		switch {
		case r.Err == nil:
			ok++
		case errors.Is(r.Err, core.ErrNotRead):
			late++
		default:
			t.Fatalf("unexpected error %v", r.Err)
		}
	}
	if ok == 0 || late == 0 || ok+late != 200 || last.Load() != 200 {
		t.Fatalf("read %d, late %d, progress ended at %d", ok, late, last.Load())
	}
	ps.stop = nil
	// a rerun with time to spare carries on: only the ones that were late are read
	before := ps.reads.Load()
	if rs := core.ReadProjectsCached(context.Background(), d.Projects, ps.SourceFor, disk, nil); rs[199].Err != nil {
		t.Fatal(rs[199].Err)
	}
	if got := int(ps.reads.Load() - before); got > late+core.ProjectReaders {
		t.Errorf("the rerun read %d, only %d were late", got, late)
	}
}

// BenchmarkScaleDiscover1000 is the scan of a 1000-workspace tree (directory listings only).
func BenchmarkScaleDiscover1000(b *testing.B) {
	root := b.TempDir()
	for i := 0; i < 1000; i++ {
		p := filepath.Join(root, fmt.Sprintf("g%d", i%25), fmt.Sprintf("s%d", i%7), fmt.Sprintf("proj-%d", i), ".beads")
		if err := os.MkdirAll(p, 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "metadata.json"), []byte("{}"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if d := core.DiscoverProjects([]string{root}, nil); len(d.Projects) != 1000 {
			b.Fatalf("%d", len(d.Projects))
		}
	}
}

// BenchmarkScaleWarmRefresh1000 is a refresh of 1000 workspaces whose fingerprints have not moved.
func BenchmarkScaleWarmRefresh1000(b *testing.B) {
	ps := &scalePS{n: 1000}
	ps.fps.Store("a")
	g := &core.GlobalSource{Source: ps, Where: func() ([]string, []string, error) { return []string{"/r"}, nil, nil }}
	if _, err := g.Snapshot(context.Background()); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := g.Snapshot(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}

// A read cut short by its time limit says so in one line, and the whole's fingerprint keeps moving until the rest
// is read, so a front-end that refreshes on a changed fingerprint carries on by itself.
func TestScaleUnreadWorkspacesKeepTheFingerprintMovingUntilTheyAreRead(t *testing.T) {
	ps := &scalePS{n: 200}
	ps.fps.Store("a")
	clock := time.Unix(1000, 0)
	g := &core.GlobalSource{Source: ps, Where: func() ([]string, []string, error) { return []string{"/r"}, nil, nil }, Now: func() time.Time { return clock }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps.stop = func(n int32) {
		if n == 30 {
			cancel()
		}
	}
	snap, err := g.Snapshot(ctx)
	ps.stop = nil
	if err != nil || len(snap.Issues) == 0 || len(snap.Issues) == 200 {
		t.Fatalf("%d issues, %v: want a partial result", len(snap.Issues), err)
	}
	if len(snap.Warnings) != 1 || !strings.Contains(snap.Warnings[0], "not read yet") {
		t.Fatalf("warnings %v: want one line", snap.Warnings)
	}
	fp1, _ := g.Fingerprint(context.Background())
	clock = clock.Add(2 * time.Second)
	if fp2, _ := g.Fingerprint(context.Background()); fp1 == fp2 {
		t.Error("the fingerprint did not move while workspaces were unread")
	}
	if snap, err = g.Snapshot(context.Background()); err != nil || len(snap.Issues) != 200 || len(snap.Warnings) != 0 {
		t.Fatalf("the rest: %d issues, warnings %v, %v", len(snap.Issues), snap.Warnings, err)
	}
	fp3, _ := g.Fingerprint(context.Background())
	clock = clock.Add(2 * time.Second)
	if fp4, _ := g.Fingerprint(context.Background()); fp3 != fp4 {
		t.Error("the fingerprint kept moving after everything was read")
	}
}
