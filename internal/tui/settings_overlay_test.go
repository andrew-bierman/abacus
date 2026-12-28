package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

func settingsModel(t *testing.T, project bool) (tea.Model, core.ConfigStore, string, *memAudit) {
	t.Helper()
	dir := t.TempDir()
	proj := dir // a folder that is in no project
	if project {
		proj = filepath.Join(dir, "proj")
		if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(proj, ".beads", "metadata.json"), []byte("{}"), 0o600)
	}
	st := core.ConfigStore{Path: filepath.Join(dir, "config.json")}
	au := &memAudit{}
	p := tasksFake()
	en := []core.Entry{{Module: p, Detection: p.Det}}
	var m tea.Model = New(en, WithTheme(asciiTheme()), WithAudit(au), WithFullView(noFullView), WithConfigStore(st), WithWorkDir(func() string { return proj }))
	return sized(m, 100, 40), st, proj, au
}

func tabNames(m tea.Model) string {
	var n []string
	for _, t := range m.(*Model).tabs {
		n = append(n, t.name)
	}
	return strings.Join(n, ",")
}

// , opens the checklist; space stages a change and nothing is written until y; y writes the file, records it, and
// the tab goes at once; space again brings it back (built and started again).
func TestSettingsOverlayHidesAndShowsATabLive(t *testing.T) {
	m, st, _, au := settingsModel(t, false)
	m = press(m, ",")
	if !strings.Contains(m.View(), "[x] Tab Leases") {
		t.Fatalf("no checklist:\n%s", m.View())
	}
	m = press(press(m, "down"), "down") // Board, Tasks, Leases: the third row
	m = press(m, " ")
	v := m.View()
	if !strings.Contains(v, "set ui.hidden_tabs to leases") || !strings.Contains(v, "y apply") {
		t.Fatalf("not staged:\n%s", v)
	}
	if _, err := os.Stat(st.Path); err == nil {
		t.Fatal("written before y")
	}
	if got, _ := press(m, "n").(*Model); got.settings.staged != nil || !strings.Contains(tabNames(got), "Leases") {
		t.Error("n did not cancel")
	}
	m = press(m, " ") // the model is shared: n really cancelled, so stage it again
	m = press(m, "y")
	if strings.Contains(tabNames(m), "Leases") {
		t.Fatalf("tab still there: %s", tabNames(m))
	}
	if c, _ := st.Load(); strings.Join(c.UI.HiddenTabs, ",") != "leases" {
		t.Fatalf("file: %+v", c.UI)
	}
	if au.n == 0 {
		t.Error("the change was not recorded")
	}
	m = press(m, " ") // the same row again: show it
	m = press(m, "y")
	if !strings.Contains(tabNames(m), "Leases") {
		t.Fatalf("tab did not come back: %s", tabNames(m))
	}
	m = press(m, "esc")
	if m.(*Model).settings != nil {
		t.Error("esc did not close")
	}
}

func TestSettingsOverlayShowEverything(t *testing.T) {
	_, st, _, _ := settingsModel(t, false)
	if err := st.Update(func(c *core.Config) error { return c.Set("ui.hidden_tabs", "leases,queues,agents,board,factory") }); err != nil {
		t.Fatal(err)
	}
	m, _, _, _ := settingsModelWith(t, st)
	if len(m.(*Model).tabs) != 1 {
		t.Fatalf("setup: %s", tabNames(m))
	}
	m = press(press(m, ","), "R")
	if !strings.Contains(m.View(), "y apply") {
		t.Fatalf("show everything not staged:\n%s", m.View())
	}
	m = press(m, "y")
	if len(m.(*Model).tabs) != len(core.DomainOrder) {
		t.Errorf("tabs: %s", tabNames(m))
	}
}

func TestSettingsOverlayRefusesHidingTheLastTab(t *testing.T) {
	_, st, _, _ := settingsModel(t, false)
	if err := st.Update(func(c *core.Config) error { return c.Set("ui.hidden_tabs", "board,leases,queues,agents,factory") }); err != nil {
		t.Fatal(err)
	}
	m, _, _, _ := settingsModelWith(t, st)
	m = press(m, ",")
	m = press(m, "down") // Tasks: the only one left
	m = press(m, " ")
	if !strings.Contains(m.View(), "at least one tab") || m.(*Model).settings.staged != nil {
		t.Errorf("not refused:\n%s", m.View())
	}
}

func settingsModelWith(t *testing.T, st core.ConfigStore) (tea.Model, core.ConfigStore, string, *memAudit) {
	t.Helper()
	au := &memAudit{}
	p := tasksFake()
	en := []core.Entry{{Module: p, Detection: p.Det}}
	var m tea.Model = New(en, WithTheme(asciiTheme()), WithAudit(au), WithFullView(noFullView), WithConfigStore(st), WithWorkDir(func() string { return t.TempDir() }))
	return sized(m, 100, 40), st, "", au
}

// l switches the target to the project's file, which then wins over the global one.
func TestSettingsOverlayWritesTheProjectFile(t *testing.T) {
	m, st, proj, _ := settingsModel(t, true)
	m = press(m, ",")
	m = press(m, "l")
	if !strings.Contains(m.View(), "project's file") {
		t.Fatalf("level not switched:\n%s", m.View())
	}
	m = press(press(m, "down"), "down")
	m = press(press(m, " "), "y")
	if _, err := os.Stat(st.Path); err == nil {
		t.Error("the global file was written")
	}
	raw, err := os.ReadFile(filepath.Join(proj, ".abacus", "config.json"))
	if err != nil || !strings.Contains(string(raw), "leases") {
		t.Fatalf("project file: %v %s", err, raw)
	}
	if strings.Contains(tabNames(m), "Leases") {
		t.Errorf("tabs: %s", tabNames(m))
	}
	if !strings.Contains(m.View(), "(project)") {
		t.Errorf("the level is not shown:\n%s", m.View())
	}
}

func TestSettingsOverlayHiddenFromAProjectlessFolder(t *testing.T) {
	m, _, _, _ := settingsModel(t, false)
	m = press(press(m, ","), "l")
	if !strings.Contains(m.View(), "not in a project") {
		t.Errorf("no note:\n%s", m.View())
	}
}
