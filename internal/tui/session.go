package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

// In-app switch between your own data and the invented demo data (ctrl+d, `:demo`, `:live`, or d on the
// first-run screen). The cockpit is rebuilt over the other set of providers, in place: the program keeps
// its Model, so nothing outside has to know. Nothing is written by either direction; your own session's
// providers are kept while the demo shows, so coming back needs no new detection.

// WithSessions tells the cockpit how to get the demo providers and, when it started on demo data, your own.
// Either may be nil: the switch in that direction is then not offered.
func WithSessions(demo, live func() []core.Entry) Option {
	return func(c *config) { c.demoEntries, c.liveEntries = demo, live }
}

var keyDemo = key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("ctrl+d", "demo data"))

// sessionMsg carries the providers of the session switched to.
type sessionMsg struct{ entries []core.Entry }

// canSwitch is whether the switch to demo data (toDemo) or back to your own data is available now.
func (m *Model) canSwitch(toDemo bool) bool {
	if toDemo {
		return m.demoEntries != nil
	}
	return m.keptLive != nil || m.liveEntries != nil
}

// demoKey is the global key, worded for the direction it goes; disabled when that direction is not available.
func (m *Model) demoKey() key.Binding {
	b := keyDemo
	if isDemo(m.entries) {
		b.SetHelp("ctrl+d", "your data")
	}
	b.SetEnabled(m.canSwitch(!isDemo(m.entries)))
	return b
}

// switchSession starts the switch; the providers arrive as a sessionMsg.
func (m *Model) switchSession(toDemo bool) tea.Cmd {
	if toDemo == isDemo(m.entries) {
		if toDemo {
			m.note = "already showing demo data"
		} else {
			m.note = "already showing your own data"
		}
		return nil
	}
	if !m.canSwitch(toDemo) {
		m.note = "that data is not available in this session"
		return nil
	}
	var get func() []core.Entry
	switch {
	case toDemo:
		get = m.demoEntries
	case m.keptLive != nil:
		kept := m.keptLive
		get = func() []core.Entry { return kept }
	default:
		get = m.liveEntries
	}
	return func() tea.Msg { return sessionMsg{entries: get()} }
}

// adopt rebuilds the cockpit over entries, in place, and keeps what the person had open: the tab, the size,
// the command history. Settings (ui.*) are read again for your own data; a demo shows everything.
func (m *Model) adopt(entries []core.Entry) (tea.Model, tea.Cmd) {
	if len(entries) == 0 {
		m.note = "that data is not available in this session"
		return m, nil
	}
	tabName := strings.ToLower(m.tabs[m.sel].name)
	var kept []core.Entry
	if !isDemo(m.entries) {
		kept = m.entries
	} else {
		kept = m.keptLive
	}
	nm := NewWithHandoff(entries, m.handoff, append(append([]Option(nil), m.opts...), WithTab(tabName))...)
	nm.promptHist, nm.w, nm.h, nm.welcomeSeen = m.promptHist, m.w, m.h, m.welcomeSeen
	if isDemo(entries) {
		nm.keptLive = kept
		nm.note = "demo data: invented, nothing real is read. ctrl+d goes back"
	} else {
		nm.note = "showing your own data again"
	}
	m.Close()
	*m = *nm
	var size tea.Cmd
	if m.w > 0 || m.h > 0 {
		_, size = m.Update(tea.WindowSizeMsg{Width: m.w, Height: m.h})
	}
	return m, tea.Batch(m.Init(), size)
}
