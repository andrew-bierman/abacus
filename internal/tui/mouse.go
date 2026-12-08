package tui

import (
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Mouse support is Bubble Tea's cell-motion reporting (clicks, release and the wheel). It is on only
// when stdout is a terminal and ABACUS_MOUSE is not 0: with reporting off the terminal keeps its own
// text selection and copy.

// mouseEnabled is whether the program asks the terminal for mouse events.
func mouseEnabled(getenv func(string) string, isTTY bool) bool {
	return isTTY && getenv("ABACUS_MOUSE") != "0"
}

// programOptions is the alternate screen, plus mouse reporting when it is wanted.
func programOptions() []tea.ProgramOption {
	opts := []tea.ProgramOption{tea.WithAltScreen()}
	if fi, err := os.Stdout.Stat(); err == nil && mouseEnabled(os.Getenv, fi.Mode()&os.ModeCharDevice != 0) {
		opts = append(opts, tea.WithMouseCellMotion())
	}
	return opts
}

// wheelRows is how many rows one wheel notch moves.
const wheelRows = 3

// span is a run of columns [from, to).
type span struct{ from, to int }

// headingClicker is implemented by a section with sortable column headings: it is given the plain
// text of the clicked line and the column, and reports whether that was a heading it acted on.
type headingClicker interface {
	headingClick(plain string, col int) bool
}

// mouse handles one mouse event: the wheel scrolls whatever is on screen, a left click on a tab
// switches to it, on a row selects it and on a column heading sorts by it.
func (m *Model) mouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		if msg.Action != tea.MouseActionPress || m.prompt != nil || m.active().Capturing() {
			return m, nil
		}
		return m.repeatKey(tea.KeyUp, tea.KeyDown, msg.Button == tea.MouseButtonWheelUp, wheelRows)
	case tea.MouseButtonLeft:
		if msg.Action != tea.MouseActionPress || tooSmall(m.width(), m.h) || m.blocked() {
			return m, nil
		}
		if msg.Y < m.headerHeight() {
			if msg.Y == 0 {
				for i, sp := range m.tabSpans {
					if msg.X >= sp.from && msg.X < sp.to {
						return m, m.goTo(i)
					}
				}
			}
			return m, nil
		}
		return m, m.clickBody(msg.X, msg.Y-m.headerHeight())
	}
	return m, nil
}

// blocked is whether something other than the tab body has the keys, so a click means nothing.
func (m *Model) blocked() bool {
	return m.welcome != nil || m.showHelp || m.search != nil || m.over != nil || m.doctorOpen || m.prompt != nil || m.layerModal() || m.active().Capturing()
}

// repeatKey sends n up or down keys through the shell, as if the keys were pressed.
func (m *Model) repeatKey(up, down tea.KeyType, isUp bool, n int) (tea.Model, tea.Cmd) {
	t := down
	if isUp {
		t = up
	}
	var cmds []tea.Cmd
	for range n {
		_, c := m.key(tea.KeyMsg{Type: t})
		cmds = append(cmds, c)
	}
	return m, tea.Batch(cmds...)
}

// borderLine is whether a plain screen line is the top or bottom edge of a panel, in the theme's glyphs
// (the ASCII theme draws "+-", and its title row would otherwise look like a row with the cursor).
func (m *Model) borderLine(p string) bool {
	return strings.Contains(p, m.th.G("╭")+m.th.G("─")) || strings.Contains(p, m.th.G("╰")+m.th.G("─"))
}

// clickBody acts on a click at column x of body line y. The row under the click is found from the
// rendered body: the selected row carries the marker, and rows are one line each, so the click is
// that many up or down presses from the selection.
func (m *Model) clickBody(x, y int) tea.Cmd {
	lines := strings.Split(strings.TrimRight(m.active().View(), "\n"), "\n")
	if y < 0 || y >= len(lines) {
		return nil
	}
	if ts, ok := inner(m.active()).(*tasksSection); ok && ts.list.cur != viewList {
		return nil // Kanban, Graph and Insights are not one-line rows: wheel and tabs only
	}
	plain := ansi.Strip(lines[y])
	if hc, ok := inner(m.active()).(headingClicker); ok && hc.headingClick(plain, x) {
		return nil
	}
	sel, from, to := -1, 0, 0
	mark := m.th.GS("▸")
	for i, l := range lines {
		p := ansi.Strip(l)
		at := strings.Index(p, mark+" ")
		if at < 0 {
			at = strings.Index(p, mark+"+")
		}
		if at < 0 || m.borderLine(p) {
			continue
		}
		sel = i
		from = lipgloss.Width(p[:at]) // the list's own columns: from its left edge to its right border
		to = lipgloss.Width(p)
		if r := strings.Index(p[at:], m.th.G("│")); r >= 0 {
			to = from + lipgloss.Width(p[at:at+r])
		}
		break
	}
	if sel < 0 || y == sel || x < from || x >= to || strings.TrimSpace(plain) == "" || m.borderLine(plain) {
		return nil
	}
	d := y - sel
	_, cmd := m.repeatKey(tea.KeyUp, tea.KeyDown, d < 0, max(d, -d))
	return cmd
}
