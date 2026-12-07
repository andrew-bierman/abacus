package core_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Every registry key is accepted by Set, Get and Unset, so the schema cannot name a key the code lacks.
func TestSchemaKeysAreRealSettings(t *testing.T) {
	for _, k := range core.ConfigSchema() {
		var c core.Config
		if _, err := c.Get(k.Key); err != nil {
			t.Errorf("%s: Get: %v", k.Key, err)
		}
		if err := c.Unset(k.Key); err != nil {
			t.Errorf("%s: Unset: %v", k.Key, err)
		}
		if k.Project != slices.Contains(core.ProjectConfigKeys, k.Key) {
			t.Errorf("%s: project level disagrees with ProjectConfigKeys", k.Key)
		}
	}
	if err := (&core.Config{}).Unset("nope"); err == nil {
		t.Error("unknown key must be an error")
	}
}

// The example file is a valid settings file as it is, with no issue, and mentions every key.
func TestExampleIsAValidFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(p, []byte(core.ConfigExample()), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := core.ReadConfigRaw(p)
	if err != nil {
		t.Fatal(err)
	}
	if issues := core.ConfigIssues(raw, core.LevelGlobal); len(issues) != 0 {
		t.Fatalf("example has issues: %v", issues)
	}
	for _, k := range core.ConfigKeys {
		if _, ok := raw[k]; !ok {
			t.Errorf("example lacks %s", k)
		}
	}
	if _, err := (core.ConfigStore{Path: p}).Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

func TestConfigIssues(t *testing.T) {
	raw := map[string]any{"nope": 1, "actor": 5, "roots": "x", "board_url": "ftp://x", "agent_command": []any{"a"}, "tracker_dir": "/ok"}
	got := strings.Join(core.ConfigIssues(raw, core.LevelGlobal), "\n")
	for _, want := range []string{`"nope" is not a setting`, "actor ignored: actor must be text", "roots ignored: roots must be a list", "board_url ignored"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "agent_command ignored") || strings.Contains(got, "tracker_dir ignored") {
		t.Errorf("valid keys reported:\n%s", got)
	}
	proj := strings.Join(core.ConfigIssues(map[string]any{"agent_command": []any{"a"}}, core.LevelProject), "\n")
	if !strings.Contains(proj, "global setting") {
		t.Errorf("project: %s", proj)
	}
}

// A wrong type in the global file is named by key; comment lines are read, and a rewrite says it dropped them.
func TestLoadWrongTypeAndComments(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{"actor": 5}`), 0o600)
	if _, err := (core.ConfigStore{Path: bad}).Load(); err == nil || !strings.Contains(err.Error(), `"actor" must be text`) {
		t.Fatalf("err = %v", err)
	}
	p := filepath.Join(dir, "c.json")
	_ = os.WriteFile(p, []byte("// hi\n{\n  // who\n  \"actor\": \"ada\"\n}\n"), 0o600)
	st := core.ConfigStore{Path: p}
	if c, err := st.Load(); err != nil || c.Actor != "ada" {
		t.Fatalf("%v %v", c, err)
	}
	note, err := st.UpdateNote(func(c *core.Config) error { return c.Set("home", "/h") })
	if err != nil || !strings.Contains(note, "comment") {
		t.Fatalf("note=%q err=%v", note, err)
	}
}

func TestSchemaDocListsEveryKeyAndLevels(t *testing.T) {
	doc := core.ConfigSchemaDoc()
	props := doc["properties"].(map[string]any)
	if len(props) != len(core.ConfigKeys)-4 || doc["additionalProperties"] != false { // the five ui keys are one "ui" object
		t.Fatalf("props %d", len(props))
	}
	if lv := props["roots"].(map[string]any)["x-levels"].([]string); !slices.Equal(lv, []string{"global"}) {
		t.Errorf("roots levels %v", lv)
	}
}
