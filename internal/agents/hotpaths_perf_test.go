package agents

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestParseDirtyAndDirtyArgvFastPaths(t *testing.T) {
	t.Parallel()
	out := []byte("?? untracked.go\nA  staged.go\n M modified.go\nMA both.go\n!! ignored.log\n D deleted.go\nR  old -> new\nx\n")
	got := parseDirty(out)
	if got.Added != 3 || got.Modified != 3 {
		t.Fatalf("parseDirty = %+v, want Added=3 Modified=3", got)
	}

	// Empty filterKeys takes the zero-regex fast path.
	argv, ok := dirtyArgv("/repo", []byte("  \n\t "))
	if !ok {
		t.Fatal("dirtyArgv(empty) returned ok=false")
	}
	want := []string{
		"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.attributesFile=/dev/null",
		"-C", "/repo", "status", "--porcelain=v1", "--ignore-submodules=all",
	}
	if !slices.Equal(argv, want) {
		t.Fatalf("dirtyArgv(empty) = %v, want %v", argv, want)
	}

	// Non-empty valid filters neutralize clean/smudge/process/required once per filter name.
	argv2, ok := dirtyArgv("/repo", []byte("filter.lfs.clean\nfilter.lfs.smudge\n"))
	if !ok {
		t.Fatal("dirtyArgv(lfs) returned ok=false")
	}
	if !slices.Contains(argv2, "filter.lfs.process=") || !slices.Contains(argv2, "filter.lfs.required=false") {
		t.Fatalf("dirtyArgv(lfs) missing neutralized keys: %v", argv2)
	}

	// Hostile filter key is rejected fail-closed.
	if _, ok := dirtyArgv("/repo", []byte("filter.bad space.clean\n")); ok {
		t.Fatal("dirtyArgv accepted unsafe filter name")
	}
}

func TestReadSmallAndReadBoundedSizedHints(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"repo/.git/HEAD": &fstest.MapFile{Data: []byte("ref: refs/heads/main\n")},
		"empty":          &fstest.MapFile{Data: nil},
		"exact":          &fstest.MapFile{Data: []byte(strings.Repeat("a", 128))},
		"oversize":       &fstest.MapFile{Data: []byte(strings.Repeat("b", 129))},
	}

	repo, branch, wt := gitInfo(fsys, "/repo")
	if repo != "repo" || branch != "main" || wt != "" {
		t.Fatalf("gitInfo = (%q, %q, %q), want (repo, main, \"\")", repo, branch, wt)
	}
	if b, err := readSmall(fsys, "empty"); err != nil || len(b) != 0 {
		t.Fatalf("readSmall(empty) = (%q, %v), want empty", b, err)
	}
	if b, err := readBounded(fsys, "exact", 128); err != nil || len(b) != 128 {
		t.Fatalf("readBounded(exact) = (len=%d, %v), want 128", len(b), err)
	}
	if _, err := readBounded(fsys, "oversize", 128); err == nil {
		t.Fatal("readBounded(oversize) succeeded, want error")
	}
}

func TestKeepEnvAndHarnessIDAndOpenCodeModelFastPaths(t *testing.T) {
	t.Parallel()
	gotEnv := keepEnv([]string{"SECRET_TOKEN=xyz", "HOME=/home/u", "PATH=/bin", "UNRELATED=1", "USER=u"})
	if !slices.Equal(gotEnv, []string{"HOME=/home/u", "PATH=/bin", "USER=u"}) {
		t.Fatalf("keepEnv = %v", gotEnv)
	}
	if keepEnv(nil) != nil {
		t.Fatal("keepEnv(nil) must return nil")
	}

	for in, want := range map[string]string{
		"claude": core.HarnessClaude,
		"Claude": core.HarnessClaude,
		"codex":  core.HarnessCodex,
		"CODEX":  core.HarnessCodex,
		"gemini": core.HarnessGemini,
		"Custom": "custom",
	} {
		if got := harnessID(in); got != want {
			t.Errorf("harnessID(%q) = %q, want %q", in, got, want)
		}
	}

	for in, want := range map[string]string{
		"":                                     "",
		"  anthropic/claude-opus-4  ":          "anthropic/claude-opus-4",
		`{"id":"gpt-5","providerID":"openai"}`: "openai/gpt-5",
		`{"id":"local-model"}`:                 "local-model",
		`{not-json`:                            "{not-json",
	} {
		if got := openCodeModel(in); got != want {
			t.Errorf("openCodeModel(%q) = %q, want %q", in, got, want)
		}
	}
}
