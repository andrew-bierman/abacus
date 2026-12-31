package core_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// With a .beads workspace at or above the working directory and no bd
// resolvable, Tasks (and the doctor headline, which reads the same
// sentence) point at `abacus addon install bd`, not `abacus setup`.
func TestTasksWithBeadsWorkspaceSaysAddonInstallBd(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(ws)
	for _, s := range []string{
		core.DomainProblem(core.DomainTasks, ""),
		core.HowToConnectFor(core.DomainTasks),
		core.HowToConnectInsights(),
	} {
		if !strings.Contains(s, "abacus addon install bd") {
			t.Errorf("%q does not say `abacus addon install bd`", s)
		}
		if strings.Contains(s, "run abacus setup") {
			t.Errorf("%q still says run abacus setup", s)
		}
	}
}

// With a .beads workspace and no bd resolved, the doctor headline (not just
// the Tasks wording) points at `abacus addon install bd`.
func TestDoctorHeadlineWithBeadsWorkspaceSaysAddonInstallBd(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(ws)
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}}
	o := core.BuildOverview(context.Background(), []core.Entry{{Module: bd, Detection: core.Detection{State: core.Absent, Detail: "bd was not found"}}})
	if !strings.Contains(o.Headline, "abacus addon install bd") {
		t.Errorf("headline %q does not say `abacus addon install bd`", o.Headline)
	}
	if strings.Contains(o.Headline, "run abacus setup") {
		t.Errorf("headline %q still says run abacus setup", o.Headline)
	}
}

// Without a .beads workspace, the setup wording is unchanged.
func TestTasksWithoutBeadsWorkspaceStillSaysSetup(t *testing.T) {
	t.Chdir(t.TempDir())
	if got := core.DomainProblem(core.DomainTasks, ""); got != "Tasks need a tracker; run abacus setup." {
		t.Errorf("DomainProblem = %q", got)
	}
	if got := core.HowToConnectInsights(); got != "Graph insights need a tracker; run abacus setup." {
		t.Errorf("HowToConnectInsights = %q", got)
	}
}
