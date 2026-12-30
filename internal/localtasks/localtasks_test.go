package localtasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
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

	// Removing a file prunes it from the copy-on-write cache cleanly.
	if err := os.Remove(filepath.Join(ticketsDir, "tk-p.md")); err != nil {
		t.Fatal(err)
	}
	snap4, err := p.Snapshot(context.Background())
	if err != nil || len(snap4.Issues) != 15 {
		t.Fatalf("pruned Snapshot: len=%d err=%v", len(snap4.Issues), err)
	}
	p.mu.Lock()
	cacheLen := len(p.fileCache)
	p.mu.Unlock()
	if cacheLen != 15 {
		t.Fatalf("expected fileCache pruned to 15 entries, got %d", cacheLen)
	}
}

func TestProvider_FingerprintBitIdenticalParallel(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	tasksDir := filepath.Join(dir, "tasks")
	nestedDir := filepath.Join(tasksDir, "sub", "deep")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 24; i++ {
		base := tasksDir
		if i%3 == 0 {
			base = nestedDir
		}
		name := filepath.Join(base, fmt.Sprintf("tk-%02d.md", i))
		content := fmt.Sprintf("---\nid: tk-%02d\ntitle: Ticket %d\n---\nBody %d\n", i, i, i)
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	disc, err := Discover(dir)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	// Compute reference SHA-256 sequentially using filepath.Rel + fmt.Fprintf.
	h := sha256.New()
	for _, f := range disc.Files {
		fi, serr := os.Stat(f)
		if serr != nil {
			t.Fatalf("Stat(%s): %v", f, serr)
		}
		rel, rerr := filepath.Rel(disc.Root, f)
		if rerr != nil {
			rel = f
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", filepath.ToSlash(rel), fi.Size(), fi.ModTime().UnixNano())
	}
	want := hex.EncodeToString(h.Sum(nil))

	got, err := NewProvider(dir).Fingerprint(context.Background())
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	if got != want {
		t.Fatalf("Fingerprint mismatch:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestProvider_ConcurrentSnapshotsRaceSafe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ticketsDir := filepath.Join(dir, ".tickets")
	if err := os.MkdirAll(ticketsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		name := filepath.Join(ticketsDir, fmt.Sprintf("t-%02d.md", i))
		body := fmt.Sprintf("---\nid: t-%02d\ntitle: Task %d\npriority: %d\n---\n", i, i, i%5)
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	p := NewProvider(dir)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iter := 0; iter < 5; iter++ {
				snap, err := p.Snapshot(context.Background())
				if err != nil {
					t.Errorf("concurrent Snapshot: %v", err)
					return
				}
				if len(snap.Issues) != 12 {
					t.Errorf("expected 12 issues, got %d", len(snap.Issues))
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestParseFastPaths_ParityAndEdgeCases(t *testing.T) {
	t.Parallel()
	fallback := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	// parseJSONPriority edge cases
	prioCases := []struct {
		raw  string
		want int
	}{
		{"", defaultPriority},
		{"null", defaultPriority},
		{"0", 0},
		{"1", 1},
		{"4", 4},
		{"-3", 0},
		{"99", 4},
		{"1.5", defaultPriority},
		{"99999999999999999999999", defaultPriority},
		{`"p0"`, 0},
		{`"HIGH"`, 1},
		{`"\u00701"`, 1},
		{`"3"`, 3},
		{`true`, defaultPriority},
	}
	for _, tc := range prioCases {
		if got := parseJSONPriority(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("parseJSONPriority(%s) = %d, want %d", tc.raw, got, tc.want)
		}
	}

	// parseTimeFlexible across all supported layouts
	timeCases := []struct {
		in   string
		want time.Time
	}{
		{"2026-12-28T10:11:12.123456789Z", time.Date(2026, 12, 28, 10, 11, 12, 123456789, time.UTC)},
		{"2026-12-28T10:11:12Z", time.Date(2026, 12, 28, 10, 11, 12, 0, time.UTC)},
		{"2026-12-28T10:11:12", time.Date(2026, 12, 28, 10, 11, 12, 0, time.UTC)},
		{"2026-12-28 10:11:12", time.Date(2026, 12, 28, 10, 11, 12, 0, time.UTC)},
		{"2026-12-28", time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)},
		{"not-a-date", fallback},
		{"", fallback},
	}
	for _, tc := range timeCases {
		if got := parseTimeFlexible(tc.in, fallback); !got.Equal(tc.want) {
			t.Errorf("parseTimeFlexible(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	// extractBodyHeading across positions
	headingCases := []struct {
		body      string
		wantTitle string
		wantRest  string
	}{
		{"# Only Heading", "Only Heading", ""},
		{"# Top Heading\n\nBody line", "Top Heading", "Body line"},
		{"Intro\n# Mid Heading\nOutro", "Mid Heading", "Intro\nOutro"},
		{"Intro\n# End Heading", "End Heading", "Intro"},
		{"Intro\n#   \nOutro", "", "Intro\nOutro"},
		{"No heading here\nLine 2", "", "No heading here\nLine 2"},
		{"", "", ""},
	}
	for _, tc := range headingCases {
		title, rest := extractBodyHeading(tc.body)
		if title != tc.wantTitle || rest != tc.wantRest {
			t.Errorf("extractBodyHeading(%q) = (%q, %q), want (%q, %q)", tc.body, title, rest, tc.wantTitle, tc.wantRest)
		}
	}

	// mergeUnique small-slice and map paths
	if got := mergeUnique(nil, []string{" ", ""}); got != nil {
		t.Errorf("mergeUnique(empty) = %v, want nil", got)
	}
	if got := mergeUnique([]string{"a", "b", "a"}, []string{" b ", "c"}); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("mergeUnique(small) = %v", got)
	}
	big := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		big = append(big, "k"+strconv.Itoa(i%10))
	}
	if got := mergeUnique(big); len(got) != 10 || got[0] != "k0" || got[9] != "k9" {
		t.Errorf("mergeUnique(big) = %v", got)
	}

	// Empty envelope {"tasks":[]} returns 0 issues (not single empty object).
	emptyEnv, err := ParseJSON("/virtual/tasks.json", []byte(`{"tasks":[]}`), fallback)
	if err != nil || len(emptyEnv) != 0 {
		t.Fatalf("ParseJSON empty envelope = (%d, %v), want (0, nil)", len(emptyEnv), err)
	}

	// readBoundedFileSize handles exact limit, over limit, and undersized hint.
	tmpFile := filepath.Join(t.TempDir(), "sample.txt")
	payload := strings.Repeat("abcdefghij", 10) // 100 bytes
	if err := os.WriteFile(tmpFile, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readBoundedFileSize(tmpFile, 16, 100)
	if err != nil || string(got) != payload {
		t.Fatalf("readBoundedFileSize(hint=16, limit=100) = (%d, %v)", len(got), err)
	}
	if _, err := readBoundedFileSize(tmpFile, 16, 99); err == nil {
		t.Fatal("expected limit exceeded error for limit=99")
	}
}
