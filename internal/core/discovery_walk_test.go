package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func walked(t *testing.T, limit int, roots ...string) (dirs []string, truncated bool) {
	t.Helper()
	truncated = walkRoots(roots, limit, func(root string, err error) { t.Errorf("%s: %v", root, err) },
		func(dir string) (enter, more bool) { dirs = append(dirs, dir); return true, true })
	return dirs, truncated
}

func mkdirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// One big root must not use up the limit before the next root is looked at.
func TestDiscoveryLimitIsSharedByTheRoots(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	big, small := filepath.Join(base, "big"), filepath.Join(base, "small")
	for _, a := range []string{"a", "b", "c", "d"} {
		for _, b := range []string{"1", "2", "3", "4", "5"} {
			mkdirs(t, filepath.Join(big, a, b))
		}
	}
	mkdirs(t, filepath.Join(small, "project"))
	dirs, truncated := walked(t, 10, big, small)
	if len(dirs) != 10 || !truncated || !slices.Contains(dirs, filepath.Join(small, "project")) {
		t.Errorf("visited %v, truncated %v", dirs, truncated)
	}
	if dirs, truncated = walked(t, 27, big, small); len(dirs) != 27 || truncated { // exactly at the limit is whole
		t.Errorf("visited %d, truncated %v", len(dirs), truncated)
	}
}

// Roots that overlap, or name one folder twice through a link, are walked once, each still to its full depth.
func TestDiscoveryOverlappingRootsAreWalkedOnce(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(base, "r", "in", "2", "3", "4", "5") // 5 below r, 4 below r/in
	mkdirs(t, deep)
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "r"), link); err != nil {
		t.Fatal(err)
	}
	dirs, _ := walked(t, 100, filepath.Join(base, "r"), filepath.Join(base, "r", "in"), link)
	seen := map[string]int{}
	for _, d := range dirs {
		seen[d]++
	}
	if len(dirs) != 6 || len(seen) != 6 || seen[deep] != 1 {
		t.Errorf("visited %v", dirs)
	}
}

// A folder of many files is not a folder of many projects: only folders count towards the limit, so the one that
// sorts after the files is found and the scan does not claim to be incomplete.
func TestDiscoveryFilesDoNotUseUpTheFolderLimit(t *testing.T) {
	dir := t.TempDir()
	for i := range 8 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("a-%d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mkdirs(t, filepath.Join(dir, "node_modules"), filepath.Join(dir, "y"), filepath.Join(dir, "z"))
	if names, cut, err := scanFolders(dir, 2); err != nil || cut || !slices.Equal(names, []string{"y", "z"}) {
		t.Errorf("%v, cut %v, %v", names, cut, err)
	}
	if names, cut, err := scanFolders(dir, 1); err != nil || !cut || !slices.Equal(names, []string{"y"}) {
		t.Errorf("%v, cut %v, %v", names, cut, err)
	}
}

// BenchmarkDiscoveryWideTree walks a tree ten times as big as the limit: what the walk holds must follow the
// limit, not the size of the tree.
func BenchmarkDiscoveryWideTree(b *testing.B) {
	root := b.TempDir()
	for i := range 10 {
		for j := range 200 {
			if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("g%d", i), fmt.Sprintf("folder-%d", j)), 0o755); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if !walkRoots([]string{root}, 200, func(string, error) {}, func(string) (bool, bool) { return true, true }) {
			b.Fatal("the limit was not reached")
		}
	}
}

// TestWalkRootsParallelBatchOrderAndEarlyStop verifies that batched parallel BFS visits folders in exact
// level-major sorted order and preserves truncation semantics when visit stops mid-batch.
func TestWalkRootsParallelBatchOrderAndEarlyStop(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rootA, rootB := filepath.Join(base, "rA"), filepath.Join(base, "rB")
	for i := range 20 {
		mkdirs(t, filepath.Join(rootA, fmt.Sprintf("a%02d", i), "leaf"))
		mkdirs(t, filepath.Join(rootB, fmt.Sprintf("b%02d", i), "leaf"))
	}
	dirs, trunc := walked(t, 200, rootA, rootB)
	if trunc {
		t.Fatalf("unexpected truncation on 82-dir tree: len=%d", len(dirs))
	}
	// Depth 0: rA, rB; Depth 1: a00..a19, b00..b19; Depth 2: a00/leaf..b19/leaf.
	want := []string{rootA, rootB}
	for i := range 20 {
		want = append(want, filepath.Join(rootA, fmt.Sprintf("a%02d", i)))
	}
	for i := range 20 {
		want = append(want, filepath.Join(rootB, fmt.Sprintf("b%02d", i)))
	}
	for i := range 20 {
		want = append(want, filepath.Join(rootA, fmt.Sprintf("a%02d", i), "leaf"))
	}
	for i := range 20 {
		want = append(want, filepath.Join(rootB, fmt.Sprintf("b%02d", i), "leaf"))
	}
	if !slices.Equal(dirs, want) {
		t.Fatalf("BFS order mismatch: got %d dirs, want %d dirs", len(dirs), len(want))
	}

	// Early stop mid-batch after an earlier item in the same batch filled maxDirs must still report truncated=true.
	stopAt := filepath.Join(rootA, "a01")
	stoppedTrunc := walkRoots([]string{rootA}, 21, func(root string, err error) { t.Errorf("%s: %v", root, err) },
		func(dir string) (enter, more bool) {
			if dir == stopAt {
				return false, false
			}
			return true, true
		})
	if !stoppedTrunc {
		t.Error("expected truncated=true when earlier batch entry exceeded maxDirs before visit stopped")
	}
}

// TestDiscoverProjectsParallelValidationAndSidecars exercises parallel tracker discovery, validation, and
// sidecar detection across more than ProjectReaders trackers, plus slab-backed MergeProjects dep isolation.
func TestDiscoverProjectsParallelValidationAndSidecars(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const n = ProjectReaders * 2
	for i := range n {
		p := filepath.Join(root, fmt.Sprintf("grp-%02d", i%4), fmt.Sprintf("proj-%02d", i))
		mkdirs(t, filepath.Join(p, ".beads"))
		if err := os.WriteFile(filepath.Join(p, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			mkdirs(t, filepath.Join(p, ".lambe"))
			if err := os.WriteFile(filepath.Join(p, ".lambe", "config.yaml"), []byte("x: 1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		// Nested folder inside a tracker must never be entered as a second tracker.
		mkdirs(t, filepath.Join(p, "nested", ".beads"))
		if err := os.WriteFile(filepath.Join(p, "nested", ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	disc := DiscoverProjects([]string{root}, nil)
	if disc.Truncated || len(disc.Projects) != n {
		t.Fatalf("got %d projects (truncated=%v), want %d; notes=%v", len(disc.Projects), disc.Truncated, n, disc.Notes)
	}
	withLambe := 0
	for _, p := range disc.Projects {
		if p.LambeConfig != "" {
			withLambe++
		}
	}
	if withLambe != n/2 {
		t.Errorf("LambeConfig count = %d, want %d", withLambe, n/2)
	}

	// Verify MergeProjects dep slab isolation: appending to one issue's Deps must not overwrite the next issue's Deps.
	reads := []ProjectRead{
		{
			Project: Project{Name: "alpha", Dir: "/a"},
			Snapshot: TaskSnapshot{
				ReadAt: time.Unix(100, 0),
				Issues: []TaskIssue{
					{ID: "1", Deps: []TaskDep{{DependsOn: "2", Type: "blocks"}}},
					{ID: "2", Deps: []TaskDep{{DependsOn: "3", Type: "blocks"}}},
				},
			},
		},
	}
	merged := MergeProjects(reads)
	if len(merged.Issues) != 2 || cap(merged.Issues[0].Deps) != 1 {
		t.Fatalf("unexpected merged issues/cap: %+v", merged.Issues)
	}
	merged.Issues[0].Deps = append(merged.Issues[0].Deps, TaskDep{DependsOn: "mutated"})
	if merged.Issues[1].Deps[0].DependsOn != "alpha:3" {
		t.Errorf("dep slab aliased across issues: got %q, want %q", merged.Issues[1].Deps[0].DependsOn, "alpha:3")
	}
}

type parallelFPProjectSource struct {
	projects   []Project
	fps        map[string]string
	live, peak atomic.Int32
	delay      time.Duration
}

func (s *parallelFPProjectSource) DiscoverProjects(_, _ []string) ProjectDiscovery {
	return ProjectDiscovery{Projects: s.projects}
}

func (s *parallelFPProjectSource) SourceFor(p Project) TaskSource {
	return parallelFPSrc{fp: s.fps[p.Name], live: &s.live, peak: &s.peak, delay: s.delay}
}

type parallelFPSrc struct {
	fp         string
	live, peak *atomic.Int32
	delay      time.Duration
}

func (s parallelFPSrc) Snapshot(context.Context) (TaskSnapshot, error) { return TaskSnapshot{}, nil }
func (s parallelFPSrc) Fingerprint(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cur := s.live.Add(1)
	defer s.live.Add(-1)
	for {
		old := s.peak.Load()
		if cur <= old || s.peak.CompareAndSwap(old, cur) {
			break
		}
	}
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	return s.fp, nil
}

// TestGlobalSourceParallelFingerprint checks bounded concurrency, deterministic token stability,
// and cancellation error handling when fingerprinting >= ProjectReaders workspaces.
func TestGlobalSourceParallelFingerprint(t *testing.T) {
	const n = ProjectReaders * 2
	ps := &parallelFPProjectSource{
		fps:   make(map[string]string, n),
		delay: 5 * time.Millisecond,
	}
	for i := range n {
		name := fmt.Sprintf("w%02d", i)
		ps.projects = append(ps.projects, Project{Name: name, Dir: "/w/" + name})
		ps.fps[name] = fmt.Sprintf("fp-%02d", i)
	}
	g := &GlobalSource{
		Source: ps,
		Where:  func() ([]string, []string, error) { return []string{"/r"}, nil, nil },
	}
	fp1, err := g.Fingerprint(context.Background())
	if err != nil || fp1 == "" {
		t.Fatalf("Fingerprint() = %q, %v", fp1, err)
	}
	if peak := ps.peak.Load(); peak < 2 || peak > ProjectReaders {
		t.Errorf("peak fingerprint concurrency = %d, want 2..%d", peak, ProjectReaders)
	}
	fp2, err := g.Fingerprint(context.Background())
	if err != nil || fp2 != fp1 {
		t.Fatalf("second Fingerprint() = %q, %v; want %q", fp2, err, fp1)
	}
	ps.fps["w07"] = "fp-07-changed"
	fp3, err := g.Fingerprint(context.Background())
	if err != nil || fp3 == fp1 {
		t.Fatalf("Fingerprint() did not move after workspace change: %q -> %q (%v)", fp1, fp3, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if fp, err := g.Fingerprint(ctx); !errors.Is(err, ErrFingerprintFailed) || fp != "" {
		t.Errorf("cancelled Fingerprint() = %q, %v; want ErrFingerprintFailed", fp, err)
	}
}
