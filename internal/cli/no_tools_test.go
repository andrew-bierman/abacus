package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// With no add-on installed and an empty PATH, abacus is still useful: doctor
// exits 0, reports every add-on as not installed, and never errors on absence.
func TestDoctorWithNoToolsInstalled(t *testing.T) {
	home := t.TempDir()
	empty := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("PATH", empty)
	t.Setenv("ABACUS_TOOLS_DIR", filepath.Join(home, "tools"))
	var mods []core.Module
	for _, id := range core.KnownTools {
		mods = append(mods, &modtest.Fake{IDStr: id, Det: core.Detection{State: core.Absent, Detail: id + " was not found"}})
	}
	code, out, errOut := run(t, mods, "doctor", "--json")
	if code != core.ExitOK {
		t.Fatalf("doctor exit %d, stderr %q, out %s", code, errOut, out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	overview, _ := m["overview"].(map[string]any)
	addons, _ := overview["addons"].(map[string]any)
	if addons == nil {
		t.Fatalf("no overview.addons in %s", out)
	}
	if addons["total"] != float64(5) || addons["verified"] != float64(0) {
		t.Fatalf("addons = %v, want total 5 verified 0", addons)
	}
	if u, _ := addons["unusable"].([]any); len(u) != 5 {
		t.Fatalf("unusable = %v, want all five not installed", u)
	}
	// The human form says how to add one, and does not fail.
	code, out, _ = run(t, mods, "doctor")
	if code != core.ExitOK {
		t.Fatalf("human doctor exit %d", code)
	}
	if !strings.Contains(out, "abacus addon install") {
		t.Fatalf("human doctor does not say how to add a tool:\n%s", out)
	}
}

