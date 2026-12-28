package core_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestUISetGetUnsetAndValidation(t *testing.T) {
	var c core.Config
	for k, v := range map[string]string{"ui.hidden_tabs": "Leases, queues", "ui.hidden_views": "graph", "ui.hide_footer_hints": "true", "ui.columns.tasks": "age,who"} {
		if err := c.Set(k, v); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
	}
	if got, _ := c.Get("ui.hidden_tabs"); got != "leases,queues" {
		t.Errorf("tabs = %q", got)
	}
	if !c.UI.TabHidden("Leases") || !c.UI.ViewHidden("graph") || !c.UI.FooterHintsHidden() || !c.UI.ColumnHidden("tasks", "who") {
		t.Errorf("accessors: %+v", c.UI)
	}
	for _, bad := range [][2]string{
		{"ui.hidden_tabs", "nope"}, {"ui.hidden_tabs", "board,tasks,leases,queues,agents,factory"}, {"ui.hidden_views", "list"},
		{"ui.hide_footer_hints", "maybe"}, {"ui.columns.tasks", "title"}, {"ui.columns.board", "x"},
	} {
		if err := c.Set(bad[0], bad[1]); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	for _, k := range []string{"ui.hidden_tabs", "ui.hidden_views", "ui.hide_footer_hints", "ui.columns.tasks"} {
		if err := c.Unset(k); err != nil {
			t.Fatal(err)
		}
		if v, _ := c.Get(k); v != "" {
			t.Errorf("%s still %q", k, v)
		}
	}
	if !slices.Equal(core.ConfigValue(core.Config{UI: core.UIConfig{HiddenTabs: []string{"a"}}}, "ui.hidden_tabs").([]string), []string{"a"}) {
		t.Error("typed list value")
	}
}

// Normalized never lets every tab go and drops names that cannot be hidden.
func TestUINormalizedKeepsATab(t *testing.T) {
	u := core.UIConfig{HiddenTabs: core.UITabNames(), HiddenViews: []string{"graph", "list", "GRAPH"}}.Normalized()
	if len(u.HiddenTabs) != 0 || !slices.Equal(u.HiddenViews, []string{"graph"}) {
		t.Errorf("%+v", u)
	}
}

// The nested file form is read, validated and layered: project over global, a project can say false over a
// global true and an empty list over a global one.
func TestUILayersProjectOverGlobal(t *testing.T) {
	proj := newProject(t, `{"ui": {"hidden_tabs": [], "hide_footer_hints": false, "hidden_views": ["kanban"], "columns": {"tasks": ["age"]}}}`)
	g := core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}
	if err := os.WriteFile(g.Path, []byte(`{"ui": {"hidden_tabs": ["leases"], "hide_footer_hints": true, "hidden_views": ["graph"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	eff, err := core.LoadEffective(g, proj)
	if err != nil {
		t.Fatal(err)
	}
	u := eff.Config.UI
	if len(u.HiddenTabs) != 0 || u.FooterHintsHidden() || !slices.Equal(u.HiddenViews, []string{"kanban"}) || !u.ColumnHidden("tasks", "age") {
		t.Errorf("effective: %+v notes=%v", u, eff.Notes)
	}
	if eff.Sources["ui.hidden_views"] != core.LevelProject || eff.Sources["ui.hide_footer_hints"] != core.LevelProject {
		t.Errorf("sources: %v", eff.Sources)
	}
}

func TestUIIssuesInFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	_ = os.WriteFile(p, []byte(`{"ui": {"hidden_tabs": ["nope"], "hide_footer_hints": "yes", "wat": 1}}`), 0o600)
	raw, err := core.ReadConfigRaw(p)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(core.ConfigIssues(raw, core.LevelGlobal), "\n")
	for _, want := range []string{"ui.hidden_tabs ignored", "ui.hide_footer_hints ignored", `"ui.wat" is not a setting`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	_ = os.WriteFile(p, []byte(`{"ui": {"hidden_tabs": "leases"}}`), 0o600)
	if _, err := (core.ConfigStore{Path: p}).Load(); err == nil || !strings.Contains(err.Error(), `"ui.hidden_tabs" must be a list of text`) {
		t.Errorf("load err: %v", err)
	}
}
