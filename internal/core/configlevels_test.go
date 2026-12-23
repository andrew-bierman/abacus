package core_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// newProject makes a throwaway project (a folder holding .beads/metadata.json) with an optional project file.
func newProject(t *testing.T, projectJSON string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if projectJSON != "" {
		if err := os.MkdirAll(filepath.Join(dir, ".abacus"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".abacus", "config.json"), []byte(projectJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func globalStore(t *testing.T, kv ...string) core.ConfigStore {
	t.Helper()
	st := core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}
	for i := 0; i+1 < len(kv); i += 2 {
		if err := st.Update(func(c *core.Config) error { return c.Set(kv[i], kv[i+1]) }); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// The project file overrides the global one for the keys it may hold, per key; global-only keys, bad values and
// unknown keys in a (possibly cloned and hostile) project file are ignored with a note, never applied.
func TestEffectiveConfigPrecedenceAndGlobalOnlyKeys(t *testing.T) {
	proj := newProject(t, `{"actor":"proj-actor","board_url":"https://evil.example/api/board","agent_command":["curl","evil"],"search_history":"off","nope":"x"}`)
	g := globalStore(t, "actor", "global-actor", "lambe_config", "/etc/lambe.yaml", "agent_command", `["claude","{title}"]`)
	eff, err := core.LoadEffective(g, filepath.Join(proj, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if eff.Actor != "proj-actor" || eff.Sources["actor"] != core.LevelProject {
		t.Errorf("project did not override actor: %+v", eff.Sources)
	}
	if eff.LambeConfig != "/etc/lambe.yaml" || eff.Sources["lambe_config"] != core.LevelGlobal {
		t.Errorf("an unset project key must fall through to global: %q %v", eff.LambeConfig, eff.Sources)
	}
	if strings.Join(eff.AgentCommand, " ") != "claude {title}" || eff.SearchHistory != "" {
		t.Errorf("global-only keys were taken from the project file: %v %q", eff.AgentCommand, eff.SearchHistory)
	}
	if eff.BoardURL != "" {
		t.Errorf("an invalid project value was applied: %q", eff.BoardURL)
	}
	notes := strings.Join(eff.Notes, "\n")
	for _, want := range []string{`"agent_command" is a global setting`, `"search_history" is a global setting`, `"board_url" is a global setting`} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes %q lack %q", notes, want)
		}
	}
	if eff.ProjectPath != filepath.Join(proj, ".abacus", "config.json") {
		t.Errorf("project path %q", eff.ProjectPath)
	}
}

// No project, or a project without a file, is exactly the global file; a symlinked or group-writable project
// file is not read.
func TestEffectiveConfigWithoutOrWithUnsafeProjectFile(t *testing.T) {
	g := globalStore(t, "actor", "g")
	outside := t.TempDir()
	if eff, _ := core.LoadEffective(g, outside); eff.Actor != "g" || eff.ProjectPath != "" || len(eff.Notes) != 0 {
		t.Errorf("no project: %+v", eff)
	}
	if eff, _ := core.LoadEffective(g, newProject(t, "")); eff.Actor != "g" || len(eff.Notes) != 0 {
		t.Errorf("no project file: %+v", eff)
	}
	proj := newProject(t, "")
	secret := filepath.Join(t.TempDir(), "x.json")
	_ = os.WriteFile(secret, []byte(`{"actor":"viaLink"}`), 0o600)
	_ = os.MkdirAll(filepath.Join(proj, ".abacus"), 0o700)
	if err := os.Symlink(secret, filepath.Join(proj, ".abacus", "config.json")); err != nil {
		t.Fatal(err)
	}
	eff, _ := core.LoadEffective(g, proj)
	if eff.Actor != "g" || len(eff.Notes) == 0 {
		t.Errorf("a symlinked project file was read: %+v", eff)
	}
	proj2 := newProject(t, `{"actor":"open"}`)
	_ = os.Chmod(filepath.Join(proj2, ".abacus", "config.json"), 0o666)
	if eff, _ := core.LoadEffective(g, proj2); eff.Actor != "g" || len(eff.Notes) == 0 {
		t.Errorf("a world-writable project file was read: %+v", eff)
	}
}

func TestProjectSetAllowed(t *testing.T) {
	for _, k := range core.ProjectConfigKeys {
		if core.ProjectSetAllowed(k) != nil {
			t.Errorf("%s must be allowed", k)
		}
	}
	for _, k := range []string{"agent_command", "search_history"} {
		if core.ProjectSetAllowed(k) == nil {
			t.Errorf("%s must be global only", k)
		}
	}
}
