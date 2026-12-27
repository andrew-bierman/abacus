package bd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// needRealBd is the gate of every test that runs the real bd: it skips when bd is not installed, or when a folder
// above the test's temp directories holds a .beads folder. bd looks for its tracker upwards, whatever HOME says, so
// there a command that runs before (or after a failed) `bd init` would read or write somebody's own tracker. It leaves
// the test in an empty temp directory, so no bd command runs from the repository either.
func needRealBd(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd is not installed")
	}
	dir := t.TempDir() // every t.TempDir of a test has the same parent
	if above := beadsAbove(t, dir); above != "" {
		t.Skipf("%s is above the temp directory: bd could reach that tracker (set TMPDIR and GOTMPDIR outside it)", above)
	}
	t.Chdir(dir)
}

// beadsAbove is the nearest .beads at or above dir, by the path given and by the one its links resolve to, or "".
func beadsAbove(t *testing.T, dir string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dir, real} {
		for {
			p := filepath.Join(d, ".beads")
			if _, err := os.Lstat(p); !os.IsNotExist(err) { // one that cannot be looked at counts as there
				return p
			}
			up := filepath.Dir(d)
			if up == d {
				break
			}
			d = up
		}
	}
	return ""
}

// Below a folder that holds a .beads, the tests of the real bd never start it. They run here in a child process with
// a fake bd that records each start.
func TestTheRealBdTestsNeverStartBdBelowAnotherTracker(t *testing.T) {
	if !core.UnixSafeguardsAvailable {
		t.Skip("the fake bd is a shell script")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, parentTracker := range []bool{true, false} {
		root := t.TempDir()
		if !parentTracker && beadsAbove(t, root) != "" {
			continue // the control needs a temp directory with no tracker above it
		}
		bin, tmp, log := filepath.Join(root, "bin"), filepath.Join(root, "tmp"), filepath.Join(root, "started")
		dirs := []string{bin, tmp}
		if parentTracker {
			dirs = append(dirs, filepath.Join(root, ".beads"))
		}
		for _, d := range dirs {
			if err := os.Mkdir(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(bin, "bd"), []byte("#!/bin/sh\necho \"$PWD: $*\" >> '"+log+"'\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self, "-test.run=^TestRealBd", "-test.v")
		cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "GOTMPDIR="+tmp, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, _ := cmd.CombinedOutput() // the control's tests fail on the fake: only what was started counts
		if n := strings.Count(string(out), "=== RUN"); n < 5 {
			t.Fatalf("%d tests of the real bd ran:\n%s", n, out)
		}
		started, _ := os.ReadFile(log)
		if parentTracker && strings.Count(string(out), filepath.Join(root, ".beads")+" is above") < 5 {
			t.Errorf("not every test skipped for the tracker above it:\n%s", out)
		}
		if (len(started) > 0) == parentTracker {
			t.Errorf("a tracker above: %v; bd was started by:\n%s\n%s", parentTracker, started, out)
		}
	}
}
