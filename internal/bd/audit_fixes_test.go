package bd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// bd that exited 0 while something it started held its output may have written: never "not applied".
func TestAWriteWhoseOutputWasHeldOpenIsUnknown(t *testing.T) {
	held := fmt.Errorf("run: %w", exec.ErrWaitDelay)
	_, err, _ := runClose(t, "", -1, held)
	if !errors.Is(err, core.ErrOutcomeUnknown) || strings.Contains(core.DescribeWriteError(err), "not applied") {
		t.Errorf("close: %v", err)
	}
	ws := filepath.Join(t.TempDir(), "workspace")
	m := New(Options{InitDir: ws, LookPath: found, InitRunner: func(string) core.Runner { return &errRunner{err: held} }})
	m.SetFound(core.Found{Bin: "/fake/bd"})
	argv, _ := m.BuildTaskArgv(core.TaskChange{Op: core.TaskInit, Dir: ws})
	if _, err := m.RunTask(context.Background(), argv); !errors.Is(err, core.ErrOutcomeUnknown) || !strings.Contains(err.Error(), ws) {
		t.Errorf("init: %v", err)
	}
}

// A workspace that was created but could not be remembered was created: the wording says so.
func TestAnInitThatCannotBeRememberedIsNotCalledNotApplied(t *testing.T) {
	m, _, _ := initModule(t, &dirRunner{makeTracker: true}, nil)
	m.o.OnInit = func(string) error { return errors.New("disk full") }
	argv, err := m.BuildTaskArgv(core.TaskChange{Op: core.TaskInit, Dir: m.o.InitDir})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.RunTask(context.Background(), argv)
	if got := core.DescribeWriteError(err); !errors.Is(err, core.ErrAppliedMismatch) || strings.Contains(got, "not applied") || !strings.Contains(got, "disk full") {
		t.Fatalf("%q", got)
	}
}

// splitRun answers each read with its own stdout, stderr and exit code.
type splitRun map[string]struct {
	out, errOut string
	exit        int
}

func (s splitRun) Run(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	out, _, exit, err := s.RunSplit(ctx, name, args...)
	return out, exit, err
}

func (s splitRun) RunSplit(_ context.Context, _ string, args ...string) ([]byte, []byte, int, error) {
	for k, r := range s {
		if slices.Contains(args, k) {
			return []byte(r.out), []byte(r.errOut), r.exit, nil
		}
	}
	return nil, nil, -1, fmt.Errorf("unexpected argv %q", args)
}

func splitMod(s splitRun, dir string) *Module {
	m := New(Options{Runner: s, LookPath: found, Dir: dir})
	m.SetFound(core.Found{Bin: "/fake/bd"})
	return m
}

// A tracker that is there but cannot be read says why, in bd's words; the no-tracker hint is only for none.
func TestAFailedStatusSaysWhyWhenTheTrackerIsThere(t *testing.T) {
	r := splitRun{"status": {errOut: "Error: database is locked by another process\n", exit: 1}}
	dir := trackerDir(t)
	if _, err := splitMod(r, dir).Tasks(context.Background()); err == nil || !strings.Contains(err.Error(), "database is locked") || strings.Contains(err.Error(), "no tracker found") {
		t.Errorf("tracker there: %v", err)
	}
	r["status"] = struct {
		out, errOut string
		exit        int
	}{errOut: `{"error":"schema is newer than this bd"}`, exit: 1}
	if _, err := splitMod(r, dir).Tasks(context.Background()); err == nil || !strings.Contains(err.Error(), "schema is newer") {
		t.Errorf("json error: %v", err)
	}
}

// A list that fails keeps the counts that were read, and says why the recent tasks are missing.
func TestAFailedListKeepsTheCounts(t *testing.T) {
	m := splitMod(splitRun{"status": {out: statusJSON}, "list": {errOut: "Error: out of memory\n", exit: 1}}, trackerDir(t))
	r, err := m.Tasks(context.Background())
	if err != nil || r.Counts.Total != 5 || !strings.Contains(r.Reason, "out of memory") {
		t.Fatalf("%+v %v", r, err)
	}
	partial := core.DomainsReport{Tasks: core.TasksReport{Header: core.Header{State: core.Degraded, Reason: r.Reason, Summary: "5 tasks"}}}
	for _, c := range [][]core.Check{m.Doctor(context.Background()), m.DoctorWith(context.Background(), partial)} {
		if c[0].Status != core.StatusWarn || c[0].Fix != "" { // the tracker is here: nothing to point elsewhere
			t.Errorf("doctor: %+v", c)
		}
	}
}

// A saved folder inside a tracker is not a tracker that went missing, and the way out names the tracker.
func TestASavedFolderInsideATrackerNamesTheTracker(t *testing.T) {
	t.Chdir(t.TempDir())
	root := trackerDir(t)
	sub := filepath.Join(root, "docs")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for missing, want := range map[string]string{sub: "tracker_dir " + root, filepath.Join(root, "gone"): "Restore it"} {
		m := New(Options{Runner: splitRun{}, LookPath: found, ConfigMissing: missing})
		if nc := m.configMissing(); nc == nil || !strings.Contains(nc.HowToConnect, want) {
			t.Errorf("%s: %+v", missing, nc)
		}
	}
}

// An update can clear the description; nothing else about the allowlist opens up.
func TestClearingADescriptionReachesBd(t *testing.T) {
	argv, err := TaskArgv(core.TaskChange{Op: core.TaskUpdate, ID: "tt-1", ClearDescription: true}, "", "")
	if err != nil || strings.Join(argv, " ") != "bd update tt-1 --json --description=" {
		t.Fatalf("%q %v", argv, err)
	}
	if writeAllowed([]string{"update", "tt-1", "--json", "--title="}, "") {
		t.Fatal("an empty title must stay refused")
	}
}

// trackerDir is a folder that holds a tracker, as far as abacus looks.
func trackerDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}
