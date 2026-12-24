package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

func sessionGuardSections(m *Model) (board *boardSection, leases *leasesSection, queues *lambeSection, agents *agentsSection) {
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

func liveGuardEntries() []core.Entry {
	return entriesFor(fake("bd", core.Ready))
}

// A live read that was in flight when the cockpit switched to demo data must not touch the demo
// view or any section's state, and a switch requested by an earlier session must be dropped.
// A switch command captures its session when requested, so two switches queued in one session do
// not let the second one adopt again after the first has landed.
func TestSessionGuardDropsQueuedSwitchRequestedInOldSession(t *testing.T) {
	m := sized(New(liveGuardEntries(), WithTheme(asciiTheme()), WithSessions(demoEntries, nil)), 120, 40).(*Model)
	old := m.sessionID
	first := m.switchSession(true)
	second := m.switchSession(true)
	if first == nil || second == nil {
		t.Fatal("expected both switch commands to be created")
	}
	msg1, ok := first().(sessionMsg)
	if !ok || msg1.from != old {
		t.Fatalf("first switch from = %#v, want %d", msg1, old)
	}
	tm, _ := m.Update(msg1)
	nm := tm.(*Model)
	if nm.sessionID <= old {
		t.Fatalf("first switch did not adopt a newer session: %d -> %d", old, nm.sessionID)
	}
	msg2, ok := second().(sessionMsg)
	if !ok {
		t.Fatalf("queued switch produced %T", second())
	}
	if msg2.from != old {
		t.Fatalf("queued switch cmd captured lazily: from=%d, want old session %d", msg2.from, old)
	}
	if next, cmd := nm.Update(msg2); cmd != nil || next.(*Model) != nm {
		t.Fatalf("stale queued switch was accepted: session %d -> %d, cmd=%v", nm.sessionID, next.(*Model).sessionID, cmd != nil)
	}
}

func TestSessionGuardDropsStaleLiveReadsAfterDemoSwitch(t *testing.T) {
	m := sized(New(liveGuardEntries(), WithTheme(asciiTheme()), WithSessions(demoEntries, nil)), 120, 40).(*Model)
	oldID := m.sessionID
	if oldID == 0 {
		t.Fatal("a new Model must have a nonzero session ID")
	}
	if other := New(liveGuardEntries(), WithTheme(asciiTheme())); other.sessionID == oldID {
		t.Fatalf("session IDs must be unique: %d", other.sessionID)
	}

	cmd := m.switchSession(true)
	if cmd == nil {
		t.Fatal("no switch command")
	}
	msg := cmd()
	sm, ok := msg.(sessionMsg)
	if !ok || sm.from != oldID || !isDemo(sm.entries) {
		t.Fatalf("switch message = %#v", msg)
	}
	tm, _ := m.Update(sm) // run only the switch itself, never the timer batch
	nm := tm.(*Model)
	if nm.sessionID <= oldID {
		t.Fatalf("demo session ID %d is not newer than %d", nm.sessionID, oldID)
	}
	if !isDemo(nm.entries) || !strings.Contains(nm.note, "demo data") {
		t.Fatalf("switch did not land on demo data: %q", nm.note)
	}

	board, leases, queues, agents := sessionGuardSections(nm)
	if board == nil || leases == nil || queues == nil || agents == nil {
		t.Fatalf("missing demo sections: board=%v leases=%v queues=%v agents=%v", board, leases, queues, agents)
	}
	for name, got := range map[string]uint64{
		"board": board.session, "leases": leases.session, "queues": queues.session, "agents": agents.session,
	} {
		if got != nm.sessionID {
			t.Fatalf("%s section session = %d, want %d", name, got, nm.sessionID)
		}
	}

	// Every section's read is stamped with the current session when created.
	checks := []struct {
		name string
		msg  tea.Msg
		want uint64
	}{
		{"board", board.fetch()(), nm.sessionID},
		{"leases", leases.fetch()(), nm.sessionID},
		{"queues", queues.fetch()(), nm.sessionID},
		{"agents", agents.fetch()(), nm.sessionID},
	}
	for _, c := range checks {
		var got uint64
		switch v := c.msg.(type) {
		case boardMsg:
			got = v.session
		case leasesMsg:
			got = v.session
		case lambeViewMsg:
			got = v.session
		case agentsMsg:
			got = v.session
		default:
			t.Fatalf("%s fetch produced %T", c.name, c.msg)
		}
		if got != c.want {
			t.Fatalf("%s fetch session = %d, want %d", c.name, got, c.want)
		}
	}

	fetchesBefore := board.fetches
	viewBefore := nm.View()
	staleReads := []tea.Msg{
		boardMsg{report: fixtureBoard(), session: oldID},
		leasesMsg{read: leasesReport(core.Lease{Resource: "stale-lease", State: core.LeaseHeld}), session: oldID},
		lambeViewMsg{err: errors.New("stale queues read"), session: oldID},
		agentsMsg{report: fixtureAgents(), session: oldID},
	}
	for _, stale := range staleReads {
		next, cmd := nm.Update(stale)
		if cmd != nil {
			t.Fatalf("stale %T returned a command", stale)
		}
		if next.(*Model) != nm {
			t.Fatalf("stale %T replaced the model", stale)
		}
	}
	if got := nm.View(); got != viewBefore {
		t.Fatalf("stale live reads mutated the demo view:\nbefore:\n%s\nafter:\n%s", viewBefore, got)
	}
	if board.loaded || leases.loaded || queues.loaded || agents.loaded {
		t.Fatalf("stale live reads mutated section state: board=%v leases=%v queues=%v agents=%v",
			board.loaded, leases.loaded, queues.loaded, agents.loaded)
	}
	if board.fetches != fetchesBefore {
		t.Fatalf("stale reads started fetches: %d -> %d", fetchesBefore, board.fetches)
	}

	// A switch message produced by the old session must not rebuild the newer session.
	if next, cmd := nm.Update(sessionMsg{entries: demoEntries(), from: oldID}); cmd != nil || next.(*Model).sessionID != nm.sessionID {
		t.Fatal("a sessionMsg from an abandoned session adopted")
	}
}

// Guided sections and the header health check are async too: old-session probe results, setup
// outcomes, health reads and timers must not touch the new session.
func TestSessionGuardDropsStaleGuideAndHealthMessages(t *testing.T) {
	bd := &freshBd{Fake: fake("bd", core.Ready)}
	en := []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready}}}
	setup := core.NewSetup(en, core.SetupOptions{})
	m := sized(New(en, WithTheme(asciiTheme()), WithSetup(setup), WithSessions(demoEntries, nil)), 120, 40).(*Model)
	old := m.sessionID
	var guided *guidedSection
	for _, tb := range m.tabs {
		if g, ok := tb.sec.(*guidedSection); ok {
			guided = g
			break
		}
	}
	if guided == nil {
		t.Fatal("live model should have a guided Tasks section")
	}
	if got := guided.probe()().(guideMsg); got.session != old {
		t.Fatalf("probe session = %d, want %d", got.session, old)
	}

	cmd := m.switchSession(true)
	tm, _ := m.Update(cmd())
	nm := tm.(*Model)
	if nm.sessionID <= old {
		t.Fatalf("switch session %d is not newer than %d", nm.sessionID, old)
	}
	nm.health = healthMsg{level: core.HealthOK}
	viewBefore := nm.View()
	stale := []tea.Msg{
		guideMsg{domain: core.DomainTasks, g: &core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "stale guide"}, session: old},
		guideTickMsg{domain: core.DomainTasks, session: old},
		setupAppliedMsg{domain: core.DomainTasks, msg: "stale applied", err: errors.New("stale"), session: old},
		healthMsg{level: core.HealthBlocked, n: 9, seq: nm.healthSeq, session: old},
		healthTickMsg{session: old},
	}
	for _, msg := range stale {
		if next, cmd := nm.Update(msg); cmd != nil || next.(*Model) != nm {
			t.Fatalf("stale %T was accepted: cmd=%v", msg, cmd != nil)
		}
	}
	if got := nm.View(); got != viewBefore {
		t.Fatalf("stale guide/health messages mutated the view:\nbefore:\n%s\nafter:\n%s", viewBefore, got)
	}
	if nm.health.level != core.HealthOK {
		t.Fatalf("stale health read mutated health: %q", nm.health.level)
	}
}

// The central Model.Update guard must also drop tasks reads and timers from an abandoned session
// before broadcast, so a stale live read cannot even reach the demo tasks section.
func TestModelDropsStaleTasksReadsAndTicks(t *testing.T) {
	bd := &freshBd{Fake: fake("bd", core.Ready)}
	en := []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready}}}
	setup := core.NewSetup(en, core.SetupOptions{})
	m := sized(New(en, WithTheme(asciiTheme()), WithSetup(setup), WithSessions(demoEntries, nil)), 120, 40).(*Model)
	old := m.sessionID
	cmd := m.switchSession(true)
	tm, _ := m.Update(cmd())
	nm := tm.(*Model)
	if nm.sessionID <= old {
		t.Fatalf("switch session %d is not newer than %d", nm.sessionID, old)
	}
	viewBefore := nm.View()
	stale := []tea.Msg{
		tasksMsg{report: fixtureTasks(), gen: 0, session: old},
		taskSnapshotMsg{snap: fallbackAsSnapshot(fixtureTasks().Recent), gen: 0, session: old},
		insightsMsg{report: fixtureInsights(), gen: 0, session: old},
		histMsg{id: "ac-1", gen: 0, session: old},
		tasksPollMsg{fp: "stale-fp", gen: 0, session: old},
		tasksTickMsg{gen: 0, session: old},
	}
	for _, msg := range stale {
		if !nm.staleSession(msg) {
			t.Fatalf("%T from old session %d not recognized as stale", msg, old)
		}
		if next, cmd := nm.Update(msg); cmd != nil || next.(*Model) != nm {
			t.Fatalf("stale %T was accepted: cmd=%v", msg, cmd != nil)
		}
	}
	if got := nm.View(); got != viewBefore {
		t.Fatalf("stale tasks messages mutated the view:\nbefore:\n%s\nafter:\n%s", viewBefore, got)
	}
	for _, tb := range nm.tabs {
		if ts, ok := inner(tb.sec).(*tasksSection); ok && ts.loaded {
			t.Fatal("stale tasks read reached the demo tasks section")
		}
	}
}

func TestGuidedSectionDropsStaleSessionGuideMessagesAndTicks(t *testing.T) {
	bd := &freshBd{Fake: fake("bd", core.Ready)}
	en := []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready}}}
	setup := core.NewSetup(en, core.SetupOptions{})
	g := newGuidedSection(core.DomainTasks, newNotConnectedSection(core.Header{Domain: core.DomainTasks, State: core.NotConnected}, nil), setup)
	g.setSession(42)
	g.gen = 3
	g.active = true
	staleGuide := &core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "stale"}
	if _, cmd := g.Update(guideMsg{domain: core.DomainTasks, g: staleGuide, session: 41}); cmd != nil || g.guide != nil {
		t.Fatal("stale guideMsg applied")
	}
	if _, cmd := g.Update(guideTickMsg{domain: core.DomainTasks, gen: g.gen, session: 41}); cmd != nil {
		t.Fatal("stale-session guideTickMsg re-armed/probed")
	}
	if _, cmd := g.Update(guideTickMsg{domain: core.DomainTasks, gen: g.gen - 1, session: 42}); cmd != nil {
		t.Fatal("old-gen guideTickMsg re-armed/probed")
	}
	if _, cmd := g.Update(setupAppliedMsg{domain: core.DomainTasks, msg: "stale", err: errors.New("stale"), session: 41}); cmd != nil || g.notice != "" || g.mode != guidedList {
		t.Fatal("stale setupAppliedMsg applied")
	}
	if _, cmd := g.Update(guideTickMsg{domain: core.DomainTasks, gen: g.gen, session: 42}); cmd == nil {
		t.Fatal("current-session guideTickMsg must probe/re-arm")
	}
	if _, _ = g.Update(guideMsg{domain: core.DomainTasks, g: staleGuide, session: 42}); g.guide == nil {
		t.Fatal("current-session guideMsg not accepted")
	}
}

func TestHealthReadCarriesCurrentSession(t *testing.T) {
	m := sized(New(liveGuardEntries(), WithTheme(asciiTheme())), 120, 40).(*Model)
	cmd := m.healthCmd()
	if cmd == nil {
		t.Fatal("live model must start a health read")
	}
	msg, ok := cmd().(healthMsg)
	if !ok || msg.session != m.sessionID {
		t.Fatalf("health read = %#v, want session %d", msg, m.sessionID)
	}
}

// Repeated switches must leave old tick chains dead: a tick from any earlier session carries that
// session's ID and is dropped before broadcast, so it starts no fetch and arms no new timer.
func TestSessionGuardStaleTicksDoNotMultiplyAcrossRepeatedSwitches(t *testing.T) {
	m := sized(New(liveGuardEntries(), WithTheme(asciiTheme()), WithSessions(demoEntries, nil)), 120, 40).(*Model)
	ids := []uint64{m.sessionID}
	toDemo := true
	for i := 0; i < 5; i++ { // odd count: the final session is demo, which has all four sections
		cmd := m.switchSession(toDemo)
		if cmd == nil {
			t.Fatalf("switch %d refused", i)
		}
		tm, _ := m.Update(cmd()) // discard the adapter's timer batch: only the switch matters here
		m = tm.(*Model)
		if m.sessionID <= ids[len(ids)-1] {
			t.Fatalf("switch %d session ID %d is not newer than %d", i, m.sessionID, ids[len(ids)-1])
		}
		ids = append(ids, m.sessionID)
		toDemo = !toDemo
	}

	board, leases, queues, agents := sessionGuardSections(m)
	if board == nil || leases == nil || queues == nil || agents == nil {
		t.Fatal("missing sections after repeated switches")
	}
	viewBefore := m.View()
	fetchesBefore := board.fetches
	delivered := 0
	for _, oldID := range ids[:len(ids)-1] {
		if oldID == m.sessionID {
			t.Fatalf("old session ID equals current %d", oldID)
		}
		staleTicks := []tea.Msg{
			boardTickMsg{gen: board.gen, session: oldID},
			leasesTickMsg{gen: leases.gen, session: oldID},
			lambeTickMsg{gen: queues.gen, session: oldID},
			agentsTickMsg{gen: agents.gen, session: oldID},
		}
		for _, tick := range staleTicks {
			if !m.staleSession(tick) {
				t.Fatalf("tick %#v not recognized as stale for session %d", tick, m.sessionID)
			}
			if _, cmd := m.Update(tick); cmd != nil {
				t.Fatalf("stale tick %T from session %d armed a command (pending timers multiply)", tick, oldID)
			}
			delivered++
		}
	}
	if delivered != 4*(len(ids)-1) {
		t.Fatalf("delivered %d stale ticks, want %d", delivered, 4*(len(ids)-1))
	}
	if board.fetches != fetchesBefore {
		t.Fatalf("stale ticks started fetches: %d -> %d", fetchesBefore, board.fetches)
	}
	if got := m.View(); got != viewBefore {
		t.Fatalf("stale ticks mutated the view:\nbefore:\n%s\nafter:\n%s", viewBefore, got)
	}

	// Section-level guards also reject a stale tick if one is delivered directly.
	if _, cmd := board.Update(boardTickMsg{gen: board.gen, session: ids[0]}); cmd != nil {
		t.Fatal("board section accepted a stale-session tick")
	}
	if _, cmd := leases.Update(leasesTickMsg{gen: leases.gen, session: ids[0]}); cmd != nil {
		t.Fatal("leases section accepted a stale-session tick")
	}
	if _, cmd := queues.Update(lambeTickMsg{gen: queues.gen, session: ids[0]}); cmd != nil {
		t.Fatal("queues section accepted a stale-session tick")
	}
	if _, cmd := agents.Update(agentsTickMsg{gen: agents.gen, session: ids[0]}); cmd != nil {
		t.Fatal("agents section accepted a stale-session tick")
	}
}
