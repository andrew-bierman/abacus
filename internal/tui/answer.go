package tui

import (
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

// answerAfter is how long a question has to be on screen, with no other key pressed, before y answers it. Keys
// that were read together arrive as separate messages when a space or a return is among them, a moment apart and
// with a frame drawn between each, so only time tells a y typed ahead from an answer. It is less than anybody
// needs to read a plan. Tests that press keys one after another set it to zero.
var answerAfter = 150 * time.Millisecond

// asksYes is whether a question that y would answer has the keys now, on any of the screens that ask one.
func (m *Model) asksYes() bool {
	switch {
	case m.welcome != nil:
		return m.welcome.plan != nil
	case m.search != nil || m.prompt != nil || m.over != nil || m.showHelp:
		return false
	case m.settings != nil:
		return m.settings.staged != nil || m.settings.pane == paneDiagnostics && m.doctor.Capturing()
	case m.typesText() || !m.layerModal() && !m.active().Capturing():
		return false
	}
	return key.Matches(runeOf('y'), m.sectionBindings()...) // every confirm screen offers its y on the footer
}

// noteQuestion starts the wait when a question appears, by a key or by an answer that came in.
func (m *Model) noteQuestion() {
	was := m.asking
	if m.asking = m.asksYes(); m.asking && !was {
		m.quiet = time.Now()
	}
}

// tooSoon is whether k is a y that cannot be an answer yet. Every key starts the wait again.
func (m *Model) tooSoon(k tea.KeyMsg) bool {
	since := time.Since(m.quiet)
	m.quiet = time.Now()
	return m.asksYes() && k.String() == "y" && since < m.answerAfter
}
