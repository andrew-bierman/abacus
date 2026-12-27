package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
)

// trackerRoots makes a roots folder with one empty tracker per name and returns it.
func trackerRoots(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range names {
		if err := os.MkdirAll(filepath.Join(root, p, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// ABACUS_DEMO=1 is demo mode before a Tasks write is routed: the real roots are not scanned, so no real
// project is named and no tracker is picked for a run that has none.
func TestEnvDemoIsHonoredBeforeATaskWriteIsRouted(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LAMBE_STATE_DIR", t.TempDir())
	t.Setenv("ABACUS_BD_DIR", "")
	t.Chdir(t.TempDir())
	env := map[string]string{"ABACUS_DEMO": "1", "ABACUS_ROOTS": trackerRoots(t, "alpha", "realsecret")}
	run := func(args ...string) (int, string, string) {
		var o, e bytes.Buffer
		code := cli.Run(args, cli.Deps{Out: &o, Err: &e, Version: "t", Audit: &memAudit{},
			Getenv: func(k string) string { return env[k] },
			Build:  func(cli.Options) *core.Registry { return core.NewRegistry(demo.NewTasks()) }})
		return code, o.String(), e.String()
	}
	for _, args := range [][]string{
		{"tasks", "update", "alpha:ac-12", "--title", "y", "--dry-run"},
		{"tasks", "update", "ac-12", "--project", "nope", "--title", "y", "--dry-run"},
		{"tasks", "label", "add", "alpha:ac-12", "ui", "--dry-run"},
		{"tasks", "bulk", "--project", "nope", "--ids", "ac-12", "--op", "close", "--dry-run"},
		{"tasks", "history", "alpha:ac-12"},
	} {
		_, out, e := run(args...)
		if strings.Contains(e, "--tracker") || strings.Contains(out+e, "realsecret") {
			t.Errorf("%v: demo mode from the environment reached the real roots: out=%q err=%q", args, out, e)
		}
	}
	if code, out, e := run("tasks", "update", "ac-12", "--project", "nope", "--title", "y", "--dry-run"); code != 0 || !strings.Contains(out, "ac-12") {
		t.Errorf("a demo dry-run plan: %d %q %q", code, out, e)
	}
}

// Flags and words may be mixed: a flag after the first word is still a flag.
func TestAgentsReadsFlagsAfterWords(t *testing.T) {
	var o, e bytes.Buffer
	code := cli.Run([]string{"agents", "--demo", "claude", "--json"}, cli.Deps{Out: &o, Err: &e, Version: "t",
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(demo.NewAgents()) }})
	var rep struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(o.Bytes(), &rep); code != 0 || err != nil || rep.SchemaVersion != 1 {
		t.Errorf("agents --demo claude --json: %d %v out=%q err=%q", code, err, o.String(), e.String())
	}
}

// --check asks about the latest release, so a pinned --version beside it is refused, not reported as "latest".
func TestUpdateCheckRefusesAVersionPin(t *testing.T) {
	exe := fakeBinary(t)
	code, out, e := runUpdateCmd(nil, exe, "1.1.0", "--check", "--version", "v0.0.1")
	if code != core.ExitUsage || out != "" || !strings.Contains(e, "--check") || !strings.Contains(e, "--version") {
		t.Errorf("code=%d out=%q err=%q", code, out, e)
	}
	if readFile(t, exe) != "old" {
		t.Error("the binary changed")
	}
}

// A -h that is the value of a free-text flag is text, not a request for help.
func TestHelpWordAsAFlagValueIsText(t *testing.T) {
	mods := []core.Module{demo.NewTasks()}
	code, out, e, _ := runIn(t, "", mods, "tasks", "comment", "ac-12", "--dry-run", "--text", "-h")
	if code != 0 || !strings.Contains(out, `"-h"`) || strings.Contains(out, "tasks comment ID TEXT") {
		t.Errorf("--text -h must plan a comment of -h: %d out=%q err=%q", code, out, e)
	}
	code, out, e, _ = runIn(t, "", mods, "tasks", "update", "ac-12", "--dry-run", "--title", "--help")
	if code != 0 || !strings.Contains(out, "--help") || !strings.Contains(out, "ac-12") {
		t.Errorf("--title --help must plan a title of --help: %d out=%q err=%q", code, out, e)
	}
	for _, args := range [][]string{{"tasks", "comment", "-h"}, {"tasks", "comment", "--help"}, {"tasks", "comment", "--text=x", "-h"}} {
		code, out, e, _ := runIn(t, "", mods, args...)
		if code != 0 || !strings.Contains(out, "tasks comment") || strings.Contains(out, "add a comment") {
			t.Errorf("%v must still show help: %d out=%q err=%q", args, code, out, e)
		}
	}
}

// A rewrite that drops the file's // comment lines says so once.
func TestConfigSetSaysCommentsWereDroppedOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{\n  // who I am\n  \"actor\": \"a\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var o, e bytes.Buffer
	code := cli.Run([]string{"config", "set", "actor", "b"}, cli.Deps{Out: &o, Err: &e, Version: "t", Audit: &memAudit{}, Config: core.ConfigStore{Path: path}})
	if n := strings.Count(e.String(), "comment lines"); code != 0 || n != 1 {
		t.Errorf("the dropped-comments note must appear once, got %d: code=%d out=%q err=%q", n, code, o.String(), e.String())
	}
}

// After "--" every word is query text, even one that looks like a flag.
func TestAgentsKeepsWordsAfterTheTerminator(t *testing.T) {
	var o, e bytes.Buffer
	code := cli.Run([]string{"agents", "--demo", "--", "claude", "--json"}, cli.Deps{Out: &o, Err: &e, Version: "t",
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(demo.NewAgents()) }})
	if code != 0 || json.Valid(o.Bytes()) {
		t.Errorf("agents --demo -- claude --json must stay text: %d out=%q err=%q", code, o.String(), e.String())
	}
}

// Forgetting add|remove is a usage error about the verb, not a hunt for a project named after the label.
func TestLabelWithoutAddOrRemoveIsNotRouted(t *testing.T) {
	mods := []core.Module{demo.NewTasks()}
	code, _, e, _ := runIn(t, "", mods, "tasks", "label", "ac-12", "area:ui", "--dry-run")
	if code != core.ExitUsage || strings.Contains(e, "no project") {
		t.Errorf("code=%d err=%q", code, e)
	}
}
