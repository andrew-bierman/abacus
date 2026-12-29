package localtasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestProvider_TicketsMarkdownDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ticketsDir := filepath.Join(dir, ".tickets")
	if err := os.MkdirAll(ticketsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	t1 := `---
id: tk-101
title: "Ship local task provider"
status: in_progress
priority: 1
type: feature
assignee: alice
labels: [core, offline]
deps:
  - tk-100
created_at: 2026-12-28T10:00:00Z
updated_at: 2026-12-28T12:00:00Z
---

Implement pure-Go local task parsing without external binaries.
`
	t2 := `---
id: tk-100
status: closed
priority: p0
---

# Define TaskSnapshot contract

Closed prerequisite ticket.
`
	if err := os.WriteFile(filepath.Join(ticketsDir, "tk-101.md"), []byte(t1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ticketsDir, "tk-100.md"), []byte(t2), 0o644); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	p := NewProvider(dir)
	p.Now = func() time.Time { return fixedNow }

	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Tracker != filepath.Base(dir) || snap.Root != dir {
		t.Fatalf("unexpected tracker/root: %q / %q", snap.Tracker, snap.Root)
	}
	if !snap.ReadAt.Equal(fixedNow) {
		t.Fatalf("ReadAt = %v, want %v", snap.ReadAt, fixedNow)
	}
	if len(snap.Issues) != 2 {
		t.Fatalf("len(Issues) = %d, want 2", len(snap.Issues))
	}

	// Priority 0 sorts before Priority 1.
	first := snap.Issues[0]
	if first.ID != "tk-100" || first.Title != "Define TaskSnapshot contract" || first.Status != "closed" || first.Priority != 0 {
		t.Fatalf("unexpected first issue: %+v", first)
	}
	second := snap.Issues[1]
	if second.ID != "tk-101" || second.Status != "in_progress" || second.Priority != 1 || second.Assignee != "alice" {
		t.Fatalf("unexpected second issue: %+v", second)
	}
	if len(second.Labels) != 2 || second.Labels[0] != "core" || second.Labels[1] != "offline" {
		t.Fatalf("unexpected labels: %v", second.Labels)
	}
	if len(second.Deps) != 1 || second.Deps[0].DependsOn != "tk-100" || second.Deps[0].Type != "blocks" {
		t.Fatalf("unexpected deps: %+v", second.Deps)
	}

	task, err := p.ReadTask(context.Background(), "tk-101")
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if len(task.DependsOn) != 1 || task.DependsOn[0] != "tk-100" {
		t.Fatalf("ReadTask DependsOn = %v", task.DependsOn)
	}

	report, err := p.Tasks(context.Background())
	if err != nil {
		t.Fatalf("Tasks: %v", err)
	}
	if report.State != core.Connected || report.Counts.Total != 2 || report.Counts.Closed != 1 || report.Counts.InProgress != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestProvider_JSONAndJSONLAndChecklist(t *testing.T) {
	t.Parallel()

	t.Run("tasks.json envelope", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		payload := `{
  "tasks": [
    {"id": "j-1", "title": "Open ready", "status": "todo", "priority": "high", "tags": ["ui"]},
    {"id": "j-2", "name": "Blocked task", "state": "open", "priority": 2, "depends_on": ["j-1"]},
    {"id": "j-3", "title": "Done task", "status": "done", "priority": 3}
  ]
}`
		if err := os.WriteFile(filepath.Join(dir, "tasks.json"), []byte(payload), 0o644); err != nil {
			t.Fatal(err)
		}
		p := NewProvider(dir)
		report, err := p.Tasks(context.Background())
		if err != nil {
			t.Fatalf("Tasks: %v", err)
		}
		if report.Counts.Total != 3 || report.Counts.Ready != 1 || report.Counts.Blocked != 1 || report.Counts.Closed != 1 {
			t.Fatalf("unexpected counts: %+v", report.Counts)
		}
	})

	t.Run("tasks.jsonl", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		payload := "{\"id\":\"l-1\",\"title\":\"First\\u001b[31m\",\"status\":\"open\"}\n{\"id\":\"l-2\",\"title\":\"Second\",\"status\":\"deferred\"}\n"
		if err := os.WriteFile(filepath.Join(dir, "tasks.jsonl"), []byte(payload), 0o644); err != nil {
			t.Fatal(err)
		}
		p := NewProvider(dir)
		snap, err := p.Snapshot(context.Background())
		if err != nil {
			t.Fatalf("Snapshot: %v", err)
		}
		if len(snap.Issues) != 2 {
			t.Fatalf("len(Issues) = %d, want 2", len(snap.Issues))
		}
		// Control/ANSI escape sequence must be stripped by core.Sanitize.
		if snap.Issues[0].Title != "First[31m" {
			t.Fatalf("unsanitized title: %q", snap.Issues[0].Title)
		}
	})

	t.Run("markdown checklist file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		md := "# Sprint\n- [ ] Write docs\n- [x] Ship parser\n"
		file := filepath.Join(dir, "TODO.md")
		if err := os.WriteFile(file, []byte(md), 0o644); err != nil {
			t.Fatal(err)
		}
		p := NewProvider(file)
		report, err := p.Tasks(context.Background())
		if err != nil {
			t.Fatalf("Tasks: %v", err)
		}
		if report.Counts.Total != 2 || report.Counts.Open != 1 || report.Counts.Closed != 1 {
			t.Fatalf("unexpected checklist counts: %+v", report.Counts)
		}
	})
}

func TestProvider_FingerprintAndErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := NewProvider(dir)

	if _, err := p.Fingerprint(context.Background()); !errors.Is(err, core.ErrNoFingerprint) {
		t.Fatalf("expected ErrNoFingerprint, got %v", err)
	}
	var nc *core.NotConnectedError
	if _, err := p.Snapshot(context.Background()); err == nil {
		t.Fatal("expected NotConnectedError for empty directory")
	} else if !errors.As(err, &nc) {
		t.Fatalf("expected NotConnectedError, got %T: %v", err, err)
	}

	taskFile := filepath.Join(dir, "tasks.json")
	if err := os.WriteFile(taskFile, []byte(`[{"id":"a","title":"One"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	fp1, err := p.Fingerprint(context.Background())
	if err != nil || fp1 == "" {
		t.Fatalf("Fingerprint 1 failed: %q, %v", fp1, err)
	}
	if err := os.WriteFile(taskFile, []byte(`[{"id":"a","title":"One updated"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	fp2, err := p.Fingerprint(context.Background())
	if err != nil || fp2 == fp1 {
		t.Fatalf("expected Fingerprint change, fp1=%q fp2=%q err=%v", fp1, fp2, err)
	}

	// Malformed JSON fails the snapshot rather than returning partial results.
	if err := os.WriteFile(taskFile, []byte(`[{"id":`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Snapshot(context.Background()); err == nil {
		t.Fatal("expected error for malformed JSON")
	}

	// Cancelled context fails promptly.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Snapshot(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestProviderParallelSnapshotAndFileCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	ticketsDir := filepath.Join(dir, ".tickets")
	if err := os.MkdirAll(ticketsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 16; i++ {
		name := filepath.Join(ticketsDir, "tk-"+string(rune('a'+i-1))+".md")
		body := "---\nid: tk-" + string(rune('a'+i-1)) + "\nstatus: open\npriority: 2\n---\n# Ticket " + string(rune('A'+i-1)) + "\n"
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	p := NewProvider(dir)
	snap1, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("initial Snapshot: %v", err)
	}
	if len(snap1.Issues) != 16 {
		t.Fatalf("expected 16 issues, got %d", len(snap1.Issues))
	}

	// Second Snapshot hits per-file cache and produces identical sorted issues.
	snap2, err := p.Snapshot(context.Background())
	if err != nil || len(snap2.Issues) != 16 {
		t.Fatalf("cached Snapshot: len=%d err=%v", len(snap2.Issues), err)
	}

	// Modifying one ticket invalidates only that file's cache entry.
	updated := filepath.Join(ticketsDir, "tk-a.md")
	if err := os.WriteFile(updated, []byte("---\nid: tk-a\nstatus: closed\npriority: 0\n---\n# Ticket A Updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap3, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("updated Snapshot: %v", err)
	}
	if snap3.Issues[0].ID != "tk-a" || snap3.Issues[0].Status != "closed" || snap3.Issues[0].Title != "Ticket A Updated" {
		t.Fatalf("expected updated tk-a first, got %+v", snap3.Issues[0])
	}
}
