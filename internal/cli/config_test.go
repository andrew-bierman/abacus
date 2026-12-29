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
)

func configRun(t *testing.T, path string, args ...string) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := cli.Run(append([]string{"config"}, args...), cli.Deps{Out: &o, Err: &e, Version: "t", Config: core.ConfigStore{Path: path}})
	return code, o.String(), e.String()
}

// set, get, show and path round-trip through the settings file; typing mistakes are usage errors (2) with
// nothing written, and a file that cannot be read is a failure (1).
func TestConfigVerbsRoundTripAndExitCodes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if code, out, _ := configRun(t, path, "path"); code != 0 || strings.TrimSpace(out) != path {
		t.Fatalf("path: %d %q", code, out)
	}
	if code, out, _ := configRun(t, path, "set", "actor", "ada"); code != 0 || out != "actor set\n" {
		t.Fatalf("set: %d %q", code, out)
	}
	if code, out, _ := configRun(t, path, "get", "actor"); code != 0 || out != "ada\n" {
		t.Fatalf("get: %d %q", code, out)
	}
	code, out, _ := configRun(t, path, "show")
	if code != 0 || !strings.Contains(out, "actor") || !strings.Contains(out, "ada") || !strings.Contains(out, "(not set)") {
		t.Fatalf("show: %d %q", code, out)
	}
	code, out, _ = configRun(t, path, "show", "--json")
	var v map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || v["path"] != path || v["actor"] != "ada" {
		t.Fatalf("show --json: %d %q", code, out)
	}
	for _, c := range [][]string{{"frob"}, {"get"}, {"get", "nope"}, {"set", "nope", "x"}, {"set", "actor"}, {"path", "extra"}} {
		if code, out, e := configRun(t, path, c...); code != 2 || (out != "") != (len(c) > 0 && c[0] == "--json") || e == "" {
			t.Errorf("%v: code=%d out=%q err=%q", c, code, out, e)
		}
	}
	// a value that was refused is not written
	if _, out, _ := configRun(t, path, "get", "actor"); out != "ada\n" {
		t.Fatalf("a refused command changed the file: %q", out)
	}
	// a damaged settings file: reading is a failure (1), and a set keeps the old file as .corrupt and says so
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][]string{{"show"}, {"get", "actor"}} {
		if code, out, _ := configRun(t, bad, c...); code != 1 || out != "" {
			t.Errorf("%v on a damaged file: code=%d out=%q", c, code, out)
		}
	}
	if code, _, e := configRun(t, bad, "set", "actor", "x"); code != 0 || e == "" {
		t.Fatalf("set on a damaged file: code=%d err=%q", code, e)
	}
	if kept, err := os.ReadFile(bad + ".corrupt"); err != nil || string(kept) != "{not json" {
		t.Fatalf("the damaged file was not kept: %q %v", kept, err)
	}
}

// Demo mode never reads the real settings file: show, get and path answer from an empty demo store with a demo
// path marker, whether demo is asked for by the flag or the environment.
func TestConfigDemoNeverReadsTheRealFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret-home", "c.json")
	if err := (core.ConfigStore{Path: path}).Update(func(c *core.Config) error { return c.Set("actor", "real-actor-name") }); err != nil {
		t.Fatal(err)
	}
	for _, how := range []struct {
		name string
		env  map[string]string
		flag []string
	}{{"flag", nil, []string{"--demo"}}, {"env", map[string]string{"ABACUS_DEMO": "1"}, nil}} {
		for _, verb := range [][]string{{"show"}, {"show", "--json"}, {"get", "actor"}, {"path"}} {
			var o, e bytes.Buffer
			args := append(append([]string{"config", verb[0]}, how.flag...), verb[1:]...) // flags come before the positionals
			code := cli.Run(args, cli.Deps{Out: &o, Err: &e, Version: "t", Config: core.ConfigStore{Path: path}, Getenv: func(k string) string { return how.env[k] }})
			out := o.String() + e.String()
			if code != 0 || strings.Contains(out, "real-actor-name") || strings.Contains(out, "secret-home") {
				t.Errorf("%s %v: %d %q", how.name, verb, code, out)
			}
			if verb[len(verb)-1] == "--json" {
				var v map[string]any
				if json.Unmarshal(o.Bytes(), &v) != nil || v["demo"] != true || v["path"] != core.DemoConfigPath {
					t.Errorf("%s show --json: %s", how.name, o.String())
				}
			}
			if verb[0] == "path" && strings.TrimSpace(o.String()) != core.DemoConfigPath {
				t.Errorf("%s path: %q", how.name, o.String())
			}
		}
	}
}

// --project writes the project's own file (allowed keys only), --global and the default write the user's file,
// and show/get say which level a value came from.
func TestConfigProjectAndGlobalLevels(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(proj)
	path := filepath.Join(t.TempDir(), "g.json")
	if code, _, e := configRun(t, path, "set", "actor", "global-me"); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if code, out, e := configRun(t, path, "set", "--project", "actor", "proj-me"); code != 0 || out != "actor set for this project\n" {
		t.Fatalf("%d %q %s", code, out, e)
	}
	if _, out, _ := configRun(t, path, "get", "actor"); out != "proj-me\n" {
		t.Errorf("effective get: %q", out)
	}
	if _, out, _ := configRun(t, path, "get", "--global", "actor"); out != "global-me\n" {
		t.Errorf("global get: %q", out)
	}
	if _, out, _ := configRun(t, path, "get", "--project", "actor"); out != "proj-me\n" {
		t.Errorf("project get: %q", out)
	}
	if _, out, _ := configRun(t, path, "show"); !strings.Contains(out, "proj-me  [project]") {
		t.Errorf("show lacks the level: %q", out)
	}
	if _, out, _ := configRun(t, path, "path", "--project"); strings.TrimSpace(out) != filepath.Join(proj, ".abacus", "config.json") {
		t.Errorf("project path: %q", out)
	}
	for _, c := range [][]string{{"set", "agent_command", `["x"]`, "--project"}, {"set", "search_history", "off", "--project"}, {"get", "--global", "actor", "--project"}} {
		if code, _, e := configRun(t, path, c...); code != 2 || e == "" {
			t.Errorf("%v: code %d err %q", c, code, e)
		}
	}
	// outside any project, --project is refused rather than guessing a place
	t.Chdir(t.TempDir())
	if code, _, e := configRun(t, path, "set", "--project", "actor", "x"); code != 2 || !strings.Contains(e, "needs a project") {
		t.Errorf("no project: %d %q", code, e)
	}
}

func configRunEnv(t *testing.T, path string, env map[string]string, in *strings.Reader, args ...string) (int, string, string) {
	t.Helper()
	var o, e bytes.Buffer
	d := cli.Deps{Out: &o, Err: &e, Version: "t", Config: core.ConfigStore{Path: path}, Getenv: func(k string) string { return env[k] }}
	if in != nil {
		d.In = in
	}
	code := cli.Run(append([]string{"config"}, args...), d)
	return code, o.String(), e.String()
}

// Plain `config` explains where things are and what to run next; list --json gives every key with its source.
func TestConfigOverviewAndList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	configRun(t, path, "set", "actor", "ada")
	code, out, _ := configRun(t, path)
	if code != 0 || !strings.Contains(out, path) || !strings.Contains(out, "ada") || !strings.Contains(out, "abacus config edit") {
		t.Fatalf("overview: %d %q", code, out)
	}
	code, out, _ = configRunEnv(t, path, map[string]string{"ABACUS_BOARD_URL": "http://127.0.0.1:1/x"}, nil, "list", "--json")
	var l core.ConfigList
	if code != 0 || json.Unmarshal([]byte(out), &l) != nil || len(l.Settings) != len(core.ConfigKeys) {
		t.Fatalf("list: %d %q", code, out)
	}
	src := map[string]string{}
	for _, s := range l.Settings {
		src[s.Key] = s.Source
	}
	if src["actor"] != "global" || src["board_url"] != "env" || src["roots"] != "default" {
		t.Errorf("sources: %v", src)
	}
	if code, out, _ := configRun(t, path, "schema"); code != 0 || !strings.Contains(out, `"additionalProperties": false`) || !strings.Contains(out, `"x-levels"`) {
		t.Errorf("schema: %d %q", code, out)
	}
	if code, out, _ := configRun(t, path, "example"); code != 0 || !strings.Contains(out, `"actor"`) {
		t.Errorf("example: %d %q", code, out)
	}
}

func TestConfigUnsetAndUnknownKeyWarning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if code, out, _ := configRun(t, path, "unset", "actor"); code != 0 || !strings.Contains(out, "not set") {
		t.Fatalf("unset without a file: %d %q", code, out)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("unset created a file")
	}
	_ = os.WriteFile(path, []byte(`{"actor":"ada","bogus":"x"}`), 0o600)
	if code, _, e := configRun(t, path, "list"); code != 0 || !strings.Contains(e, `"bogus" is not a setting`) {
		t.Fatalf("list should warn: %d %q", code, e)
	}
	if code, out, _ := configRun(t, path, "unset", "actor"); code != 0 || out != "actor unset\n" {
		t.Fatalf("unset: %d %q", code, out)
	}
	if _, out, _ := configRun(t, path, "get", "actor"); out != "\n" {
		t.Fatalf("still set: %q", out)
	}
	if code, _, _ := configRun(t, path, "unset", "nope"); code != 2 {
		t.Errorf("unknown key: %d", code)
	}
}

func TestConfigEditNeedsATerminalAndChecksTheResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if code, _, e := configRunEnv(t, path, nil, nil, "edit"); code != 2 || !strings.Contains(e, "terminal") {
		t.Fatalf("no input: %d %q", code, e)
	}
	ed := filepath.Join(t.TempDir(), "ed.sh")
	_ = os.WriteFile(ed, []byte("#!/bin/sh\necho '{\"actor\": \"edited\", \"zzz\": 1}' > \"$1\"\n"), 0o700)
	code, out, e := configRunEnv(t, path, map[string]string{"EDITOR": ed}, strings.NewReader(""), "edit")
	if code != 0 || !strings.Contains(out, "saved") || !strings.Contains(e, `"zzz" is not a setting`) {
		t.Fatalf("edit: %d %q %q", code, out, e)
	}
	if _, out, _ := configRun(t, path, "get", "actor"); out != "edited\n" {
		t.Errorf("actor = %q", out)
	}
	_ = os.WriteFile(ed, []byte("#!/bin/sh\necho '{nope' > \"$1\"\n"), 0o700)
	if code, _, e := configRunEnv(t, path, map[string]string{"EDITOR": ed}, strings.NewReader(""), "edit"); code != 1 || !strings.Contains(e, "not valid JSON") {
		t.Errorf("bad save: %d %q", code, e)
	}
}

// `tui --tab X` for a tab the settings hide says so and does not start the cockpit; the doctor panel is not a tab.
func TestTUITabHiddenBySettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if code, _, e := configRun(t, path, "set", "ui.hidden_tabs", "leases"); code != 0 {
		t.Fatalf("set: %s", e)
	}
	ran := false
	run := func(tab string) (int, string) {
		var o, e bytes.Buffer
		code := cli.Run([]string{"tui", "--tab", tab}, cli.Deps{Out: &o, Err: &e, Version: "t", Config: core.ConfigStore{Path: path}, Build: func(cli.Options) *core.Registry { return core.NewRegistry() }, RunTUI: func([]core.Entry, string) error { ran = true; return nil }})
		return code, e.String()
	}
	if code, e := run("leases"); code != 2 || !strings.Contains(e, "hidden by the ui.hidden_tabs") || ran {
		t.Fatalf("hidden tab: %d %q ran=%v", code, e, ran)
	}
	if code, _ := run("tasks"); code != 0 || !ran {
		t.Fatalf("visible tab: %d", code)
	}
}

// add and remove change one entry of a path-list setting; a bad entry or a non-list key is a usage error with
// nothing written, and the setting stays global.
func TestConfigAddAndRemoveListEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	for _, v := range []string{"/a/one", "/a/two", "/a/one"} {
		if code, out, e := configRun(t, path, "add", "exclude", v); code != 0 || out != "exclude: add "+v+"\n" {
			t.Fatalf("add %s: %d %q %q", v, code, out, e)
		}
	}
	if _, out, _ := configRun(t, path, "get", "exclude"); out != "/a/one:/a/two\n" {
		t.Errorf("after adds %q", out)
	}
	if code, _, _ := configRun(t, path, "remove", "exclude", "/a/one"); code != 0 {
		t.Fatal("remove failed")
	}
	if _, out, _ := configRun(t, path, "get", "exclude"); out != "/a/two\n" {
		t.Errorf("after remove %q", out)
	}
	for _, args := range [][]string{{"add", "exclude", "rel/path"}, {"add", "actor", "x"}, {"add", "exclude", "/b", "--project"}} {
		if code, _, _ := configRun(t, path, args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}

// The roots list holds cleaned paths: a path typed with a trailing slash or a dot still names the same root.
func TestConfigAddAndRemoveRootsMatchTheCleanedPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	root := t.TempDir()
	configRun(t, path, "add", "roots", root)
	configRun(t, path, "add", "roots", root+"/") // already there: not a second entry
	if _, out, _ := configRun(t, path, "get", "roots"); strings.TrimSpace(out) != root {
		t.Fatalf("roots after add: %q, want just %q", out, root)
	}
	configRun(t, path, "remove", "roots", root+"/./")
	if _, out, _ := configRun(t, path, "get", "roots"); strings.TrimSpace(out) != "" {
		t.Fatalf("roots after remove: %q, want none", out)
	}
}

func TestConfigValidateTOML(t *testing.T) {
	dir := t.TempDir()
	validPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(validPath, []byte(core.DeclarativeConfigExample()), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := configRun(t, filepath.Join(dir, "c.json"), "validate", validPath)
	if code != 0 || !strings.Contains(out, "valid: ") {
		t.Fatalf("validate valid: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, _ = configRun(t, filepath.Join(dir, "c.json"), "validate", "--json", validPath)
	if code != 0 {
		t.Fatalf("validate --json: code=%d out=%q", code, out)
	}
	var payload struct {
		Valid bool `json:"valid"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil || !payload.Valid {
		t.Fatalf("unexpected json output: %q (%v)", out, err)
	}

	badPath := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(badPath, []byte("version = 1\n[[probes]]\nname = \"p\"\ncontract = \"bad\"\nurl = \"https://example.com\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = configRun(t, filepath.Join(dir, "c.json"), "validate", badPath)
	if code == 0 || !strings.Contains(errOut, "unsupported contract") {
		t.Fatalf("validate invalid: code=%d err=%q", code, errOut)
	}

	badPresetPath := filepath.Join(dir, "bad-preset.toml")
	if err := os.WriteFile(badPresetPath, []byte("version = 1\n[[probes]]\nname = \"p\"\npreset = \"typo\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = configRun(t, filepath.Join(dir, "c.json"), "validate", badPresetPath)
	if code == 0 || !strings.Contains(errOut, "unknown probe preset") {
		t.Fatalf("validate unknown preset: code=%d err=%q", code, errOut)
	}
}
