package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

func uiModel(t *testing.T, u core.UIConfig, opts ...Option) tea.Model {
	t.Helper()
	p := tasksFake()
	en := []core.Entry{{Module: p, Detection: p.Det}}
	opts = append([]Option{WithTheme(asciiTheme()), WithAudit(&memAudit{}), WithFullView(noFullView), WithUI(u)}, opts...)
	var m tea.Model = New(en, opts...)
	m = sized(m, 100, 40)
	m, _ = m.Update(tasksMsg{report: fixtureTasks()})
	m, _ = m.Update(taskSnapshotMsg{snap: fixtureSnapshot()})
	m, _ = m.Update(insightsMsg{report: fixtureInsights()})
	return m
}

func header(m tea.Model) string { return strings.SplitN(m.View(), "\n", 2)[0] }

// A hidden tab is not in the bar, not jumped to, and not built; the other tabs keep working.
func TestHiddenTabsLeaveTheBarAndTheJumpKeys(t *testing.T) {
	m := uiModel(t, core.UIConfig{HiddenTabs: []string{"leases", "queues"}})
	h := header(m)
	for _, gone := range []string{"Leases", "Queues"} {
		if strings.Contains(h, gone) {
			t.Errorf("%s still in the bar: %q", gone, h)
		}
	}
	for _, kept := range []string{"Board", "Tasks", "Agents", "Factory"} {
		if !strings.Contains(h, kept) {
			t.Errorf("%s missing: %q", kept, h)
		}
	}
	if n := len(m.(*Model).tabs); n != 4 {
		t.Fatalf("%d tabs", n)
	}
	m = press(m, "3") // the third visible tab is Agents
	if got := m.(*Model).tabs[m.(*Model).sel].name; got != "Agents" {
		t.Errorf("3 jumped to %s", got)
	}
	m = press(m, "5") // beyond the last: nothing happens
	if got := m.(*Model).tabs[m.(*Model).sel].name; got != "Agents" {
		t.Errorf("5 jumped to %s", got)
	}
}

func TestHidingEveryTabIsIgnored(t *testing.T) {
	m := uiModel(t, core.UIConfig{HiddenTabs: core.UITabNames()})
	if n := len(m.(*Model).tabs); n != len(core.DomainOrder) {
		t.Errorf("%d tabs", n)
	}
}

func TestStartingOnAHiddenTabSaysSo(t *testing.T) {
	m := uiModel(t, core.UIConfig{HiddenTabs: []string{"leases"}}, WithTab("leases"))
	if !strings.Contains(m.View(), "Leases is hidden") {
		t.Errorf("no note:\n%s", m.View())
	}
	if got := m.(*Model).tabs[m.(*Model).sel].name; got != "Board" {
		t.Errorf("opened %s", got)
	}
}

// v cycles only the views that are shown, and the prompt names the setting for a hidden one.
func TestHiddenTaskViewsAreSkipped(t *testing.T) {
	m := uiModel(t, core.UIConfig{HiddenViews: []string{"kanban", "graph"}})
	m = press(m, "2")
	strip := m.View()
	if strings.Contains(strip, "Kanban") || strings.Contains(strip, "Graph") || !strings.Contains(strip, "Insights") {
		t.Errorf("strip:\n%s", strip)
	}
	m = press(m, "v")
	if !strings.Contains(m.View(), "[Insights]") {
		t.Errorf("v did not reach Insights:\n%s", m.View())
	}
	m = press(m, "v")
	if !strings.Contains(m.View(), "[List]") {
		t.Errorf("v did not wrap to List:\n%s", m.View())
	}
	m = press(m, "g") // the graph key does nothing while graph is hidden
	if strings.Contains(m.View(), "[Graph]") || strings.Contains(m.View(), "whole") {
		t.Errorf("graph opened:\n%s", m.View())
	}
	if _, note := m.(*Model).tabs[1].sec.(*tasksSection).switchView("kanban"); !strings.Contains(note, "ui.hidden_views") {
		t.Errorf("note = %q", note)
	}
}

func TestFooterHintsHiddenOnlyWhileBrowsing(t *testing.T) {
	m := uiModel(t, core.UIConfig{})
	last := func(m tea.Model) string { l := strings.Split(m.View(), "\n"); return l[len(l)-1] }
	if strings.TrimSpace(last(m)) == "" {
		t.Fatal("hints missing even when shown")
	}
	hide := true
	m = uiModel(t, core.UIConfig{HideFooterHints: &hide})
	if got := strings.TrimSpace(last(m)); got != "" {
		t.Errorf("footer not empty: %q", got)
	}
	m = press(m, "?") // help is open: its way out must show
	if strings.TrimSpace(last(m)) == "" {
		t.Error("help footer hidden")
	}
}

// Hiding the Doctor wording keeps a mark, and a problem keeps its count.
func TestDoctorDetailsHiddenKeepsTheMark(t *testing.T) {
	hide := true
	m := uiModel(t, core.UIConfig{HideDoctorDetails: &hide}).(*Model)
	m.health = healthMsg{level: core.HealthBlocked, n: 2}
	f := m.healthForms()
	if len(f) != 1 || !strings.Contains(f[0], "2") {
		t.Errorf("forms: %q", f)
	}
	m.health = healthMsg{level: core.HealthOK}
	if f := m.healthForms(); len(f) != 1 || strings.Contains(f[0], "ok") {
		t.Errorf("ok forms: %q", f)
	}
}

func TestHiddenTasksColumns(t *testing.T) {
	m := press(uiModel(t, core.UIConfig{Columns: map[string][]string{"tasks": {"who", "age"}}}), "2")
	var hdr string
	for _, l := range strings.Split(m.View(), "\n") {
		if strings.Contains(l, "title") && strings.Contains(l, "id") {
			hdr = l
		}
	}
	if hdr == "" || strings.Contains(hdr, "who") || strings.Contains(hdr, "age") || !strings.Contains(hdr, "type") {
		t.Errorf("header %q", hdr)
	}
}
