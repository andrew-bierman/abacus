package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func runPackCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := cli.Run(args, cli.Deps{Out: &out, Err: &errBuf, Version: "test"})
	return code, out.String(), errBuf.String()
}

func TestPackListAndShowJSON(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"name":"demo","tracker":"files","addons":["tk"]}`), 0o600)
	t.Setenv("ABACUS_PACKS_DIR", root)
	code, out, _ := runPackCLI(t, "pack", "list", "--json")
	if code != 0 {
		t.Fatalf("list --json code=%d out=%q", code, out)
	}
	var names []string
	if err := json.Unmarshal([]byte(out), &names); err != nil || len(names) != 1 || names[0] != "demo" {
		t.Fatalf("list --json: %q %v", out, err)
	}
	code, out, _ = runPackCLI(t, "pack", "show", "demo", "--json")
	if code != 0 {
		t.Fatalf("show --json code=%d out=%q", code, out)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || m["name"] != "demo" {
		t.Fatalf("show --json: %q %v", out, err)
	}
}

func TestPackBadArgsAreUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"pack"},
		{"pack", "show"},
		{"pack", "show", "demo", "--bogus"},
		{"pack", "install", "demo", "--jsonn"},
		{"pack", "install", "demo", "--yes", "extra"},
		{"pack", "remove"},
		{"pack", "frobnicate"},
	} {
		if code, _, _ := runPackCLI(t, args...); code != core.ExitUsage {
			t.Errorf("%v: code=%d, want %d (usage)", args, code, core.ExitUsage)
		}
	}
}

func TestPackInstallPreviewAndRemoveJSON(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"name":"demo","tracker":"files"}`), 0o600)
	t.Setenv("ABACUS_PACKS_DIR", root)
	// Preview only: no --yes, no install, --json reports installed:false.
	code, out, _ := runPackCLI(t, "pack", "install", "demo", "--json")
	if code != 0 {
		t.Fatalf("preview code=%d out=%q", code, out)
	}
	var preview map[string]any
	if err := json.Unmarshal([]byte(out), &preview); err != nil || preview["installed"] != false {
		t.Fatalf("preview json: %q %v", out, err)
	}
	// --yes installs (no add-ons/config/lambe: just a receipt).
	code, out, _ = runPackCLI(t, "pack", "install", "demo", "--yes", "--json")
	if code != 0 {
		t.Fatalf("install code=%d out=%q", code, out)
	}
	var receipt map[string]any
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt["name"] != "demo" {
		t.Fatalf("install json: %q %v", out, err)
	}
	code, out, _ = runPackCLI(t, "pack", "remove", "demo", "--json")
	if code != 0 {
		t.Fatalf("remove code=%d out=%q", code, out)
	}
	var removed map[string]any
	if err := json.Unmarshal([]byte(out), &removed); err != nil || removed["removed"] != true {
		t.Fatalf("remove json: %q %v", out, err)
	}
}
