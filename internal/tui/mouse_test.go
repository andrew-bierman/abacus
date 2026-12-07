package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/demo"
)

func mouseEv(b tea.MouseButton, x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: b}
}

func demoTasks(t *testing.T) tea.Model {
	t.Helper()
	m := sized(New(demoEntries(), WithTheme(asciiTheme())), 120, 36)
	m, _ = m.Update(tasksMsg{report: demo.TasksReport()})
	m, _ = m.Update(insightsMsg{report: demo.InsightsReport()})
	m = press(m, "2")
	return press(m, "T") // the flat list
}

// selected is the body line carrying the selection marker.
func selected(m tea.Model) (int, string) {
	for i, l := range lines(m) {
		t := strings.TrimLeft(l, "|│ ")
		if (strings.HasPrefix(t, "▸ ") || strings.HasPrefix(t, "> ")) && !strings.ContainsAny(l, "╭+") {
			return i, l
		}
	}
	return -1, ""
}

func TestMouseEnabledOnlyOnATerminalAndNotWhenTurnedOff(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	for _, c := range []struct {
		env string
		tty bool
		on  bool
	}{{"", true, true}, {"1", true, true}, {"0", true, false}, {"", false, false}} {
		if got := mouseEnabled(env(c.env), c.tty); got != c.on {
			t.Errorf("ABACUS_MOUSE=%q tty=%v: %v, want %v", c.env, c.tty, got, c.on)
		}
	}
}

func TestClickATabSwitchesToIt(t *testing.T) {
	m := sized(New(demoEntries(), WithTheme(asciiTheme())), 120, 36)
	head := lines(m)[0]
	x := strings.Index(head, "Leases")
	if x < 0 {
		t.Fatalf("no Leases tab in %q", head)
	}
	m, _ = m.Update(mouseEv(tea.MouseButtonLeft, x+1, 0))
	if !strings.Contains(lines(m)[0], "[Leases]") {
		t.Fatalf("clicking the Leases tab must select it:\n%s", lines(m)[0])
	}
}

func TestClickARowSelectsItAndWheelMovesTheSelection(t *testing.T) {
	m := demoTasks(t)
	at, before := selected(m)
	if at < 0 {
		t.Fatalf("no selected row:\n%s", m.View())
	}
	m, _ = m.Update(mouseEv(tea.MouseButtonLeft, 20, at+2))
	if i, _ := selected(m); i != at+2 {
		t.Fatalf("clicking two rows down must select that row (was %q):\n%s", before, m.View())
	}
	m, _ = m.Update(mouseEv(tea.MouseButtonWheelUp, 20, at))
	if i, _ := selected(m); i != max(at+2-wheelRows, at-1) && i >= at+2 {
		t.Fatalf("the wheel up must move the selection up, now row %d", i)
	}
	m, _ = m.Update(mouseEv(tea.MouseButtonWheelDown, 20, at))
	if i, _ := selected(m); i <= at {
		t.Fatalf("the wheel down must move the selection down, now row %d", i)
	}
}

func TestClickAColumnHeadingSortsByIt(t *testing.T) {
	m := demoTasks(t)
	at, _ := selected(m)
	hy, x := -1, -1
	for i := at; i >= 0; i-- {
		if j := strings.Index(lines(m)[i], " id "); j >= 0 && strings.Contains(lines(m)[i], "title") {
			hy, x = i, strings.Index(lines(m)[i], "title")
			break
		}
	}
	if hy < 0 {
		t.Fatalf("no heading row:\n%s", m.View())
	}
	m, _ = m.Update(mouseEv(tea.MouseButtonLeft, x+1, hy))
	if !strings.Contains(m.View(), "sort: title") {
		t.Fatalf("clicking the title heading must sort by title:\n%s", m.View())
	}
	m, _ = m.Update(mouseEv(tea.MouseButtonLeft, x+1, hy))
	if !strings.Contains(m.View(), "sort: title "+asciiTheme().G("↓")) {
		t.Fatalf("clicking it again must reverse:\n%s", m.View())
	}
}

func TestMouseIsIgnoredWhileTheHelpOverlayIsUp(t *testing.T) {
	m := sized(New(demoEntries(), WithTheme(asciiTheme())), 120, 36)
	m = press(m, "?")
	x := strings.Index(lines(m)[0], "Leases")
	m, _ = m.Update(mouseEv(tea.MouseButtonLeft, x+1, 0))
	if !strings.Contains(lines(m)[0], "[Board]") {
		t.Fatalf("a click on a tab must not act under the overlay:\n%s", lines(m)[0])
	}
}
