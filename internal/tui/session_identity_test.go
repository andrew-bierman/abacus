package tui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

// sessionIdentityLeaseFake is a real (non-demo) lease provider for the live side of the switch tests.
type sessionIdentityLeaseFake struct {
	*modtest.Fake
	report core.LeasesReport
}

func (p sessionIdentityLeaseFake) Leases(context.Context) (core.LeasesReport, error) {
	return p.report, nil
}

// sessionIdentityLiveEntries resolves real sections for all four domain tabs while staying off the
// network and subprocesses: fake board/leases providers and a Lambe module over an empty temp state dir.
func sessionIdentityLiveEntries(t *testing.T) []core.Entry {
	t.Helper()
	board := boardProv{named: named{
		Fake: &modtest.Fake{IDStr: "board", Det: core.Detection{State: core.Ready, Version: "0.54.0"}},
		name: "Board",
	}}
	leases := sessionIdentityLeaseFake{
		Fake: &modtest.Fake{IDStr: "leases", Det: core.Detection{State: core.Ready, Version: "1.0.0"}},
		report: core.LeasesReport{
			Header: core.Header{Source: core.SourceLive},
			Leases: []core.Lease{{Resource: "ac-1", State: core.LeaseHeld, Holder: "alice"}},
		},
	}
	queues := lambe.New(lambe.Options{StateDir: t.TempDir()})
	return []core.Entry{
		{Module: board, Detection: board.Det},
		{Module: leases, Detection: leases.Det},
		{Module: queues, Detection: core.Detection{State: core.Ready, Version: "live-test"}},
	}
}

func sessionIdentitySections(m *Model) (board *boardSection, leases *leasesSection, queues *lambeSection, agents *agentsSection) {
	for _, t := range m.tabs {
		switch s := inner(t.sec).(type) {
		case *boardSection:
			board = s
		case *leasesSection:
			leases = s
		case *lambeSection:
			queues = s
		case *agentsSection:
			agents = s
		}
	}
	return board, leases, queues, agents
}

func sessionIdentityMustSections(t *testing.T, m *Model) (*boardSection, *leasesSection, *lambeSection, *agentsSection) {
	t.Helper()
	board, leases, queues, agents := sessionIdentitySections(m)
	if board == nil || leases == nil || queues == nil || agents == nil {
		t.Fatalf("missing sections: board=%v leases=%v queues=%v agents=%v", board, leases, queues, agents)
	}
	return board, leases, queues, agents
}

// A live fetch started in one session, delivered after switching to demo through the real switch
// path, must not change the demo view or any section's state (read or tick).
func TestSessionIdentityStaleLiveReadsAndTicksDoNotTouchDemoAfterSwitch(t *testing.T) {
	m := sized(New(sessionIdentityLiveEntries(t), WithTheme(asciiTheme()), WithSessions(demoEntries, nil)), 120, 40).(*Model)
	oldID := m.sessionID
	if oldID == 0 {
		t.Fatal("a new Model must have a nonzero session ID")
	}
	liveBoard, liveLeases, liveQueues, liveAgents := sessionIdentityMustSections(t, m)
	oldGens := []int{liveBoard.gen, liveLeases.gen, liveQueues.gen, liveAgents.gen}

	// Start one live read per section; these are the in-flight results when the switch happens.
	liveReads := []tea.Msg{
		liveBoard.fetch()(),
		liveLeases.fetch()(),
		liveQueues.fetch()(),
		liveAgents.fetch()(),
	}
	wantTypes := []string{"boardMsg", "leasesMsg", "lambeViewMsg", "agentsMsg"}
	for i, msg := range liveReads {
		var gotSession uint64
		var gotType string
		switch v := msg.(type) {
		case boardMsg:
			gotType, gotSession = "boardMsg", v.session
		case leasesMsg:
			gotType, gotSession = "leasesMsg", v.session
		case lambeViewMsg:
			gotType, gotSession = "lambeViewMsg", v.session
		case agentsMsg:
			gotType, gotSession = "agentsMsg", v.session
		default:
			t.Fatalf("live fetch %d produced %T", i, msg)
		}
		if gotType != wantTypes[i] {
			t.Fatalf("live fetch %d produced %s, want %s", i, gotType, wantTypes[i])
		}
		if gotSession != oldID {
			t.Fatalf("live %s session = %d, want old session %d", gotType, gotSession, oldID)
		}
	}

	// Switch to demo data through the session switch path.
	switchCmd := m.switchSession(true)
	if switchCmd == nil {
		t.Fatal("switching to demo data is not available")
	}
	sm, ok := switchCmd().(sessionMsg)
	if !ok || sm.from != oldID || !isDemo(sm.entries) {
		t.Fatalf("switch command produced %#v", sm)
	}
	tm, _ := m.Update(sm) // do not run the fresh session's timer batch
	nm := tm.(*Model)
	if nm.sessionID <= oldID {
		t.Fatalf("demo session ID %d is not newer than old %d", nm.sessionID, oldID)
	}
	if !isDemo(nm.entries) {
		t.Fatal("switch did not land on demo data")
	}

	board, leases, queues, agents := sessionIdentityMustSections(t, nm)
	for name, got := range map[string]uint64{
		"board": board.session, "leases": leases.session, "queues": queues.session, "agents": agents.session,
	} {
		if got != nm.sessionID {
			t.Fatalf("%s section session = %d, want %d", name, got, nm.sessionID)
		}
	}

	viewBefore := nm.View()
	fetchesBefore := board.fetches
	stateBefore := [6]bool{board.loaded, board.busy, leases.loaded, queues.loaded, queues.busy, agents.loaded}

	// Stale reads (produced by the live session) are dropped at the model boundary.
	for _, stale := range liveReads {
		next, cmd := nm.Update(stale)
		if cmd != nil {
			t.Fatalf("stale %T returned a command", stale)
		}
		if next.(*Model) != nm {
			t.Fatalf("stale %T replaced the model", stale)
		}
	}

	// Stale ticks carrying the old session (and an old generation) are dropped too.
	staleTicks := []tea.Msg{
		boardTickMsg{gen: oldGens[0], session: oldID},
		leasesTickMsg{gen: oldGens[1], session: oldID},
		lambeTickMsg{gen: oldGens[2], session: oldID},
		agentsTickMsg{gen: oldGens[3], session: oldID},
	}
	for _, stale := range staleTicks {
		next, cmd := nm.Update(stale)
		if cmd != nil {
			t.Fatalf("stale tick %T from session %d armed a command", stale, oldID)
		}
		if next.(*Model) != nm {
			t.Fatalf("stale tick %T replaced the model", stale)
		}
	}

	// A current-session tick whose generation predates the demo session is also ignored.
	oldGenTicks := []tea.Msg{
		boardTickMsg{gen: board.gen - 1, session: nm.sessionID},
		leasesTickMsg{gen: leases.gen - 1, session: nm.sessionID},
		lambeTickMsg{gen: queues.gen - 1, session: nm.sessionID},
		agentsTickMsg{gen: agents.gen - 1, session: nm.sessionID},
	}
	for _, stale := range oldGenTicks {
		if _, cmd := nm.Update(stale); cmd != nil {
			t.Fatalf("old-generation tick %T returned a command", stale)
		}
	}

	if got := nm.View(); got != viewBefore {
		t.Fatalf("stale live messages mutated the demo view:\nbefore:\n%s\nafter:\n%s", viewBefore, got)
	}
	stateAfter := [6]bool{board.loaded, board.busy, leases.loaded, queues.loaded, queues.busy, agents.loaded}
	if stateAfter != stateBefore {
		t.Fatalf("stale live messages mutated demo section state: before=%v after=%v", stateBefore, stateAfter)
	}
	if board.fetches != fetchesBefore {
		t.Fatalf("stale messages started board fetches: %d -> %d", fetchesBefore, board.fetches)
	}

	// A switch command asked by the abandoned live session must not rebuild the demo session.
	if next, cmd := nm.Update(sessionMsg{entries: demoEntries(), from: oldID}); cmd != nil || next.(*Model).sessionID != nm.sessionID {
		t.Fatal("a sessionMsg from the abandoned live session adopted")
	}
}

// Repeated sessions must leave every earlier timer chain dead: all ticks stamped by any old
// session are ignored and re-arm nothing, while only a current-session/current-generation tick
// schedules its section's next read.
func TestSessionIdentityRepeatedSwitchesDoNotMultiplyPendingTimerChains(t *testing.T) {
	m := sized(New(sessionIdentityLiveEntries(t), WithTheme(asciiTheme()), WithSessions(demoEntries, nil)), 120, 40).(*Model)
	ids := []uint64{m.sessionID}
	var oldTicks []tea.Msg
	toDemo := true
	for i := 0; i < 6; i++ {
		oldID := m.sessionID
		board, leases, queues, agents := sessionIdentityMustSections(t, m)
		// These represent the tick timers already armed by this session before the switch.
		oldTicks = append(oldTicks,
			boardTickMsg{gen: board.gen, session: oldID},
			leasesTickMsg{gen: leases.gen, session: oldID},
			lambeTickMsg{gen: queues.gen, session: oldID},
			agentsTickMsg{gen: agents.gen, session: oldID},
		)
		cmd := m.switchSession(toDemo)
		if cmd == nil {
			t.Fatalf("switch %d refused", i)
		}
		sm, ok := cmd().(sessionMsg)
		if !ok || sm.from != oldID {
			t.Fatalf("switch %d produced %#v from session %d", i, sm, oldID)
		}
		tm, _ := m.Update(sm) // drop the new session's initial timer batch
		m = tm.(*Model)
		if m.sessionID <= oldID {
			t.Fatalf("switch %d session ID %d is not newer than %d", i, m.sessionID, oldID)
		}
		ids = append(ids, m.sessionID)
		toDemo = !toDemo
	}
	if len(ids) != 7 {
		t.Fatalf("got %d sessions, want 7", len(ids))
	}

	board, leases, queues, agents := sessionIdentityMustSections(t, m)
	viewBefore := m.View()
	fetchesBefore := board.fetches
	for i, stale := range oldTicks {
		var session uint64
		switch v := stale.(type) {
		case boardTickMsg:
			session = v.session
		case leasesTickMsg:
			session = v.session
		case lambeTickMsg:
			session = v.session
		case agentsTickMsg:
			session = v.session
		}
		if session == m.sessionID || session == 0 {
			t.Fatalf("old tick %d carries session %d, current is %d", i, session, m.sessionID)
		}
		next, cmd := m.Update(stale)
		if cmd != nil {
			t.Fatalf("old tick %T from session %d armed a command after repeated switches (pending timers multiply)", stale, session)
		}
		if next.(*Model) != m {
			t.Fatalf("old tick %T replaced the model", stale)
		}
	}

	// Old generation within the current session is ignored by the owning section as well.
	for _, stale := range []tea.Msg{
		boardTickMsg{gen: board.gen - 1, session: m.sessionID},
		leasesTickMsg{gen: leases.gen - 1, session: m.sessionID},
		lambeTickMsg{gen: queues.gen - 1, session: m.sessionID},
		agentsTickMsg{gen: agents.gen - 1, session: m.sessionID},
	} {
		if _, cmd := m.Update(stale); cmd != nil {
			t.Fatalf("old-generation tick %T armed a command", stale)
		}
	}
	if got := m.View(); got != viewBefore {
		t.Fatalf("old ticks mutated the view:\nbefore:\n%s\nafter:\n%s", viewBefore, got)
	}
	if board.fetches != fetchesBefore {
		t.Fatalf("old ticks started board fetches: %d -> %d", fetchesBefore, board.fetches)
	}

	// Only the current session/generation tick arms exactly one next timer for the section.
	rearms := 0
	leases.tick = func() tea.Cmd { rearms++; return nil }
	leases.busy = false // the read this session began with has answered
	if _, cmd := leases.Update(leasesTickMsg{gen: leases.gen, session: m.sessionID}); cmd == nil || rearms != 1 {
		t.Fatalf("current leases tick re-armed %d timer(s), want 1 (cmd=%v)", rearms, cmd != nil)
	}
}
