package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

func addonRegistry() []core.Module {
	var mods []core.Module
	for _, id := range core.KnownTools {
		det := core.Detection{State: core.Ready, Version: "1.0.0", Source: core.SourceAddon, Path: "/cache/" + id}
		if id == "lambe" {
			det = core.Detection{State: core.Absent, Detail: "lambe was not found", Configured: true}
		}
		if id == "bd" {
			mods = append(mods, newTaskMod2(det))
			continue
		}
		mods = append(mods, &modtest.Fake{IDStr: id, Det: det})
	}
	return mods
}

func newTaskMod2(det core.Detection) *taskMod {
	return &taskMod{Fake: &modtest.Fake{IDStr: "bd", Det: det}}
}

func runAddon(t *testing.T, mods []core.Module, args ...string) string {
	t.Helper()
	var o, e bytes.Buffer
	cli.Run(args, cli.Deps{Out: &o, Err: &e, Version: "1.2.3",
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(mods...) }})
	return o.String()
}

func TestDoctorSaysHowToAddAMissingAddon(t *testing.T) {
	out := runAddon(t, addonRegistry(), "doctor")
	for _, want := range []string{
		"abacus addon install lambe",
		"Add-ons: 4 of 5 ready; 1 not installed (lambe)",
		"lambe        unavailable",
		"bd           addon",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestVersionSaysTheAddonsLine(t *testing.T) {
	out := runAddon(t, addonRegistry(), "version")
	if !strings.Contains(out, "Add-ons: 4 of 5 ready; 1 not installed (lambe)") || !strings.Contains(out, "lambe        unavailable") {
		t.Errorf("%s", out)
	}
}

func TestAddonListInstallRemove(t *testing.T) {
	var o, e bytes.Buffer
	d := cli.Deps{Out: &o, Err: &e, Version: "1.2.3",
		AddonList: func() []core.AddonStatus {
			return []core.AddonStatus{
				{Name: "bd", Version: "1.3.4", Installed: true, Source: "addon", Path: "/tools/bd"},
				{Name: "lambe", Version: "0.25.2"},
			}
		},
		InstallAddon: func(ctx context.Context, name string) (string, error) {
			return "/tools/" + name, nil
		},
		RemoveAddon: func(name string) (bool, error) { return name == "bd", nil },
	}
	if code := cli.Run([]string{"addon", "list"}, d); code != 0 || !strings.Contains(o.String(), "bd") || !strings.Contains(o.String(), "lambe") {
		t.Fatalf("list code=%d out=%q err=%q", code, o.String(), e.String())
	}
	o.Reset()
	if code := cli.Run([]string{"addon", "install", "lambe"}, d); code != 0 || !strings.Contains(o.String(), "lambe installed: /tools/lambe") {
		t.Fatalf("install code=%d out=%q err=%q", code, o.String(), e.String())
	}
	o.Reset()
	if code := cli.Run([]string{"addon", "remove", "bd"}, d); code != 0 || !strings.Contains(o.String(), "bd removed") {
		t.Fatalf("remove code=%d out=%q err=%q", code, o.String(), e.String())
	}
	o.Reset()
	if code := cli.Run([]string{"addon", "install"}, d); code != 2 {
		t.Fatalf("install without name code=%d", code)
	}
}

// board has no upstream release binary: install prints the pinned npm command, exit 0.
func TestAddonInstallBoardPrintsNpmCommand(t *testing.T) {
	var o, e bytes.Buffer
	d := cli.Deps{Out: &o, Err: &e, Version: "1.2.3"}
	if code := cli.Run([]string{"addon", "install", "board"}, d); code != 0 || !strings.Contains(o.String(), "npm install -g @vercel/board@0.54.0") {
		t.Fatalf("code=%d out=%q err=%q", code, o.String(), e.String())
	}
}
