package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/app"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// A user-built tool that meets docs/tool-contract.md plugs in by config alone:
// set bd_path in the global settings file and the real `abacus doctor` and
// `abacus tasks` commands use it, with no code change and no abacus change.
// This goes through app.Build and cli.Run, not by exec'ing the script directly.
func TestExampleToolPlugsInByConfigThroughRealCommands(t *testing.T) {
	home := t.TempDir()
	empty := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", empty)
	t.Setenv("ABACUS_BD_BIN", "")
	t.Setenv("ABACUS_BD_DIR", "")
	t.Setenv("ABACUS_TOOLS_DIR", filepath.Join(home, "tools"))

	// Copy the committed example into an isolated dir, as a user would.
	src := filepath.Join("..", "..", "examples", "tools", "hello-tool.sh")
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(home, "hello-tool")
	if err := os.WriteFile(tool, b, 0o700); err != nil {
		t.Fatal(err)
	}
	// A tracker dir: .beads/metadata.json is what makes it a tracker.
	tracker := filepath.Join(home, "tracker")
	if err := os.MkdirAll(filepath.Join(tracker, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tracker, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Config alone: bd_path in the global settings file.
	cfgDir := filepath.Join(home, ".config", "abacus")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"bd_path":`+strconvQuote(tool)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := app.Env{
		Getenv:    os.Getenv,
		Cwd:       tracker,
		Config:    core.ConfigStore{Path: cfgPath},
		Workspace: filepath.Join(home, "workspace"),
	}
	run := func(args ...string) (int, string, string) {
		var o, e bytes.Buffer
		code := cli.Run(args, cli.Deps{
			Out: &o, Err: &e, Version: "test",
			Build: func(cli.Options) *core.Registry { return app.Build(cli.Options{}, env) },
		})
		return code, o.String(), e.String()
	}

	code, out, errOut := run("doctor", "--json")
	if code != core.ExitOK {
		t.Fatalf("doctor exit %d, stderr %q, out %s", code, errOut, out)
	}
	var d doc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("doctor JSON: %v\n%s", err, out)
	}
	var bd *struct {
		ID        string
		Detection core.Detection
	}
	for i := range d.Modules {
		if d.Modules[i].ID == "bd" {
			bd = &struct {
				ID        string
				Detection core.Detection
			}{ID: d.Modules[i].ID, Detection: d.Modules[i].Detection}
		}
	}
	if bd == nil {
		t.Fatalf("no bd module in doctor output: %s", out)
	}
	if bd.Detection.State != core.Ready || bd.Detection.Source != core.SourceOverride || bd.Detection.Version != "0.1.0" {
		t.Fatalf("bd detection = %+v, want Ready via override at 0.1.0", bd.Detection)
	}

	code, out, errOut = run("tasks", "--json")
	if code != core.ExitOK {
		t.Fatalf("tasks exit %d, stderr %q, out %s", code, errOut, out)
	}
	var tr struct {
		Counts struct {
			Total int `json:"total"`
		} `json:"counts"`
		Recent []struct {
			ID string `json:"id"`
		} `json:"recent"`
	}
	if err := json.Unmarshal([]byte(out), &tr); err != nil {
		t.Fatalf("tasks JSON: %v\n%s", err, out)
	}
	if tr.Counts.Total != 1 || len(tr.Recent) != 1 || tr.Recent[0].ID != "HELLO-1" {
		t.Fatalf("tasks = %+v, want the hello-tool's one task", tr)
	}
	if !strings.Contains(out, "Hello from a user-built tool") {
		t.Fatalf("tasks output does not carry the hello-tool task:\n%s", out)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
