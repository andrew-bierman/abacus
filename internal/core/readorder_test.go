package core

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A partial read should show the active work first and never wait behind a tracker that is known to fail.
func TestReadOrderStartsRecentlyChangedFirstAndFailedLast(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	var ps []Project
	for i, age := range []time.Duration{3 * time.Hour, time.Minute, 24 * time.Hour, 2 * time.Hour} {
		d := filepath.Join(root, string(rune('a'+i)))
		if err := os.MkdirAll(filepath.Join(d, ".beads"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(d, ".beads"), now, now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		ps = append(ps, Project{Name: string(rune('a' + i)), Dir: d})
	}
	mem := &MemorySnapshotStore{}
	mem.SaveFailure(ps[1].Dir, "|"+FolderFingerprint(ps[1].Dir), os.ErrInvalid) // the newest one is broken
	got := readOrder(ps, mem)
	if want := []int{3, 0, 2, 1}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v (recent first, the failed one last)", got, want)
	}
}
