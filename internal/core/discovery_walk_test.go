package core

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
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
