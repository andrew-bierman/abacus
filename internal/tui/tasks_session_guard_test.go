package tui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/demo"
)

func tasksGuardRig(t *testing.T) (*tasksSection, *liveProv, *liveClock) {
	t.Helper()
	c := &liveClock{t: goldenNow}
	old := nowFn
	nowFn = c.now
	t.Cleanup(func() { nowFn = old })
	p := &liveProv{clock: c, snap: fixtureSnapshot(), fp: "fp-1"}
	s := newTasksSection(core.Providers{Tasks: p, Source: p, Fingerprint: p, History: p}, &config{})
	s.SetTheme(asciiTheme())
	s.tick = func() tea.Cmd { return nil }
	return s, p, c
}

// cmdMessages calls cmd (including every branch of a tea.Batch) and returns the messages it made.
func cmdMessages(cmd tea.Cmd) []tea.Msg {
	var out []tea.Msg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, bc := range b {
				walk(bc)
			}
			return
		}
		if msg != nil {
			out = append(out, msg)
		}
	}
	walk(cmd)
	return out
}

func TestTasksSectionDropsStaleSessionAndGenerationReadsAndTicks(t *testing.T) {
	s, _, _ := tasksGuardRig(t)
	s.setSession(7)
	s.gen = 2
	s.loaded = false
	s.tasksBusy = true
	s.snapBusy = true
	s.snapDirty = true
	s.insBusy = true
	s.hist.busy = true
	s.tick = func() tea.Cmd {
		return func() tea.Msg { return nil }
	}

	staleOldSession := []tea.Msg{
		tasksMsg{report: demo.TasksReport(), gen: 2, session: 6},
		taskSnapshotMsg{snap: fixtureSnapshot(), gen: 2, session: 6},
		insightsMsg{report: demo.InsightsReport(), gen: 2, session: 6},
		histMsg{id: "ac-09", key: goldenNow, gen: 2, session: 6},
		tasksPollMsg{fp: "fp-2", gen: 2, session: 6},
		tasksTickMsg{gen: 2, session: 6},
	}
	for _, msg := range staleOldSession {
		_, cmd := s.Update(msg)
		if cmd != nil {
			t.Fatalf("stale-session %T returned a command", msg)
		}
	}
	if s.loaded || s.report.Header.Domain != "" {
		t.Errorf("stale-session tasksMsg painted the section: loaded=%v report=%+v", s.loaded, s.report)
	}
	if !s.tasksBusy || !s.snapBusy || !s.snapDirty || !s.insBusy || !s.hist.busy {
		t.Errorf("stale-session reads changed in-flight bookkeeping: tasksBusy=%v snapBusy=%v snapDirty=%v insBusy=%v histBusy=%v",
			s.tasksBusy, s.snapBusy, s.snapDirty, s.insBusy, s.hist.busy)
	}
	if s.insights != nil || !s.live.checkedAt.IsZero() || s.live.newest != "" {
		t.Errorf("stale-session poll was applied: checkedAt=%v newest=%q", s.live.checkedAt, s.live.newest)
	}

	// A read from an old tracker generation of the same session is dropped too.
	staleGen := []tea.Msg{
		tasksMsg{report: demo.TasksReport(), gen: 1, session: 7},
		insightsMsg{report: demo.InsightsReport(), gen: 1, session: 7},
		histMsg{id: "ac-09", key: goldenNow, gen: 1, session: 7},
		tasksPollMsg{fp: "fp-2", gen: 1, session: 7},
		tasksTickMsg{gen: 1, session: 7},
	}
	for _, msg := range staleGen {
		_, cmd := s.Update(msg)
		if cmd != nil {
			t.Fatalf("stale-generation %T returned a command", msg)
		}
	}
	if s.loaded || s.insights != nil || !s.hist.busy || !s.snapBusy {
		t.Errorf("stale-generation reads changed state: loaded=%v insights=%v histBusy=%v snapBusy=%v",
			s.loaded, s.insights, s.hist.busy, s.snapBusy)
	}

	// An old-generation snapshot still releases snapBusy, but with snapDirty false it starts no read.
	s.snapDirty = false
	_, cmd := s.Update(taskSnapshotMsg{snap: fixtureSnapshot(), gen: 1, session: 7})
	if cmd != nil {
		t.Fatal("stale-generation snapshot started a read")
	}
	if s.snapBusy {
		t.Fatal("stale-generation snapshot left snapBusy set")
	}

	// Reads and a tick for the current session and generation are accepted.
	s.Update(tasksMsg{report: demo.TasksReport(), gen: 2, session: 7})
	if !s.loaded || s.tasksBusy {
		t.Fatalf("current-session tasksMsg was dropped: loaded=%v tasksBusy=%v", s.loaded, s.tasksBusy)
	}
	s.setSession(7)
	if _, cmd := s.Update(tasksTickMsg{gen: 2, session: 7}); cmd == nil {
		t.Fatal("current-session tick did not re-arm")
	}
}

func TestTasksReadsAndPollsCarrySessionAndGeneration(t *testing.T) {
	const session = uint64(42)
	const gen = 3

	s, _, _ := tasksGuardRig(t)
	s.setSession(session)
	s.gen = gen
	msgs := cmdMessages(s.fetchTasks())
	var gotTasks, gotSnap bool
	for _, msg := range msgs {
		switch m := msg.(type) {
		case tasksMsg:
			gotTasks = true
			if m.session != session || m.gen != gen {
				t.Errorf("tasksMsg session=%d gen=%d, want session=%d gen=%d", m.session, m.gen, session, gen)
			}
		case taskSnapshotMsg:
			gotSnap = true
			if m.session != session || m.gen != gen {
				t.Errorf("taskSnapshotMsg session=%d gen=%d, want session=%d gen=%d", m.session, m.gen, session, gen)
			}
		}
	}
	if !gotTasks || !gotSnap {
		t.Fatalf("fetchTasks produced tasksMsg=%v taskSnapshotMsg=%v", gotTasks, gotSnap)
	}

	ins, _, _ := tasksGuardRig(t)
	ins.setSession(session)
	ins.gen = gen
	var gotInsights bool
	for _, msg := range cmdMessages(ins.fetchInsights()) {
		if m, ok := msg.(insightsMsg); ok {
			gotInsights = true
			if m.session != session || m.gen != gen {
				t.Errorf("insightsMsg session=%d gen=%d, want session=%d gen=%d", m.session, m.gen, session, gen)
			}
		}
	}
	if !gotInsights {
		t.Fatal("fetchInsights produced no insightsMsg")
	}

	hist, _, _ := tasksGuardRig(t)
	hist.setSession(session)
	hist.gen = gen
	hist.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	hist.Update(taskSnapshotMsg{snap: fixtureSnapshot(), gen: gen, session: session})
	hist.hist.on = true
	var gotHist bool
	for _, msg := range cmdMessages(hist.histEnsure()) {
		if m, ok := msg.(histMsg); ok {
			gotHist = true
			if m.session != session || m.gen != gen {
				t.Errorf("histMsg session=%d gen=%d, want session=%d gen=%d", m.session, m.gen, session, gen)
			}
		}
	}
	if !gotHist {
		t.Fatal("histEnsure produced no histMsg")
	}

	poll, _, _ := tasksGuardRig(t)
	poll.setSession(session)
	poll.gen = gen
	msgs = cmdMessages(poll.livePoll())
	if len(msgs) != 1 {
		t.Fatalf("livePoll produced %d messages, want 1", len(msgs))
	}
	pm, ok := msgs[0].(tasksPollMsg)
	if !ok {
		t.Fatalf("livePoll produced %T, want tasksPollMsg", msgs[0])
	}
	if pm.session != session || pm.gen != gen {
		t.Errorf("tasksPollMsg session=%d gen=%d, want session=%d gen=%d", pm.session, pm.gen, session, gen)
	}
}

// tasksGuardModule is a real (non-demo) Tasks module over the live test provider, so a Model can
// build live tasks sections and switch to demo and back without touching a real tracker.
type tasksGuardModule struct {
	*liveProv
	fake *modtest.Fake
}

func (m tasksGuardModule) ID() string                                { return m.fake.ID() }
func (m tasksGuardModule) Name() string                              { return m.fake.Name() }
func (m tasksGuardModule) Detect(ctx context.Context) core.Detection { return m.fake.Detect(ctx) }
func (m tasksGuardModule) Doctor(ctx context.Context) []core.Check   { return m.fake.Doctor(ctx) }
func (m tasksGuardModule) Status(ctx context.Context) core.Status    { return m.fake.Status(ctx) }

func tasksSectionOf(t *testing.T, m *Model) *tasksSection {
	t.Helper()
	for _, tab := range m.tabs {
		if s, ok := inner(tab.sec).(*tasksSection); ok {
			return s
		}
	}
	t.Fatal("no tasks section in model")
	return nil
}

func TestTasksStaleReadsAndTicksDroppedAcrossRepeatedSwitches(t *testing.T) {
	c := &liveClock{t: goldenNow}
	oldNow := nowFn
	nowFn = c.now
	t.Cleanup(func() { nowFn = oldNow })
	fake := &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready, Version: "1.0.0"}}
	p := &liveProv{clock: c, snap: fixtureSnapshot(), fp: "fp-1"}
	mod := tasksGuardModule{liveProv: p, fake: fake}
	m := sized(New([]core.Entry{{Module: mod, Detection: fake.Det}}, WithTheme(asciiTheme()), WithSessions(demoEntries, nil)), 120, 40).(*Model)

	live := tasksSectionOf(t, m)
	if live.session == 0 || live.session != m.sessionID {
		t.Fatalf("live tasks section session = %d, model session = %d", live.session, m.sessionID)
	}
	type stage struct {
		id  uint64
		gen int
	}
	var stages []stage
	stages = append(stages, stage{live.session, live.gen})

	// In-flight live reads, produced before the switch.
	liveMsgs := cmdMessages(live.fetchTasks())
	if len(liveMsgs) != 2 {
		t.Fatalf("live fetch produced %d messages, want 2", len(liveMsgs))
	}
	for _, msg := range liveMsgs {
		var session uint64
		switch v := msg.(type) {
		case tasksMsg:
			session = v.session
		case taskSnapshotMsg:
			session = v.session
		default:
			t.Fatalf("live fetch produced %T", msg)
		}
		if session != stages[0].id {
			t.Fatalf("live %T session = %d, want %d", msg, session, stages[0].id)
		}
	}

	switchTo := func(toDemo bool) *Model {
		t.Helper()
		from := m.sessionID
		cmd := m.switchSession(toDemo)
		if cmd == nil {
			t.Fatalf("switchSession(%v) unavailable", toDemo)
		}
		sm, ok := cmd().(sessionMsg)
		if !ok || sm.from != from {
			t.Fatalf("switchSession(%v) produced %#v, want from=%d", toDemo, sm, from)
		}
		tm, _ := m.Update(sm) // discard the new session's timer batch: only explicit messages are fed below
		nm := tm.(*Model)
		if nm.sessionID <= from {
			t.Fatalf("new session %d not newer than %d", nm.sessionID, from)
		}
		ts := tasksSectionOf(t, nm)
		if ts.session != nm.sessionID {
			t.Fatalf("new tasks section session = %d, model = %d", ts.session, nm.sessionID)
		}
		stages = append(stages, stage{nm.sessionID, ts.gen})
		return nm
	}

	m = switchTo(true)
	demoSec := tasksSectionOf(t, m)
	if !isDemo(m.entries) {
		t.Fatal("switch did not land on demo entries")
	}

	// A stale live read, poll answer and tick must leave the demo tasks section untouched.
	demoBefore := [4]bool{demoSec.loaded, demoSec.tasksBusy, demoSec.snapBusy, demoSec.report.Header.Domain != ""}
	stale := append(append([]tea.Msg{}, liveMsgs...),
		tasksPollMsg{fp: "fp-1", gen: stages[0].gen, session: stages[0].id},
		tasksTickMsg{gen: stages[0].gen, session: stages[0].id},
	)
	for _, msg := range stale {
		next, cmd := m.Update(msg)
		if cmd != nil {
			t.Fatalf("stale %T from session %d armed a command", msg, stages[0].id)
		}
		if next.(*Model) != m {
			t.Fatalf("stale %T replaced the model", msg)
		}
	}
	demoAfter := [4]bool{demoSec.loaded, demoSec.tasksBusy, demoSec.snapBusy, demoSec.report.Header.Domain != ""}
	if demoAfter != demoBefore || demoSec.loaded || demoSec.report.Header.Domain != "" {
		t.Errorf("stale live data changed demo tasks: before=%v after=%v report=%+v", demoBefore, demoAfter, demoSec.report)
	}

	// Back to live, then to demo again, carrying stale demo reads/ticks along the way.
	demoMsgs := []tea.Msg{
		tasksMsg{report: demo.TasksReport(), gen: stages[1].gen, session: stages[1].id},
		taskSnapshotMsg{snap: fixtureSnapshot(), gen: stages[1].gen, session: stages[1].id},
		tasksPollMsg{fp: "fp-demo", gen: stages[1].gen, session: stages[1].id},
		tasksTickMsg{gen: stages[1].gen, session: stages[1].id},
	}
	m = switchTo(false)
	live2 := tasksSectionOf(t, m)
	stale = append(stale[:0], demoMsgs...)
	stale = append(stale,
		tasksMsg{report: demo.TasksReport(), gen: stages[0].gen, session: stages[0].id},
		taskSnapshotMsg{snap: fixtureSnapshot(), gen: stages[0].gen, session: stages[0].id},
		tasksTickMsg{gen: stages[0].gen, session: stages[0].id},
	)
	liveBefore := [4]bool{live2.loaded, live2.tasksBusy, live2.snapBusy, live2.report.Header.Domain != ""}
	for _, msg := range stale {
		if _, cmd := m.Update(msg); cmd != nil {
			t.Fatalf("stale %T armed a command after switching back to live", msg)
		}
	}
	liveAfter := [4]bool{live2.loaded, live2.tasksBusy, live2.snapBusy, live2.report.Header.Domain != ""}
	if liveAfter != liveBefore || live2.loaded || live2.report.Header.Domain != "" {
		t.Errorf("stale demo/live data changed the new live tasks section: before=%v after=%v", liveBefore, liveAfter)
	}

	m = switchTo(true)
	demo2Sec := tasksSectionOf(t, m)
	demo2Before := [4]bool{demo2Sec.loaded, demo2Sec.tasksBusy, demo2Sec.snapBusy, demo2Sec.report.Header.Domain != ""}
	// Every earlier session's tick is stale and must not arm a timer; only the current one does.
	for i := 0; i < len(stages)-1; i++ {
		msg := tasksTickMsg{gen: stages[i].gen, session: stages[i].id}
		if _, cmd := m.Update(msg); cmd != nil {
			t.Fatalf("tick from session %d armed a command in session %d", stages[i].id, m.sessionID)
		}
	}
	demo2After := [4]bool{demo2Sec.loaded, demo2Sec.tasksBusy, demo2Sec.snapBusy, demo2Sec.report.Header.Domain != ""}
	if demo2After != demo2Before || demo2Sec.loaded {
		t.Fatalf("stale ticks mutated demo tasks: before=%v after=%v", demo2Before, demo2After)
	}
	if _, cmd := m.Update(tasksTickMsg{gen: stages[len(stages)-1].gen + 1, session: m.sessionID}); cmd != nil {
		t.Fatal("wrong-generation tick armed a command")
	}
	if _, cmd := m.Update(tasksTickMsg{gen: stages[len(stages)-1].gen, session: m.sessionID}); cmd == nil {
		t.Fatal("current-session tick did not arm a command")
	}
}
