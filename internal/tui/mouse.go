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
	return m.welcome != nil || m.showHelp || m.search != nil || m.over != nil || m.settings != nil || m.prompt != nil || m.layerModal() || m.active().Capturing()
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

// rowSelector is implemented by the sections with one-line rows: selectRow moves the selection d rows
// from where it is, whatever else has the arrow keys, and does nothing when there is no such row.
type rowSelector interface{ selectRow(d int) }

// listLine is what one screen line of a list panel is.
type listLine int

const (
	lineOther    listLine = iota // a heading, a note, a legend, a border, a blank
	lineRow                      // a selectable row
	lineSelected                 // the selected row
	lineMore                     // the "+N more" line: what is under it is not the list any more
)

// listLine reads a plain screen line. A row is told by the two marker cells at the panel's left edge, so a
// marker glyph in a title is only text; headings, notes and legends start in the first of those cells.
func (m *Model) listLine(p string) listLine {
	p, ok := strings.CutPrefix(p, m.th.G("│")+" ")
	if !ok {
		return lineOther
	}
	text, _, _ := strings.Cut(p, m.th.G("│")) // up to the panel's right border
	switch mark := m.th.GS("▸"); {
	case strings.HasPrefix(p, mark+" "), strings.HasPrefix(p, mark+"+"):
		return lineSelected
	case strings.HasPrefix(p, m.th.GS("  ↕ +")):
		return lineMore
	case strings.TrimSpace(text) != "" && (strings.HasPrefix(p, "  ") || strings.HasPrefix(p, "+ ")): // "+": a marked task
		return lineRow
	}
	return lineOther
}

// clickBody acts on a click at column x of body line y. The row under the click is found from the
// rendered body: it is as many rows from the selected one as there are row lines between the two.
func (m *Model) clickBody(x, y int) tea.Cmd {
	rs, ok := inner(m.active()).(rowSelector)
	if !ok {
		return nil
	}
	lines := strings.Split(strings.TrimRight(m.active().View(), "\n"), "\n")
	if y < 0 || y >= len(lines) {
		return nil
	}
	if ts, ok := rs.(*tasksSection); ok && ts.list.cur != viewList {
		return nil // Kanban, Graph and Insights are not one-line rows: wheel and tabs only
	}
	plain := ansi.Strip(lines[y])
	if hc, ok := rs.(headingClicker); ok && hc.headingClick(plain, x) {
		return nil
	}
	border := m.th.G("│")
	list, _, _ := strings.Cut(strings.TrimPrefix(plain, border), border)
	if m.listLine(plain) != lineRow || x < 1 || x > lipgloss.Width(list) { // the list's own columns, not the detail beside it
		return nil
	}
	kinds, sel := make([]listLine, len(lines)), -1
	for i, l := range lines {
		if kinds[i] = m.listLine(ansi.Strip(l)); kinds[i] == lineSelected && sel < 0 {
			sel = i
		}
	}
	if sel < 0 {
		return nil
	}
	d := 1
	for _, k := range kinds[min(sel, y)+1 : max(sel, y)] {
		switch k {
		case lineMore:
			return nil
		case lineRow:
			d++
		}
	}
	if y < sel {
		d = -d
	}
	rs.selectRow(d)
	if h := m.activeHost(); h != nil { // as after a key: the new row may have a terminal to read
		return h.layer().captureCmd(h, false)
	}
	return nil
}
