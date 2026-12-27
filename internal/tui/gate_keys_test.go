package tui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Each of these is a y (or a click) that reaches a decision the person cannot see, or reaches it twice.

func TestServiceReloadIsSingleUse(t *testing.T) {
	d := serviceDoctor()
	d.key(keyS("S"))
	if d.key(keyS("y")) == nil {
		t.Fatal("y runs the reload")
	}
	if d.key(keyS("y")) != nil {
		t.Fatal("a second y, pressed while the first reload runs, must not run it again")
	}
	if !strings.Contains(strings.Join(d.lines(80), " "), "Reloading the background service") {
		t.Fatal("the panel says the reload is running")
	}
	if d.key(keyS("S")); d.confirmSvc {
		t.Fatal("no new question while a reload runs")
	}
}

// The outcome reaches the pane through the shell: without it the pane says "Reloading" for ever.
func TestServiceReloadOutcomeReachesThePane(t *testing.T) {
	m := newWelcomeRig(t, false).m
	m = press(m, "D")
	d := m.(*Model).doctor
	d.pending, d.loaded, d.report = false, true, serviceDoctor().report
	m = press(m, "S")
	if !d.confirmSvc {
		t.Fatal("setup: S did not ask")
	}
	m = press(m, "q")
	if d.confirmSvc || !doctorOpen(m) {
		t.Fatal("any other key cancels the question, and only that")
	}
	m = keys(m, "S", "y") // the command y returns is not run here: nothing real is reloaded
	m, cmd := m.Update(serviceReloadedMsg{note: "ok"})
	if v := m.View(); !strings.Contains(v, "Background service reloaded.") || cmd == nil {
		t.Fatalf("the outcome is not shown, or the checks do not run again (%v):\n%s", cmd != nil, v)
	}
	d.pending = false
	if m = press(m, "S"); !d.confirmSvc {
		t.Fatal("once it has ended S asks again")
	}
}

func TestServiceReloadQuestionIsBroughtOnScreen(t *testing.T) {
	d := serviceDoctor()
	mod := &d.report.Modules[0]
	for range 20 { // a report longer than the pane
		mod.Checks = append(mod.Checks, core.Check{Name: "filler", Status: core.StatusOK, Detail: "fine"})
	}
	d.Update(tea.WindowSizeMsg{Width: 60, Height: 14})
	d.advanced = true
	d.view(60, 14)
	d.key(tea.KeyMsg{Type: tea.KeyEnd})
	d.view(60, 14)
	if d.off == 0 {
		t.Fatal("setup: the report fits, so nothing scrolls")
	}
	d.key(keyS("S"))
	if v := strings.Join(d.view(60, 14), "\n"); !strings.Contains(v, "Reload the background service?") {
		t.Fatalf("the question must be on screen when y can answer it:\n%s", v)
	}
}

// A change staged in Settings is answered on the line under the checklist: y must do nothing while that
// line is not drawn, whether the terminal is too small for any body or only too short for the list.
func TestSettingsChangeNotOnScreenCannotBeApplied(t *testing.T) {
	for _, size := range [][2]int{{100, 8}, {30, 40}} {
		m, st, _, au := settingsModel(t, false)
		m = keys(m, ",", "down", "down", " ")
		if m.(*Model).settings.staged == nil {
			t.Fatal("setup: not staged")
		}
		m = sized(m, size[0], size[1])
		if strings.Contains(m.View(), "y apply, n cancel") {
			t.Fatalf("setup: the question still shows at %v:\n%s", size, m.View())
		}
		m = press(m, "y")
		if _, err := os.Stat(st.Path); err == nil || au.n != 0 {
			t.Fatalf("%v: y wrote a change that was not on screen", size)
		}
		m = press(sized(m, 100, 40), "y") // with room again the same question is answered
		if _, err := os.Stat(st.Path); err != nil {
			t.Fatalf("%v: y on the visible question must apply it", size)
		}
	}
}

func TestSettingsQuestionStaysOnScreenInAShortTerminal(t *testing.T) {
	m, _, _, _ := settingsModel(t, false)
	m = keys(m, ",", "down", "down")
	for h := hMin; h < 40; h++ {
		for _, w := range []int{bpMin, 100} {
			m = press(sized(m, w, h), " ")
			v := strings.Join(strings.Fields(strings.ReplaceAll(m.View(), "│", " ")), " ")
			if !strings.Contains(v, "y apply, n cancel") || !strings.Contains(v, "▸ [x] Tab Leases") {
				t.Fatalf("%dx%d: the question and its row must both show:\n%s", w, h, m.View())
			}
			m = press(m, "n")
		}
	}
}

func TestWelcomePlanNotOnScreenCannotBeApplied(t *testing.T) {
	r := newWelcomeRig(t, true)
	r.open(t)
	r.m = press(r.m, "enter")
	if r.m.(*Model).welcome.plan == nil {
		t.Fatal("setup: no plan")
	}
	for _, size := range [][2]int{{30, 40}, {100, 8}} {
		r.m = sized(r.m, size[0], size[1])
		if _, cmd := r.m.Update(runeKey("y")); cmd != nil {
			t.Fatalf("%v: y applied a plan that was not on screen", size)
		}
	}
	// every height: y works only when the screen shows the whole command
	for h := hMin; h < 60; h++ {
		r.m = sized(r.m, 100, h)
		whole := strings.Contains(r.m.View(), "config set tracker_dir") && !strings.Contains(r.m.View(), "enlarge")
		_, cmd := r.m.Update(runeKey("y"))
		if !whole && cmd != nil {
			t.Fatalf("height %d: y accepted a clipped plan:\n%s", h, r.m.View())
		}
		if cmd != nil {
			return
		}
	}
	t.Fatal("no height accepted y")
}

func TestClicksUnderTheSettingsOverlayDoNothing(t *testing.T) {
	for _, k := range []string{",", "D"} {
		m := sized(New(demoEntries(), WithTheme(asciiTheme())), 120, 36)
		x := strings.Index(lines(m)[0], "Leases")
		m = press(m, k)
		m, _ = m.Update(mouseEv(tea.MouseButtonLeft, x+1, 0))
		if got := activeTab(m); got != "Board" {
			t.Errorf("%q open: a click on a tab moved to %s under the overlay", k, got)
		}
	}
}

// A paste is text. With no text field open it must do nothing at all, whatever keys it spells.
func TestAPasteOutsideATextFieldDoesNothing(t *testing.T) {
	r := newWSRunner(t)
	m, a, _ := wsLive(t, r, nil, 120, 40)
	m = keys(m, "m")
	for _, p := range []string{"y", "y\n", "n", "q"} {
		m2, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(p), Paste: true})
		m = drive(t, m2, cmd)
	}
	if len(r.writes()) != 0 || a.phases() != "" || !strings.Contains(m.View(), "y runs it") {
		t.Fatalf("a paste answered a confirm: %v %q\n%s", r.writes(), a.phases(), m.View())
	}
	rig := newTasksRig(t)
	was := rig.m.View()
	for _, p := range []string{"x", "2", "q", ":", "/", "jj", "D", ","} {
		var cmd tea.Cmd
		rig.m, cmd = rig.m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(p), Paste: true})
		if cmd != nil {
			t.Fatalf("pasting %q started something", p)
		}
	}
	if rig.m.View() != was {
		t.Fatalf("a paste changed the screen:\n%s", rig.m.View())
	}
}
