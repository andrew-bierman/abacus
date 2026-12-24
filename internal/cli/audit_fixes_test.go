package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/demo"
)

// A flag given with an empty value is acted on or refused, never dropped.
func TestAnEmptyFlagIsNotAMissingOne(t *testing.T) {
	code, out, errs, _ := runIn(t, "", []core.Module{demo.NewTasks()}, "tasks", "update", "ac-12", "--description", "", "--dry-run")
	if code != 0 || !strings.Contains(out, "--description=") || !strings.Contains(out, "description: cleared") {
		t.Errorf("clear: %d %s %s", code, out, errs)
	}
	for _, args := range [][]string{
		{"tasks", "update", "ac-12", "--priority", "", "--title", "x"},
		{"tasks", "update", "ac-12", "--title", "", "--priority", "1"},
		{"tasks", "update", "ac-12", "--status", "", "--priority", "1"},
		{"tasks", "create", "--title", "x", "--priority", ""},
	} {
		code, _, errs, _ := runIn(t, "", []core.Module{demo.NewTasks()}, append(args, "--dry-run")...)
		if code != core.ExitUsage || !strings.Contains(errs, "needs a value") {
			t.Errorf("%q: %d %s", args, code, errs)
		}
	}
}

// A one-domain command does not detect the tools of the others, so a slow one cannot hold it up.
func TestADomainCommandDetectsOnlyItsOwnTools(t *testing.T) {
	other := &modtest.Fake{IDStr: "rex", Det: core.Detection{State: core.Ready}}
	for _, args := range [][]string{{"tasks"}, {"tasks", "close", "ac-12", "--dry-run"}, {"tasks", "label", "add", "ac-12", "ui", "--dry-run"}} {
		if code, _, errs, _ := runIn(t, "", []core.Module{demo.NewTasks(), other}, args...); code != 0 || other.DetectCalls != 0 {
			t.Errorf("%q: exit %d, %d detections of another tool\n%s", args, code, other.DetectCalls, errs)
		}
	}
}

func TestConfigSetSavesTheTrackersOwnFolder(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "docs")
	for _, d := range []string{sub, filepath.Join(root, ".beads")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if code, _, errs, _ := runIn(t, "", nil, "config", "set", "tracker_dir", sub); code != 0 || !strings.Contains(errs, "is inside the tracker at "+root) {
		t.Fatalf("%d %s", code, errs)
	}
	if _, out, _, _ := runIn(t, "", nil, "config", "get", "tracker_dir"); strings.TrimSpace(out) != root {
		t.Fatalf("saved %q, want %q", out, root)
	}
}

// halfDoneBd is a tracker whose init made the workspace but could not finish the rest.
type halfDoneBd struct{ *timeoutBd }

func (halfDoneBd) RunTask(context.Context, []string) (core.TaskResult, error) {
	return core.TaskResult{}, core.AppliedMismatch("created, but could not be remembered")
}

// A step that was written but not wholly as asked is named by code in the JSON answer.
func TestSetupJSONNamesAPartlyAppliedStep(t *testing.T) {
	root := t.TempDir()
	t.Chdir(t.TempDir())
	bd := halfDoneBd{&timeoutBd{Fake: ready("bd"), ws: filepath.Join(root, "ws")}}
	cfg := core.ConfigStore{Path: filepath.Join(root, "config.json")}
	var o, e bytes.Buffer
	code := cli.Run([]string{"setup", "--json", "--yes"}, cli.Deps{Out: &o, Err: &e, Version: "t", Config: cfg, Audit: &memAudit{},
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(bd) },
		Setup: func(en []core.Entry) *core.Setup {
			return core.NewSetup(en, core.SetupOptions{Config: cfg, Workspace: bd.ws, Audit: &memAudit{}})
		}})
	var d core.SetupReport
	if err := json.Unmarshal(o.Bytes(), &d); err != nil || code != core.ExitFail || d.Error == nil || d.Error.Code != core.CodeAppliedMismatch {
		t.Fatalf("%d %v\n%s%s", code, err, o.String(), e.String())
	}
}
