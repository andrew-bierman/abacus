package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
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
	if u, _ := addons["unusable"].([]any); len(u) != 0 {
		t.Fatalf("unusable = %v, want none: absent tools nobody configured are not unusable", u)
	}
	if ni, _ := addons["not_installed"].([]any); len(ni) != 5 {
		t.Fatalf("not_installed = %v, want all five", ni)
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

// With no add-on installed and an empty PATH, a custom-command probe from
// config.toml still runs: abacus is useful with none of the bundled tools.
func TestCustomCommandProbeWithNoToolsInstalled(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("needs /bin/sh")
	}
	home := t.TempDir()
	empty := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("PATH", empty)
	t.Setenv("ABACUS_TOOLS_DIR", filepath.Join(home, "tools"))
	cfg := filepath.Join(home, "config.toml")
	script := `printf '%s' '{"schema":"abacus.quota.v1","collected_at":"2026-12-30T00:00:00Z","entries":[{"provider":"custom","account":"mine","windows":[]}]}'`
	toml := "version = 1\n\n[[probes]]\nname = \"custom\"\ncontract = \"abacus.quota.v1\"\ncmd = [\"/bin/sh\", \"-c\", " + strconv.Quote(script) + "]\n"
	if err := os.WriteFile(cfg, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, nil, "probe", "test", "custom", "--config", cfg)
	if code != core.ExitOK || !strings.Contains(out, "PASS custom") {
		t.Fatalf("probe test code=%d out=%q err=%q", code, out, errOut)
	}
}
