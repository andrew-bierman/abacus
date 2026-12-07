package bd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func exportFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "taskview", "testdata", "export.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSnapshotRunsExactlyTheAllowlistedExportRead(t *testing.T) {
	f := &fakeRun{resp: map[string]string{
		"-C /trk --readonly version --json": verJSON,
		"-C /trk --readonly export":         exportFixture(t),
	}}
	m := mod(f, Options{Dir: "/trk"})
	m.Detect(context.Background())
	snap, err := m.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Issues) != 9 || snap.Tracker != "trk" || snap.ReadAt.IsZero() || len(snap.Warnings) != 0 {
		t.Fatalf("snapshot: %d issues, tracker %q, warnings %v", len(snap.Issues), snap.Tracker, snap.Warnings)
	}
	if got := f.calls[len(f.calls)-1]; got != "-C /trk --readonly export" {
		t.Fatalf("argv = %q", got)
	}
	var _ core.TaskSource = m
}

func TestSnapshotWithoutADirNamesNoTracker(t *testing.T) {
	// The repository now carries its own .beads, so run from an empty directory: the test is about
	// a working directory with no tracker at or above it.
	f := &fakeRun{resp: map[string]string{"--readonly version --json": verJSON, "--readonly export": exportFixture(t)}}
	t.Chdir(t.TempDir())
	m := mod(f, Options{})
	m.Detect(context.Background())
	snap, err := m.Snapshot(context.Background())
	if err == nil || snap.Tracker != "" {
		t.Fatalf("tracker %q err %v: with no tracker the snapshot is refused", snap.Tracker, err)
	}
	if got := f.calls[len(f.calls)-1]; strings.Contains(got, "export") {
		t.Fatalf("bd export ran with no tracker: %q", got)
	}
}

func TestSnapshotFailuresAreDistinguished(t *testing.T) {
	cases := []struct {
		name string
		set  func(*fakeRun)
		want string
	}{
		{"timeout", func(f *fakeRun) { f.errs = map[string]error{"--readonly export": core.ErrTimedOut} }, "timed out"},
		{"too large", func(f *fakeRun) { f.errs = map[string]error{"--readonly export": core.ErrOutputTooLarge} }, "larger than 64 MiB"},
		{"cannot run", func(f *fakeRun) { f.errs = map[string]error{"--readonly export": errors.New("boom")} }, "could not run"},
		{"no tracker", func(f *fakeRun) { f.exit = map[string]int{"--readonly export": 1}; f.resp["--readonly export"] = "" }, "exited 1"},
		{"garbled", func(f *fakeRun) { f.resp["--readonly export"] = `{"id":"a-1"}` + "\n{oops" }, "unreadable record"},
	}
	for _, c := range cases {
		f := newFake()
		f.resp["--readonly export"] = exportFixture(t)
		c.set(f)
		m := mod(f, Options{})
		m.Detect(context.Background())
		_, err := m.Snapshot(context.Background())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		if c.name == "timeout" && !errors.Is(err, core.ErrTimedOut) {
			t.Errorf("a timeout stays typed so the view can back off: %v", err)
		}
	}
}

func TestAWriteArgvIsRefusedOnTheReadPath(t *testing.T) {
	f := newFake()
	m := mod(f, Options{})
	for _, a := range [][]string{{"close", "tt-1", "--json"}, {"update", "tt-1", "--json", "--title=x"}, {"--readonly", "export", "--all"}, {"export"}} {
		before := len(f.calls)
		if _, _, err := m.read(context.Background(), a); err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("%v: %v", a, err)
		}
		if len(f.calls) != before {
			t.Errorf("%v reached the runner", a)
		}
	}
}

func TestTheDefaultRunnerBoundsTheSnapshotRead(t *testing.T) {
	r, ok := New(Options{}).o.ExportRunner.(core.ExecRunner)
	if !ok || r.MaxOut != ExportMaxOut || r.Timeout != exportTimeout {
		t.Fatalf("the export runner must cap stdout and have the long deadline: %+v", r)
	}
}

// The header names the project the list really reads: the directory that holds the tracker, which
// may be above the configured or working directory.
func TestSnapshotNamesTheDirectoryThatHoldsTheTracker(t *testing.T) {
	fx := exportFixture(t) // before the chdir below: the path is relative
	proj := filepath.Join(t.TempDir(), "fleet-proj")
	deep := filepath.Join(proj, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fakeRun{resp: map[string]string{"-C " + deep + " --readonly version --json": verJSON, "-C " + deep + " --readonly export": fx}}
	m := mod(f, Options{Dir: deep})
	m.Detect(context.Background())
	snap, err := m.Snapshot(context.Background())
	if err != nil || snap.Tracker != "fleet-proj" {
		t.Fatalf("tracker %q err %v, want fleet-proj", snap.Tracker, err)
	}
	if snap.Root != proj { // per-project state is keyed on the absolute root, never the folder name
		t.Errorf("root %q, want %q", snap.Root, proj)
	}
	t.Chdir(deep) // no configured directory: bd resolves it from the working directory
	f2 := &fakeRun{resp: map[string]string{"--readonly version --json": verJSON, "--readonly export": fx}}
	m2 := mod(f2, Options{})
	m2.Detect(context.Background())
	if snap, err := m2.Snapshot(context.Background()); err != nil || snap.Tracker != "fleet-proj" {
		t.Fatalf("from the working directory: %q %v", snap.Tracker, err)
	} else if !filepath.IsAbs(snap.Root) || filepath.Base(snap.Root) != "fleet-proj" {
		t.Errorf("root from the working directory: %q", snap.Root)
	}
}

// SourceFor reads each project with its own -C directory, with the allowlisted read-only export, and refuses a
// directory that is no longer a tracker.
func TestSourceForReadsEachProjectWithItsOwnDirectory(t *testing.T) {
	mk := func(name string) core.Project {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return core.Project{Name: name, Dir: dir, Source: "root"}
	}
	a, b := mk("alpha"), mk("beta")
	f := &fakeRun{resp: map[string]string{
		"--readonly version --json":          verJSON,
		"-C " + a.Dir + " --readonly export": exportFixture(t),
		"-C " + b.Dir + " --readonly export": exportFixture(t),
	}}
	m := mod(f, Options{Dir: "/elsewhere"})
	m.Detect(context.Background())
	for _, p := range []core.Project{a, b} {
		snap, err := m.SourceFor(p).Snapshot(context.Background())
		if err != nil || snap.Tracker != p.Name || len(snap.Issues) != 9 {
			t.Fatalf("%s: tracker %q, %d issues, %v", p.Name, snap.Tracker, len(snap.Issues), err)
		}
	}
	if got := f.calls[len(f.calls)-1]; got != "-C "+b.Dir+" --readonly export" {
		t.Errorf("last argv %q", got)
	}
	if err := os.Remove(filepath.Join(a.Dir, ".beads", "metadata.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SourceFor(a).Snapshot(context.Background()); err == nil {
		t.Error("a directory that stopped being a tracker must be refused")
	}
}
