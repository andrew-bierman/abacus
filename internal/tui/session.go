package tui

import (
	"strings"
	"sync/atomic"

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

// sessionCounter hands out the cockpit's session IDs. Every Model gets a fresh one, and a
// rebuilt model (a session switch) gets one strictly greater than the model it replaces, so
// async results and timers from an abandoned session can be told apart from the current one.
var sessionCounter atomic.Uint64

// nextSessionID returns an ID strictly greater than after and than every ID handed out before.
func nextSessionID(after uint64) uint64 {
	for {
		cur := sessionCounter.Load()
		base := cur
		if after > base {
			base = after
		}
		next := base + 1
		if sessionCounter.CompareAndSwap(cur, next) {
			return next
		}
	}
}

// sessionSetter is implemented by sections that tag the async results and timers they create
// with the session ID they belong to.
type sessionSetter interface{ setSession(id uint64) }

// genSetter is implemented by sections whose timers carry a generation: a section built again while the
// cockpit runs starts at one no earlier section used, so a timer still out from that one is not taken for its own.
type genSetter interface{ setGen(gen int) }

// tagSectionSession gives a section the current session ID, looking behind a setup guard: the
// guarded section's inner section is the one that reads and polls.
func tagSectionSession(sec section, id uint64) {
	if s, ok := sec.(sessionSetter); ok {
		s.setSession(id)
	}
}

// staleSession reports whether msg was produced by a session the cockpit has since left. An
// untagged message (session 0, as unit tests and purely internal messages carry) is accepted;
// every async result and poll timer a live section produces carries a nonzero session ID.
func (m *Model) staleSession(msg tea.Msg) bool {
	var id uint64
	switch v := msg.(type) {
	case boardMsg:
		id = v.session
	case boardTickMsg:
		id = v.session
	case leasesMsg:
		id = v.session
	case leasesTickMsg:
		id = v.session
	case lambeViewMsg:
		id = v.session
	case lambeTickMsg:
		id = v.session
	case agentsMsg:
		id = v.session
	case agentsTickMsg:
		id = v.session
	case guideMsg:
		id = v.session
	case guideTickMsg:
		id = v.session
	case setupAppliedMsg:
		id = v.session
	case healthMsg:
		id = v.session
	case healthTickMsg:
		id = v.session
	case tasksMsg:
		id = v.session
	case taskSnapshotMsg:
		id = v.session
	case insightsMsg:
		id = v.session
	case histMsg:
		id = v.session
	case tasksPollMsg:
		id = v.session
	case tasksTickMsg:
		id = v.session
	case homeMsg:
		id = v.session
	case homePullsMsg:
		id = v.session
	case homeTickMsg:
		id = v.session
	case homePlanMsg:
		id = v.session
	case homeDoneMsg:
		id = v.session
	case workspaceMsg:
		id = v.session
	case wsOutputMsg:
		id = v.session
	case wsActionMsg:
		id = v.session
	default:
		return false
	}
	return id != 0 && id != m.sessionID
}

// sessionMsg carries the providers of the session switched to, and the session it was asked
// from so a switch overtaken by a newer one is dropped.
type sessionMsg struct {
	entries []core.Entry
	from    uint64
}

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
	from := m.sessionID
	return func() tea.Msg { return sessionMsg{entries: get(), from: from} }
}

// adopt rebuilds the cockpit over entries, in place, and keeps what the person had open: the tab, the size,
// the command history. Settings (ui.*) are read again for your own data; a demo shows everything.
func (m *Model) adopt(entries []core.Entry) (tea.Model, tea.Cmd) {
	if len(entries) == 0 {
		m.note = "that data is not available in this session"
		return m, nil
	}
	tabName := strings.ToLower(m.tabs[m.sel].name)
	if m.atHome {
		tabName = homeTab
	}
	var kept []core.Entry
	if !isDemo(m.entries) {
		kept = m.entries
	} else {
		kept = m.keptLive
	}
	nm := NewWithHandoff(entries, m.handoff, append(append([]Option(nil), m.opts...), WithTab(tabName), withSessionID(nextSessionID(m.sessionID)))...)
	nm.promptHist, nm.w, nm.h, nm.welcomeSeen = m.promptHist, m.w, m.h, m.welcomeSeen
	if isDemo(entries) {
		nm.keptLive = kept
		nm.note = "demo data: invented, nothing real is read. ctrl+d goes back"
	} else {
		nm.note = "showing your own data again"
	}
	left := m.left
	if m.watch != nil { // told to end now and waited for in Close: a feed that is slow to stop must not hold the screen
		m.watch.end()
		left = append(left, m.watch)
	}
	*m = *nm
	m.left = left
	var size tea.Cmd
	if m.w > 0 || m.h > 0 {
		_, size = m.Update(tea.WindowSizeMsg{Width: m.w, Height: m.h})
	}
	return m, tea.Batch(m.Init(), size)
}
