package core_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A user-built tool that meets docs/tool-contract.md plugs in by config alone:
// point bd_path (or ABACUS_BD_BIN) at it and abacus uses it, no code change.
func TestExampleToolPlugsInByConfigOnly(t *testing.T) {
	src := filepath.Join("..", "..", "examples", "tools", "hello-tool.sh")
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "hello-tool")
	if err := os.WriteFile(tool, b, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ABACUS_BD_BIN", tool)
	f, detail := core.LocateFound("bd", tool, nil)
	if f.Bin != tool || f.Src != core.SourceOverride || detail != "" {
		t.Fatalf("LocateFound = %+v, %q", f, detail)
	}
	out, err := exec.Command(tool, "version", "--json").Output()
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Version    string `json:"version"`
		APIVersion int    `json:"api_version"`
	}
	if err := json.Unmarshal(out, &v); err != nil || v.Version == "" || v.APIVersion != 1 {
		t.Fatalf("version --json = %s, %v", out, err)
	}
	if out, err := exec.Command(tool, "doctor", "-json").Output(); err != nil {
		t.Fatal(err)
	} else if len(out) == 0 || out[0] != '[' {
		t.Fatalf("doctor -json = %s", out)
	}
}
