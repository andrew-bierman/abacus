package localtasks

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestHasTasks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if HasTasks(dir) {
		t.Error("an empty directory has no tasks")
	}
	if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(`[{"id":"a"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasTasks(dir) {
		t.Error("directory with tasks.json must report tasks")
	}
	if !HasTasks(filepath.Join(dir, "tasks.json")) {
		t.Error("tasks.json itself must report tasks")
	}
	for _, p := range []string{"", "   ", filepath.Join(dir, "missing"), filepath.Join(dir, "notes.txt")} {
		if HasTasks(p) {
			t.Errorf("HasTasks(%q) = true, want false", p)
		}
	}
}

func TestPriorityParsingAndClamping(t *testing.T) {
	t.Parallel()
	prio := map[string]int{
		"": 2, "  ": 2, "-3": 0, "0": 0, "4": 4, "9": 4,
		"P0": 0, "urgent": 0, "CRITICAL": 0,
		"p1": 1, "high": 1, "p2": 2, "medium": 2, "normal": 2,
		"p3": 3, "low": 3, "p4": 4, "backlog": 4, "none": 4,
		"bogus": 2,
	}
	for in, want := range prio {
		if got := parsePriorityString(in); got != want {
			t.Errorf("parsePriorityString(%q) = %d, want %d", in, got, want)
		}
	}
	clamp := map[int]int{-9: 0, -1: 0, 0: 0, 2: 2, 4: 4, 5: 4, 99: 4}
	for in, want := range clamp {
		if got := clampPriority(in); got != want {
			t.Errorf("clampPriority(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestPruneFileCache(t *testing.T) {
	p := &Provider{}
	p.pruneFileCache([]string{"a"}) // nil cache must be a no-op

	p.storeFileCache("a", cachedFileTasks{size: 1})
	p.storeFileCache("b", cachedFileTasks{size: 2})
	p.storeFileCache("c", cachedFileTasks{size: 3})
	p.pruneFileCache([]string{"a", "c"})
	if len(p.fileCache) != 2 {
		t.Fatalf("cache has %d entries after prune, want 2: %v", len(p.fileCache), p.fileCache)
	}
	for _, keep := range []string{"a", "c"} {
		if _, ok := p.fileCache[keep]; !ok {
			t.Errorf("%s was pruned", keep)
		}
	}
	// Four entries against one active file exercises the deletion branch.
	p.storeFileCache("b", cachedFileTasks{size: 2})
	p.storeFileCache("d", cachedFileTasks{size: 4})
	p.pruneFileCache([]string{"a"})
	if len(p.fileCache) != 1 {
		t.Fatalf("cache has %d entries after second prune, want 1: %v", len(p.fileCache), p.fileCache)
	}
	if _, ok := p.fileCache["a"]; !ok {
		t.Error("active file a was pruned")
	}
}

func TestProviderConcurrentSnapshotAndFingerprint(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c", "d"} {
		writeFixtureFile(t, dir, ".tickets/"+name+".md", "---\nid: "+name+"\npriority: 2\n---\n# "+name+"\n")
	}
	p := NewProvider(dir)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				snap, err := p.Snapshot(ctx)
				if err != nil || len(snap.Issues) != 4 {
					t.Errorf("Snapshot: issues=%d err=%v", len(snap.Issues), err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				fp, err := p.Fingerprint(ctx)
				if err != nil || fp == "" {
					t.Errorf("Fingerprint: %q err=%v", fp, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestFileCacheConcurrentStoreLookupPrune(t *testing.T) {
	p := &Provider{}
	const workers = 8
	const rounds = 50
	var wg sync.WaitGroup
	active := make([]string, workers)
	for w := range workers {
		active[w] = "f" + string(rune('a'+w))
	}
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			key := active[w]
			for range rounds {
				p.storeFileCache(key, cachedFileTasks{size: int64(w + 1), modTimeNS: int64(w)})
				if _, ok := p.lookupFileCache(key, int64(w+1), int64(w)); !ok {
					t.Errorf("lookup(%s) missed after store", key)
					return
				}
				if _, ok := p.lookupFileCache(key, int64(w+1), int64(w)+1); ok {
					t.Errorf("lookup(%s) hit on stale modTime", key)
					return
				}
				p.pruneFileCache(active)
			}
		}(w)
	}
	wg.Wait()
	// Every worker's key is active, so nothing may have been pruned away.
	for w := range workers {
		key := "f" + string(rune('a'+w))
		if _, ok := p.lookupFileCache(key, int64(w+1), int64(w)); !ok {
			t.Errorf("cache lost %s after concurrent prune", key)
		}
	}
}

func BenchmarkFileCacheStoreLookup(b *testing.B) {
	p := &Provider{}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p.storeFileCache("f", cachedFileTasks{size: 1, modTimeNS: 1})
		_, _ = p.lookupFileCache("f", 1, 1)
	}
}
