package localtasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func writeFixtureFile(t *testing.T, base, rel, content string) string {
	t.Helper()
	path := filepath.Join(base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	return path
}

func TestDiscover_PrecedenceAndResolution(t *testing.T) {
	t.Parallel()

	type discoverCase struct {
		name      string
		files     map[string]string
		target    string // relative to project; empty means the project directory itself
		wantErr   error
		wantRoot  string // relative to project, "." for the project itself
		wantName  string
		wantKind  SourceKind
		wantFiles []string // relative to project
	}

	cases := []discoverCase{
		{
			name: "tickets dir wins over every other source",
			files: map[string]string{
				".tickets/tk-1.md":   "---\nid: ticket-1\ntitle: From tickets\n---\n",
				"tasks.json":         `[{"id":"root-manifest"}]`,
				".abacus/tasks.json": `[{"id":"abacus-manifest"}]`,
				"tasks/tk-1.md":      "---\nid: tasks-dir\ntitle: From tasks\n---\n",
				"direct.md":          "---\nid: direct\ntitle: Direct\n---\n",
			},
			wantRoot:  ".",
			wantName:  "project",
			wantKind:  KindTicketsDir,
			wantFiles: []string{".tickets/tk-1.md"},
		},
		{
			name: "tasks.json wins over .abacus, tasks dir, and direct files",
			files: map[string]string{
				"tasks.json":         `[{"id":"root-manifest"}]`,
				".abacus/tasks.json": `[{"id":"abacus-manifest"}]`,
				"tasks/tk-1.md":      "---\nid: tasks-dir\n---\n",
				"direct.md":          "---\nid: direct\n---\n",
			},
			wantRoot:  ".",
			wantName:  "project",
			wantKind:  KindJSONFile,
			wantFiles: []string{"tasks.json"},
		},
		{
			name: ".abacus/tasks.json wins over tasks dir and direct files",
			files: map[string]string{
				".abacus/tasks.json": `[{"id":"abacus-manifest"}]`,
				"tasks/tk-1.md":      "---\nid: tasks-dir\n---\n",
				"direct.md":          "---\nid: direct\n---\n",
			},
			wantRoot:  ".",
			wantName:  "project",
			wantKind:  KindJSONFile,
			wantFiles: []string{".abacus/tasks.json"},
		},
		{
			name: "empty .tickets dir falls through to manifest",
			files: map[string]string{
				".tickets/.keep": "",
				"tasks.json":     `[{"id":"root-manifest"}]`,
				"direct.md":      "---\nid: direct\n---\n",
			},
			wantRoot:  ".",
			wantName:  "project",
			wantKind:  KindJSONFile,
			wantFiles: []string{"tasks.json"},
		},
		{
			name: "tasks dir wins over direct files and resolves nested supported files",
			files: map[string]string{
				"tasks/a.md":          "---\nid: a\n---\n",
				"tasks/nested/b.json": `[{"id":"b"}]`,
				"tasks/.hidden/c.md":  "---\nid: hidden\n---\n",
				"tasks/notes.txt":     "ignored",
				"direct.md":           "---\nid: direct\n---\n",
			},
			wantRoot:  ".",
			wantName:  "project",
			wantKind:  KindTasksDir,
			wantFiles: []string{"tasks/a.md", "tasks/nested/b.json"},
		},
		{
			name: "empty tasks dir falls through to direct files",
			files: map[string]string{
				"tasks/.keep": "",
				"direct.md":   "---\nid: direct\n---\n",
			},
			wantRoot:  ".",
			wantName:  "project",
			wantKind:  KindTasksDir,
			wantFiles: []string{"direct.md"},
		},
		{
			name: "direct directory collects supported non-hidden files",
			files: map[string]string{
				"direct.md":  "---\nid: direct\n---\n",
				"data.json":  `[{"id":"data"}]`,
				"list.jsonl": `{"id":"list"}` + "\n",
				".hidden.md": "---\nid: hidden\n---\n",
				"ignore.txt": "ignored",
			},
			wantRoot:  ".",
			wantName:  "project",
			wantKind:  KindTasksDir,
			wantFiles: []string{"data.json", "direct.md", "list.jsonl"},
		},
		{
			name: "path pointing directly at .tickets resolves as tickets dir",
			files: map[string]string{
				".tickets/a.md": "---\nid: a\n---\n",
			},
			target:    ".tickets",
			wantRoot:  ".tickets",
			wantName:  ".tickets",
			wantKind:  KindTicketsDir,
			wantFiles: []string{".tickets/a.md"},
		},
		{
			name: "single markdown file resolves parent as root",
			files: map[string]string{
				"notes/TODO.markdown": "---\nid: todo\n---\n",
			},
			target:    "notes/TODO.markdown",
			wantRoot:  "notes",
			wantName:  "notes",
			wantKind:  KindMarkdown,
			wantFiles: []string{"notes/TODO.markdown"},
		},
		{
			name: "single json file resolves parent as root",
			files: map[string]string{
				"plans/tasks.json": `[{"id":"plan"}]`,
			},
			target:    "plans/tasks.json",
			wantRoot:  "plans",
			wantName:  "plans",
			wantKind:  KindJSONFile,
			wantFiles: []string{"plans/tasks.json"},
		},
		{
			name: "single ndjson file resolves as jsonl kind",
			files: map[string]string{
				"plans/tasks.ndjson": `{"id":"one"}` + "\n",
			},
			target:    "plans/tasks.ndjson",
			wantRoot:  "plans",
			wantName:  "plans",
			wantKind:  KindJSONLFile,
			wantFiles: []string{"plans/tasks.ndjson"},
		},
		{
			name: "single unsupported file is no local tasks",
			files: map[string]string{
				"notes/readme.txt": "not tasks",
			},
			target:  "notes/readme.txt",
			wantErr: ErrNoLocalTasks,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			project := filepath.Join(t.TempDir(), "project")
			if err := os.MkdirAll(project, 0o755); err != nil {
				t.Fatal(err)
			}
			for rel, content := range tc.files {
				writeFixtureFile(t, project, rel, content)
			}
			target := project
			if tc.target != "" {
				target = filepath.Join(project, filepath.FromSlash(tc.target))
			}

			disc, err := Discover(target)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Discover(%q) err = %v, want %v", target, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Discover(%q): %v", target, err)
			}
			wantRoot := project
			if tc.wantRoot != "." {
				wantRoot = filepath.Join(project, filepath.FromSlash(tc.wantRoot))
			}
			if disc.Root != wantRoot {
				t.Errorf("Root = %q, want %q", disc.Root, wantRoot)
			}
			if disc.Name != tc.wantName {
				t.Errorf("Name = %q, want %q", disc.Name, tc.wantName)
			}
			if disc.Kind != tc.wantKind {
				t.Errorf("Kind = %q, want %q", disc.Kind, tc.wantKind)
			}
			wantFiles := make([]string, len(tc.wantFiles))
			for i, rel := range tc.wantFiles {
				wantFiles[i] = filepath.Join(project, filepath.FromSlash(rel))
			}
			if !slices.Equal(disc.Files, wantFiles) {
				t.Errorf("Files = %v, want %v", disc.Files, wantFiles)
			}
		})
	}
}

func TestDiscover_EmptyAndMissingPath(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"", "   "} {
		if _, err := Discover(path); !errors.Is(err, ErrNoLocalTasks) {
			t.Errorf("Discover(%q) err = %v, want ErrNoLocalTasks", path, err)
		}
	}
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := Discover(missing); err == nil || !os.IsNotExist(err) {
		t.Fatalf("Discover(missing) err = %v, want not-exist error", err)
	}
}

type expectedIssue struct {
	ID          string
	Title       string
	Status      string
	Priority    int
	Type        string
	Description string
	Labels      []string
}

func assertIssues(t *testing.T, got []core.TaskIssue, want []expectedIssue) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d issues, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.ID != w.ID {
			t.Errorf("issue[%d].ID = %q, want %q", i, g.ID, w.ID)
		}
		if g.Title != w.Title {
			t.Errorf("issue[%d].Title = %q, want %q", i, g.Title, w.Title)
		}
		if g.Status != w.Status {
			t.Errorf("issue[%d].Status = %q, want %q", i, g.Status, w.Status)
		}
		if g.Priority != w.Priority {
			t.Errorf("issue[%d].Priority = %d, want %d", i, g.Priority, w.Priority)
		}
		if g.Type != w.Type {
			t.Errorf("issue[%d].Type = %q, want %q", i, g.Type, w.Type)
		}
		if g.Description != w.Description {
			t.Errorf("issue[%d].Description = %q, want %q", i, g.Description, w.Description)
		}
		if !slices.Equal(g.Labels, w.Labels) {
			t.Errorf("issue[%d].Labels = %v, want %v", i, g.Labels, w.Labels)
		}
	}
}

func TestParseJSON_FormsAndBlankLines(t *testing.T) {
	t.Parallel()
	fallback := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)

	cases := []struct {
		name    string
		path    string
		data    string
		want    []expectedIssue
		wantErr bool
	}{
		{
			name: "single object",
			path: "/virtual/tickets.json",
			data: `{"id":"single-1","title":"Single task","status":"doing","priority":"high","description":"body"}`,
			want: []expectedIssue{{
				ID: "single-1", Title: "Single task", Status: "in_progress", Priority: 1, Description: "body",
			}},
		},
		{
			name: "tasks envelope",
			path: "/virtual/tasks.json",
			data: "\n{\n  \"tasks\": [\n    {\"id\":\"env-1\",\"title\":\"Env one\",\"status\":\"todo\"},\n    {\"id\":\"env-2\",\"name\":\"Env two\",\"state\":\"done\",\"priority\":3}\n  ]\n}\n",
			want: []expectedIssue{
				{ID: "env-1", Title: "Env one", Status: "open", Priority: 2},
				{ID: "env-2", Title: "Env two", Status: "closed", Priority: 3},
			},
		},
		{
			name: "issues envelope",
			path: "/virtual/issues.json",
			data: `{"issues":[{"id":"iss-1","title":"Issue one","priority":"p0","labels":["a","b"]}]}`,
			want: []expectedIssue{{
				ID: "iss-1", Title: "Issue one", Status: "open", Priority: 0, Labels: []string{"a", "b"},
			}},
		},
		{
			name: "jsonl with blank lines",
			path: "/virtual/tasks.jsonl",
			data: "\n{\"id\":\"jsonl-1\",\"title\":\"Line one\",\"priority\":\"low\"}\n\n   \n{\"id\":\"jsonl-2\",\"title\":\"Line two\",\"status\":\"blocked\"}\n\n",
			want: []expectedIssue{
				{ID: "jsonl-1", Title: "Line one", Status: "open", Priority: 3},
				{ID: "jsonl-2", Title: "Line two", Status: "blocked", Priority: 2},
			},
		},
		{
			name: "whitespace-only input",
			path: "/virtual/blank.json",
			data: " \n\t\n \n",
			want: nil,
		},
		{
			name: "empty input",
			path: "/virtual/empty.json",
			data: "",
			want: nil,
		},
		{
			name: "single object falls back to stem id and title",
			path: "/virtual/backlog.json",
			data: `{"description":"Only body"}`,
			want: []expectedIssue{{
				ID: "backlog-1", Title: "backlog-1", Status: "open", Priority: 2, Description: "Only body",
			}},
		},
		{
			name:    "malformed single object errors",
			path:    "/virtual/bad.json",
			data:    `{"id":`,
			wantErr: true,
		},
		{
			name:    "malformed jsonl line errors",
			path:    "/virtual/bad.jsonl",
			data:    "{\"id\":\"a\"}\nnot-json\n{\"id\":\"b\"}\n",
			wantErr: true,
		},
		{
			name:    "non-object top-level errors",
			path:    "/virtual/scalar.json",
			data:    `"hello"`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			issues, err := ParseJSON(tc.path, []byte(tc.data), fallback)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseJSON(%s) succeeded, want error", tc.path)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseJSON(%s): %v", tc.path, err)
			}
			assertIssues(t, issues, tc.want)
			for i, issue := range issues {
				if !issue.CreatedAt.Equal(fallback) {
					t.Errorf("issue[%d].CreatedAt = %v, want fallback %v", i, issue.CreatedAt, fallback)
				}
				if !issue.UpdatedAt.Equal(fallback) {
					t.Errorf("issue[%d].UpdatedAt = %v, want fallback %v", i, issue.UpdatedAt, fallback)
				}
			}
		})
	}
}

func TestParseMarkdown_FrontmatterChecklistAndErrors(t *testing.T) {
	t.Parallel()
	fallback := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)

	cases := []struct {
		name    string
		path    string
		data    string
		want    []expectedIssue
		wantErr bool
	}{
		{
			name: "frontmatter fields and title win over body heading",
			path: "/virtual/ticket.md",
			data: "---\nid: fm-1\ntitle: Front Title\nstatus: in_progress\npriority: 1\ntype: feature\nlabels: [core, offline]\n---\n\nBody text.\n",
			want: []expectedIssue{{
				ID: "fm-1", Title: "Front Title", Status: "in_progress", Priority: 1,
				Type: "feature", Description: "Body text.", Labels: []string{"core", "offline"},
			}},
		},
		{
			name: "frontmatter without title falls back to body heading",
			path: "/virtual/heading.md",
			data: "---\nid: fm-2\nstatus: doing\npriority: \"3\"\n---\n# Heading Title\n\nDescription body.\n",
			want: []expectedIssue{{
				ID: "fm-2", Title: "Heading Title", Status: "in_progress", Priority: 3, Description: "Description body.",
			}},
		},
		{
			name: "frontmatter without title or heading falls back to id",
			path: "/virtual/no-heading.md",
			data: "---\nid: fm-3\n---\nBody only.\n",
			want: []expectedIssue{{
				ID: "fm-3", Title: "fm-3", Status: "open", Priority: 2, Description: "Body only.",
			}},
		},
		{
			name: "frontmatter without id falls back to stem",
			path: "/virtual/stem-file.md",
			data: "---\nstatus: closed\n---\n# Stem Heading\n",
			want: []expectedIssue{{
				ID: "stem-file", Title: "Stem Heading", Status: "closed", Priority: 2,
			}},
		},
		{
			name: "frontmatter closing delimiter at end of file",
			path: "/virtual/eof.md",
			data: "---\nid: eof-1\ntitle: EOF Ticket\n---",
			want: []expectedIssue{{
				ID: "eof-1", Title: "EOF Ticket", Status: "open", Priority: 2,
			}},
		},
		{
			name: "checklist markdown variants",
			path: "/virtual/checklist.md",
			data: "# Checklist\n- [ ] Open dash\n- [x] Closed lower dash\n- [X] Closed upper dash\n* [ ] Open star\n* [x] Closed lower star\n* [X] Closed upper star\n- [ ]\n- [ ]   \n* not a task\n",
			want: []expectedIssue{
				{ID: "checklist-1", Title: "Open dash", Status: "open", Priority: 2, Type: "task"},
				{ID: "checklist-2", Title: "Closed lower dash", Status: "closed", Priority: 2, Type: "task"},
				{ID: "checklist-3", Title: "Closed upper dash", Status: "closed", Priority: 2, Type: "task"},
				{ID: "checklist-4", Title: "Open star", Status: "open", Priority: 2, Type: "task"},
				{ID: "checklist-5", Title: "Closed lower star", Status: "closed", Priority: 2, Type: "task"},
				{ID: "checklist-6", Title: "Closed upper star", Status: "closed", Priority: 2, Type: "task"},
			},
		},
		{
			name:    "plain text with no tasks errors",
			path:    "/virtual/notes.md",
			data:    "Just notes.\nNo tasks here.\n",
			wantErr: true,
		},
		{
			name:    "malformed frontmatter without closing delimiter errors",
			path:    "/virtual/broken.md",
			data:    "---\nid: broken\ntitle: Broken\nBody without close.\n",
			wantErr: true,
		},
		{
			name:    "checklist with only blank titles errors",
			path:    "/virtual/empty-checklist.md",
			data:    "# TODO\n- [ ]\n- [x]   \n",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			issues, warnings, err := ParseMarkdown(tc.path, []byte(tc.data), fallback)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseMarkdown(%s) succeeded, want error", tc.path)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseMarkdown(%s): %v", tc.path, err)
			}
			if len(warnings) != 0 {
				t.Errorf("ParseMarkdown(%s) warnings = %v, want none", tc.path, warnings)
			}
			assertIssues(t, issues, tc.want)
			for i, issue := range issues {
				if !issue.CreatedAt.Equal(fallback) {
					t.Errorf("issue[%d].CreatedAt = %v, want fallback %v", i, issue.CreatedAt, fallback)
				}
				if !issue.UpdatedAt.Equal(fallback) {
					t.Errorf("issue[%d].UpdatedAt = %v, want fallback %v", i, issue.UpdatedAt, fallback)
				}
			}
		})
	}
}

func TestProvider_DuplicateIDsSkippedWithWarning(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		files     map[string]string
		wantTitle string
	}{
		{
			name: "duplicate across markdown files",
			files: map[string]string{
				".tickets/a.md": "---\nid: dup-1\ntitle: First\n---\n",
				".tickets/b.md": "---\nid: dup-1\ntitle: Second\n---\n",
			},
			wantTitle: "First",
		},
		{
			name: "duplicate within one json manifest",
			files: map[string]string{
				"tasks.json": `[{"id":"dup-1","title":"First"},{"id":"dup-1","title":"Second"}]`,
			},
			wantTitle: "First",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for rel, content := range tc.files {
				writeFixtureFile(t, dir, rel, content)
			}
			p := NewProvider(dir)
			snap, err := p.Snapshot(context.Background())
			if err != nil {
				t.Fatalf("Snapshot: %v", err)
			}
			if len(snap.Issues) != 1 {
				t.Fatalf("len(Issues) = %d, want 1: %+v", len(snap.Issues), snap.Issues)
			}
			if snap.Issues[0].ID != "dup-1" || snap.Issues[0].Title != tc.wantTitle {
				t.Fatalf("kept issue = %+v, want first dup-1 titled %q", snap.Issues[0], tc.wantTitle)
			}
			wantWarning := `duplicate task id "dup-1" skipped`
			if len(snap.Warnings) != 1 || snap.Warnings[0] != wantWarning {
				t.Fatalf("Warnings = %v, want [%q]", snap.Warnings, wantWarning)
			}
		})
	}
}

func TestProvider_ReadTaskNotFound(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFixtureFile(t, dir, "tasks.json", `[{"id":"known","title":"Known"}]`)
	p := NewProvider(dir)
	_, err := p.ReadTask(context.Background(), "missing")
	if err == nil {
		t.Fatal("ReadTask(missing) succeeded, want not-found error")
	}
	if !strings.Contains(err.Error(), `task "missing" not found`) {
		t.Fatalf("ReadTask(missing) err = %v, want not-found message", err)
	}
}

func TestProvider_FingerprintMissingAndFailures(t *testing.T) {
	t.Parallel()

	t.Run("empty source is ErrNoFingerprint", func(t *testing.T) {
		t.Parallel()
		_, err := NewProvider(t.TempDir()).Fingerprint(context.Background())
		if !errors.Is(err, core.ErrNoFingerprint) {
			t.Fatalf("Fingerprint err = %v, want ErrNoFingerprint", err)
		}
		if errors.Is(err, core.ErrFingerprintFailed) {
			t.Fatalf("Fingerprint err = %v, must not wrap ErrFingerprintFailed", err)
		}
	})

	t.Run("nonexistent source is ErrNoFingerprint", func(t *testing.T) {
		t.Parallel()
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		_, err := NewProvider(missing).Fingerprint(context.Background())
		if !errors.Is(err, core.ErrNoFingerprint) {
			t.Fatalf("Fingerprint err = %v, want ErrNoFingerprint", err)
		}
		if errors.Is(err, core.ErrFingerprintFailed) {
			t.Fatalf("Fingerprint err = %v, must not wrap ErrFingerprintFailed", err)
		}
	})

	t.Run("malformed path wraps ErrFingerprintFailed", func(t *testing.T) {
		t.Parallel()
		bad := filepath.Join(t.TempDir(), "bad\x00path")
		_, err := NewProvider(bad).Fingerprint(context.Background())
		if !errors.Is(err, core.ErrFingerprintFailed) {
			t.Fatalf("Fingerprint err = %v, want ErrFingerprintFailed", err)
		}
		if errors.Is(err, core.ErrNoFingerprint) {
			t.Fatalf("Fingerprint err = %v, must not be ErrNoFingerprint", err)
		}
	})

	t.Run("stat failure on discovered file wraps ErrFingerprintFailed", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		tickets := filepath.Join(dir, ".tickets")
		if err := os.MkdirAll(tickets, 0o755); err != nil {
			t.Fatal(err)
		}
		dangling := filepath.Join(tickets, "broken.md")
		if err := os.Symlink(filepath.Join(t.TempDir(), "gone.md"), dangling); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		_, err := NewProvider(dir).Fingerprint(context.Background())
		if !errors.Is(err, core.ErrFingerprintFailed) {
			t.Fatalf("Fingerprint err = %v, want ErrFingerprintFailed", err)
		}
		if errors.Is(err, core.ErrNoFingerprint) {
			t.Fatalf("Fingerprint err = %v, must not be ErrNoFingerprint", err)
		}
		if !strings.Contains(err.Error(), "broken.md") {
			t.Fatalf("Fingerprint err = %v, want failing file name in error", err)
		}
	})
}

func TestProvider_CancelledContext(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFixtureFile(t, dir, "tasks.json", `[{"id":"a","title":"A"}]`)
	p := NewProvider(dir)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	cases := []struct {
		name string
		call func() error
	}{
		{
			name: "Snapshot",
			call: func() error {
				_, err := p.Snapshot(ctx)
				return err
			},
		},
		{
			name: "Tasks",
			call: func() error {
				_, err := p.Tasks(ctx)
				return err
			},
		},
		{
			name: "ReadTask",
			call: func() error {
				_, err := p.ReadTask(ctx, "a")
				return err
			},
		},
		{
			name: "Fingerprint",
			call: func() error {
				_, err := p.Fingerprint(ctx)
				return err
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.call()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("%s err = %v, want context.Canceled", tc.name, err)
			}
		})
	}
}
