package localtasks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestMarkdownWriter_ToggleAddRetitlePreservesStyleAndFrontmatter(t *testing.T) {
	t.Parallel()

	t.Run("preserves CRLF, no trailing newline, frontmatter, indent, and asterisk bullets", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, "TASKS.md")
		initial := "---\r\ntitle: Roadmap\r\nnotes:\r\n  - [ ] not a body task\r\n---\r\n\r\n## Sprint\r\n  * [ ]   First task\r\n  * [X] Second task"
		if err := os.WriteFile(path, []byte(initial), 0o640); err != nil {
			t.Fatal(err)
		}

		// Toggle first item by ID -> [x]
		toggled, err := ToggleChecklistTask(path, "TASKS-1")
		if err != nil {
			t.Fatalf("ToggleChecklistTask: %v", err)
		}
		if !toggled.Done || toggled.ID != "TASKS-1" || toggled.Bullet != '*' || toggled.Indent != "  " {
			t.Fatalf("unexpected toggled item: %+v", toggled)
		}

		// Retitle second item by ID -> preserves [X], indent, bullet, CRLF, no trailing newline
		retitled, err := RetitleChecklistTask(path, "TASKS-2", "Renamed\x1b[31m second\ntask")
		if err != nil {
			t.Fatalf("RetitleChecklistTask: %v", err)
		}
		if retitled.Title != "Renamed[31m second task" || !retitled.Done {
			t.Fatalf("unexpected retitled item: %+v", retitled)
		}

		// Add third item -> auto-detects "  " indent, '*' bullet, CRLF, preserves lack of trailing newline
		added, err := AddChecklistTask(path, "Third task")
		if err != nil {
			t.Fatalf("AddChecklistTask: %v", err)
		}
		if added.ID != "TASKS-3" || added.Bullet != '*' || added.Indent != "  " || added.Done {
			t.Fatalf("unexpected added item: %+v", added)
		}

		gotBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "---\r\ntitle: Roadmap\r\nnotes:\r\n  - [ ] not a body task\r\n---\r\n\r\n## Sprint\r\n  * [x]   First task\r\n  * [X] Renamed[31m second task\r\n  * [ ] Third task"
		if string(gotBytes) != want {
			t.Fatalf("file content mismatch:\ngot:  %q\nwant: %q", string(gotBytes), want)
		}

		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o640 {
			t.Errorf("file mode = %o, want 0640", fi.Mode().Perm())
		}

		// Verify no leftover temp files in directory.
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "TASKS.md" {
			t.Errorf("unexpected temp files left behind: %v", entries)
		}
	})

	t.Run("preserves trailing newline and inserts before trailing notes section", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, "TODO.md")
		initial := "# Tasks\n- [ ] Alpha\n  - [ ] Nested\n\n## Notes\nKeep me below.\n"
		if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
			t.Fatal(err)
		}

		added, err := AddChecklistTask(path, "Beta")
		if err != nil {
			t.Fatalf("AddChecklistTask: %v", err)
		}
		if added.ID != "TODO-3" || added.Indent != "" || added.Bullet != '-' {
			t.Fatalf("unexpected added item: %+v", added)
		}

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "# Tasks\n- [ ] Alpha\n  - [ ] Nested\n- [ ] Beta\n\n## Notes\nKeep me below.\n"
		if string(got) != want {
			t.Fatalf("content:\ngot:  %q\nwant: %q", string(got), want)
		}

		// Round-trip through Provider.Snapshot to verify parser compatibility.
		snap, err := NewProvider(path).Snapshot(context.Background())
		if err != nil || len(snap.Issues) != 3 {
			t.Fatalf("Provider.Snapshot = (%d, %v)", len(snap.Issues), err)
		}
		if snap.Issues[2].ID != "TODO-3" || snap.Issues[2].Title != "Beta" {
			t.Fatalf("unexpected round-trip issue 3: %+v", snap.Issues[2])
		}
	})

	t.Run("creates missing file on AddChecklistTask and supports SetChecklistTaskDone", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, "TASKS.md")

		if _, err := AddChecklistTask(path, "First item"); err != nil {
			t.Fatalf("AddChecklistTask on missing file: %v", err)
		}
		// Toggle back and forth via SetChecklistTaskDone using title and #index selectors.
		item, err := SetChecklistTaskDone(path, "First item", true)
		if err != nil || !item.Done {
			t.Fatalf("SetChecklistTaskDone(true) = (%+v, %v)", item, err)
		}
		// Setting same state is a no-op.
		item2, err := SetChecklistTaskDone(path, "#1", true)
		if err != nil || !item2.Done {
			t.Fatalf("SetChecklistTaskDone(idempotent) = (%+v, %v)", item2, err)
		}
		item3, err := ToggleChecklistTask(path, "TASKS-1")
		if err != nil || item3.Done {
			t.Fatalf("ToggleChecklistTask back to open = (%+v, %v)", item3, err)
		}

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "- [ ] First item\n" {
			t.Fatalf("got %q, want %q", string(got), "- [ ] First item\n")
		}
	})

	t.Run("preserves BOM frontmatter and handles empty frontmatter-only file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, "TODO.md")
		initial := "\xef\xbb\xbf---\ntitle: Empty\n---\n"
		if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := AddChecklistTask(path, "Seed"); err != nil {
			t.Fatalf("AddChecklistTask: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "\xef\xbb\xbf---\ntitle: Empty\n---\n- [ ] Seed\n"
		if string(got) != want {
			t.Fatalf("got %q, want %q", string(got), want)
		}
	})
}

func TestMarkdownWriter_ValidationAndErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "TODO.md")
	if err := os.WriteFile(path, []byte("- [ ] Duplicate\n- [ ] Duplicate\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := ToggleChecklistTask(path, "Duplicate"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguous title error, got %v", err)
	}
	if _, err := ToggleChecklistTask(path, "TODO-99"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got %v", err)
	}
	if _, err := RetitleChecklistTask(path, "TODO-1", "   "); err == nil {
		t.Fatal("expected error for blank title")
	}
	if _, err := AddChecklistTask(path, "\x1b\x07\u200b  "); err == nil {
		t.Fatal("expected error for control-only title")
	}
	if _, err := AddChecklistTask(path, "X", WithAddBullet('+')); err == nil {
		t.Fatal("expected error for invalid bullet")
	}
	if _, err := AddChecklistTask(path, "X", WithAddIndent("abc")); err == nil {
		t.Fatal("expected error for non-whitespace indent")
	}
	if _, err := ToggleChecklistTask(filepath.Join(dir, "missing.md"), "1"); !os.IsNotExist(err) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}

func TestMarkdownWriter_ConcurrentUpdatesStayConsistent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "TASKS.md")
	if err := os.WriteFile(path, []byte("# Shared\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if _, err := AddChecklistTask(path, "Task "+string(rune('A'+idx))); err != nil {
				t.Errorf("AddChecklistTask(%d): %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	items, err := ListChecklistTasks(path)
	if err != nil {
		t.Fatalf("ListChecklistTasks: %v", err)
	}
	if len(items) != 12 {
		t.Fatalf("len(items) = %d, want 12", len(items))
	}
}

func TestMarkdownWriter_IDsMatchProvider(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "TODO.md")
	initial := "\ufeff---\ntitle: Plan\n---\n- [ ]\tTabbed\n* [ ] \x07\n- [ ] Real\n  notes for Real\n\nTail\n"
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AddChecklistTask(path, "Added"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(initial, "notes for Real\n", "notes for Real\n- [ ] Added\n", 1); string(got) != want {
		t.Fatalf("content:\ngot:  %q\nwant: %q", got, want)
	}

	items, err := ListChecklistTasks(path)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := NewProvider(path).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || len(snap.Issues) != len(items) {
		t.Fatalf("writer sees %d items, provider %d, want 3", len(items), len(snap.Issues))
	}
	for i, it := range items {
		if snap.Issues[i].ID != it.ID || snap.Issues[i].Title != it.Title {
			t.Errorf("item %d: writer %s %q, provider %s %q", i, it.ID, it.Title, snap.Issues[i].ID, snap.Issues[i].Title)
		}
	}
}

func TestMarkdownWriter_WritesThroughSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "real.md")
	link := filepath.Join(dir, "TODO.md")
	if err := os.WriteFile(target, []byte("- [ ] One\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := ToggleChecklistTask(link, "1"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link was replaced: %v %v", fi, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "- [x] One\n" {
		t.Fatalf("target = %q, %v", got, err)
	}
}
