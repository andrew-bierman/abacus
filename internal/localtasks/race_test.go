package localtasks

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestHasTasksAndPriorityHelpers(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if HasTasks(dir) {
		t.Fatal("empty dir should not have tasks")
	}
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(`[{"id":"t1","title":"hi"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasTasks(dir) {
		t.Fatal("dir with tasks.json should have tasks")
	}

	for _, tc := range []struct {
		in   string
		want int
	}{
		{"p0", 0},
		{"critical", 0},
		{"high", 1},
		{"medium", 2},
		{"low", 3},
		{"p4", 4},
		{"unknown", 2},
	} {
		if got := parsePriorityString(tc.in); got != tc.want {
			t.Errorf("parsePriorityString(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if clampPriority(-3) != 0 || clampPriority(99) != 4 || clampPriority(2) != 2 {
		t.Errorf("clampPriority unexpected")
	}
}

func TestProviderPruneFileCacheAndConcurrentRace(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	tickets := filepath.Join(dir, ".tickets")
	if err := os.MkdirAll(tickets, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(tickets, "a.md")
	f2 := filepath.Join(tickets, "b.md")
	if err := os.WriteFile(f1, []byte("---\nid: a\ntitle: First\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("---\nid: b\ntitle: Second\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := NewProvider(dir)
	ctx := context.Background()

	snap, err := p.Snapshot(ctx)
	if err != nil || len(snap.Issues) != 2 {
		t.Fatalf("initial Snapshot = %d, %v", len(snap.Issues), err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.Snapshot(ctx); err != nil {
				t.Errorf("concurrent Snapshot: %v", err)
			}
			if _, err := p.Fingerprint(ctx); err != nil {
				t.Errorf("concurrent Fingerprint: %v", err)
			}
		}()
	}
	wg.Wait()

	if err := os.Remove(f2); err != nil {
		t.Fatal(err)
	}
	snap2, err := p.Snapshot(ctx)
	if err != nil || len(snap2.Issues) != 1 {
		t.Fatalf("post-delete Snapshot = %d, %v", len(snap2.Issues), err)
	}
	p.mu.Lock()
	cacheLen := len(p.fileCache)
	p.mu.Unlock()
	if cacheLen != 1 {
		t.Errorf("fileCache len after prune = %d, want 1", cacheLen)
	}
}
