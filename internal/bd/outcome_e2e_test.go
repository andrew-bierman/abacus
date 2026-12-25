package bd

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// realTracker is a tracker the real bd made in a temp dir, with an isolated HOME. Skips without bd.
func realTracker(t *testing.T, prefix string) string {
	t.Helper()
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd is not installed")
	}
	home, proj := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", home+"/s")
	t.Setenv("XDG_CONFIG_HOME", home+"/c")
	t.Setenv("XDG_DATA_HOME", home+"/d")
	t.Setenv("BEADS_ACTOR", "abacus-test")
	t.Setenv("BEADS_DIR", "")
	for _, c := range [][]string{{"git", "init", "-q", "."}, {"bd", "init", "--non-interactive", "--quiet", "--skip-agents", "--skip-hooks", "--prefix=" + prefix}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = proj
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("cannot set up an isolated tracker (%v): %s", err, out)
		}
	}
	return proj
}

// The real bd saves a comment, fails to stage its export because git's index is locked, and exits 1.
func TestRealBdACommentSavedBeforeAFailedExportIsUnknown(t *testing.T) {
	proj := realTracker(t, "oc")
	t.Chdir(proj) // bd stages the export only from inside the repository
	ctx := context.Background()
	m := New(Options{Dir: proj})
	if d := m.Detect(ctx); d.State != core.Ready {
		t.Fatalf("detect %+v", d)
	}
	run := func(ch core.TaskChange) (core.TaskResult, error) {
		t.Helper()
		argv, err := m.BuildTaskArgv(ch)
		if err != nil {
			t.Fatal(err)
		}
		return m.RunTask(ctx, argv)
	}
	task, err := run(core.TaskChange{Op: core.TaskCreate, Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(proj, ".beads", "config.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := f.WriteString("\nexport.auto: true\nexport.git-add: true\nexport.interval: 1ms\n")
	if err := errors.Join(werr, f.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".git", "index.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(core.TaskChange{Op: core.TaskAddComment, ID: task.ID, Text: "once"}); !errors.Is(err, core.ErrOutcomeUnknown) || !strings.Contains(err.Error(), "comments before retrying") {
		t.Fatalf("comment: %v", err)
	}
	s, err := m.Snapshot(ctx)
	if err != nil || len(s.Issues) != 1 || len(s.Issues[0].Comments) != 1 {
		t.Fatalf("the comment is there: %+v %v", s.Issues, err)
	}
}
