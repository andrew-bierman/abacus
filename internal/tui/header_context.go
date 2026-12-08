package tui

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The header context (k9s keeps its cluster and context in the header): from bpWide columns the
// right side of the tab-bar row says which tracker and board this is and how many tasks there are.
// The data is core.ContextLine; this file only decides how much of it fits. It never pushes the tab
// bar: the parts are dropped from the least important end, and the first is cut with an ellipsis
// before anything is wrapped.

// contextLine gathers the context from the sections that have some and the board target the shell
// was built with.
func (m *Model) contextLine() core.ContextLine {
	var c core.ContextLine
	for _, t := range m.tabs {
		if cx, ok := inner(t.sec).(contexter); ok {
			c = cx.contextLine()
		}
	}
	c.Board = m.boardTarget
	if c.Board == core.BoardTarget("") {
		for _, t := range m.tabs {
			if board, ok := t.sec.(*boardSection); ok && (!board.loaded || board.err != nil) {
				c.Board = ""
				break
			}
		}
	}
	return c
}

// contextMinRoom is the least room, in cells, worth drawing context in; contextMinName the least
// worth keeping of a tracker name that has to be cut to leave room for the count.
const (
	contextMinRoom = 8
	contextMinName = 4
)

// withContext right-aligns the context on the tab-bar line when there is room for it, leaving
// reserve cells at the right edge for the health indicator.
func (m *Model) withContext(line string, w, reserve int) string {
	if w < bpWide {
		return line
	}
	w -= reserve
	room := w - lipgloss.Width(line) - 2
	if room < contextMinRoom {
		return line
	}
	c := m.contextLine()
	parts := c.Parts()
	for i := range parts {
		parts[i] = m.th.Sep(parts[i])
	}
	sep := " " + m.th.G("·") + " "
	for len(parts) > 1 && lipgloss.Width(strings.Join(parts, sep)) > room {
		if len(parts) == 2 && c.HaveTasks && strings.TrimSpace(c.Tracker) != "" { // tracker and count: the name is cut before the count goes
			if keep := room - lipgloss.Width(sep+parts[1]); keep >= contextMinName {
				parts[0] = m.th.Trunc(parts[0], keep)
				break
			}
		}
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 {
		return line
	}
	text := m.th.Trunc(strings.Join(parts, sep), room)
	return line + strings.Repeat(" ", w-lipgloss.Width(line)-lipgloss.Width(text)) + m.th.Text(KindMuted, text)
}

// healthForms are the header indicator's wordings, longest first; the first that fits is drawn. The
// glyph differs by level (● ok, … preparing, ! needs attention, × blocked) and so do the words, so the level
// survives NO_COLOR; the color is additive. Nothing is drawn until the first read arrives, or in a
// demo session.
func (m *Model) healthForms() []string {
	f := m.healthFormsAll()
	if m.ui.DoctorDetailsHidden() && len(f) > 1 { // the shortest form: the mark (and the count when something is wrong)
		return f[len(f)-1:]
	}
	return f
}

func (m *Model) healthFormsAll() []string {
	th, n := m.th, strconv.Itoa(m.health.n)
	key := th.Text(KindMuted, " "+th.G("·")+" D")
	switch m.health.level {
	case core.HealthOK:
		g := th.Text(KindOK, th.G("●"))
		return []string{g + th.Text(KindMuted, " ok "+th.G("·")+" D"), g + th.Text(KindMuted, " ok"), g}
	case core.HealthPreparing:
		g := th.Text(KindMuted, th.G1("…"))
		words := g + " " + th.Text(KindMuted, "preparing")
		return []string{words + key, words, g}
	case core.HealthSetup:
		g := th.Text(KindMuted, th.G1("…"))
		words := g + " " + th.Text(KindMuted, "finish setup")
		return []string{words + key, words, g}
	case core.HealthAttention:
		g := th.Text(KindWarn, "!")
		words := g + " " + th.Text(KindWarn, n+" need attention")
		return []string{words + key, words, g + " " + th.Text(KindWarn, n)}
	case core.HealthBlocked:
		g := th.Text(KindFail, th.G("×"))
		words := g + " " + th.Text(KindFail, n+" blocked")
		return []string{words + key, words, g + " " + th.Text(KindFail, n)}
	}
	return nil
}
