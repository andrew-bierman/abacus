package tui

import (
	"context"
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

// The poll timer of the Tasks tab lives through a tracker switch and the all-workspaces toggle: both drop the
// timer of the old tracker, so both must start one for the new.
func TestTasksPollingSurvivesASwitchOfTracker(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(r *liveRig) tea.Cmd
	}{
		{"tracker switch", func(r *liveRig) tea.Cmd { return r.s.switched(trackerSwitchedMsg{dir: "/work/other"}) }},
		{"all workspaces and back", func(r *liveRig) tea.Cmd {
			r.s.sc.projects = &scalePS{n: 1}
			r.s.sc.where = func() ([]string, []string, error) { return []string{"/r"}, nil, nil }
			first := r.s.toggleScope()
			return tea.Batch(first, r.s.toggleScope())
		}},
	} {
		r := newLiveRig(t, 100, 30)
		armed := map[int]int{} // timers started, by the generation they belong to
		r.s.tick = func() tea.Cmd { armed[r.s.gen]++; return nil }
		c.do(r)
		if n := armed[r.s.gen]; n != 1 {
			t.Errorf("%s: %d timers run for the tracker on screen, want 1: without one it is never read again", c.name, n)
		}
	}
}

// Hiding a tab in Settings and showing it again builds a new section: a timer of the old one must not start a
// second chain beside the new one's.
func TestATabShownAgainDoesNotInheritTheOldTimers(t *testing.T) {
	m := sized(New(sessionIdentityLiveEntries(t), WithTheme(asciiTheme()), WithUI(core.UIConfig{})), 120, 40).(*Model)
	gens := func() (lease, queue int) {
		_, l, q, _ := sessionIdentityMustSections(t, m)
		return l.gen, q.gen
	}
	seen := map[int]bool{}
	for range 3 {
		l, q := gens()
		if seen[l] || l != q {
			t.Fatalf("generation %d was used before (queues %d)", l, q)
		}
		seen[l] = true
		m.applyUI(core.UIConfig{HiddenTabs: []string{"leases", "queues"}})
		m.applyUI(core.UIConfig{})
		_, leases, queues, _ := sessionIdentityMustSections(t, m)
		if _, cmd := leases.Update(leasesTickMsg{gen: l, session: m.sessionID}); cmd != nil {
			t.Fatal("the old Leases timer started a second chain")
		}
		if _, cmd := queues.Update(lambeTickMsg{gen: q, session: m.sessionID}); cmd != nil {
			t.Fatal("the old Queues timer started a second chain")
		}
		if _, cmd := leases.Update(leasesTickMsg{gen: leases.gen, session: m.sessionID}); cmd == nil {
			t.Fatal("the new timer must run")
		}
	}
}

func TestAReadStillRunningIsNotOverlappedByTheTimer(t *testing.T) {
	q := newLambeSection(lambe.New(lambe.Options{StateDir: t.TempDir()}), nil)
	first := q.fetch()
	if first == nil || !q.busy {
		t.Fatal("setup")
	}
	seq := q.seq
	if _, cmd := q.Update(lambeTickMsg{}); cmd == nil || q.seq != seq {
		t.Fatal("a tick during a read must only wait again")
	}
	leases := leasesWith(&leasesRead{})
	leases.tick = func() tea.Cmd { return nil }
	leases.fetch()
	lseq := leases.seq
	if leases.Update(leasesTickMsg{}); leases.seq != lseq {
		t.Fatal("a Leases tick during a read started another")
	}
}

// A read asked for by the person (or by a setup step) while another runs answers last or not at all.
func TestAnOlderReadNeverReplacesANewerOne(t *testing.T) {
	q := newLambeSection(lambe.New(lambe.Options{StateDir: t.TempDir()}), nil)
	q.fetch()
	old := q.seq
	q.refresh()
	q.Update(lambeViewMsg{err: errors.New("new"), seq: q.seq})
	q.Update(lambeViewMsg{err: errors.New("old"), seq: old})
	if q.err == nil || q.err.Error() != "new" || q.busy {
		t.Fatalf("queues shows %v (busy %v)", q.err, q.busy)
	}
	l := leasesWith(&leasesRead{})
	l.fetch()
	lold := l.seq
	l.refresh()
	l.Update(leasesMsg{read: leasesReport(core.Lease{Resource: "bd-new"}), seq: l.seq})
	l.Update(leasesMsg{read: leasesReport(core.Lease{Resource: "bd-old"}), seq: lold})
	if ids := l.ids(); len(ids) != 1 || ids[0] != "bd-new" || l.busy {
		t.Fatalf("leases shows %v (busy %v)", ids, l.busy)
	}
}

// A guide read that started before a setup step was applied must not bring the prompt back.
func TestAnOlderGuideAnswerIsDropped(t *testing.T) {
	bd := &freshBd{Fake: &modtest.Fake{IDStr: "bd"}}
	setup := core.NewSetup([]core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready}}}, core.SetupOptions{Audit: &tuiAudit{}})
	g := newGuidedSection(core.DomainTasks, newNotConnectedSection(core.Header{Domain: core.DomainTasks}, nil), setup)
	slow := g.probe()() // answers "needs setup", late
	bd.made = true
	_, cmd := g.Update(setupAppliedMsg{domain: core.DomainTasks, msg: "done"})
	if cmd == nil {
		t.Fatal("applying a step looks again")
	}
	g.Update(slow)
	if g.guide != nil {
		t.Fatal("the older answer brought the setup prompt back")
	}
	g.Update(g.probe()())
	if g.guide != nil {
		t.Fatal("the newest answer says it is set up")
	}
}

// inactive records what a guarded section is told.
type inactive struct {
	section
	on, off int
}

func (s *inactive) activate() tea.Cmd { s.on++; return nil }
func (s *inactive) deactivate()       { s.off++ }

func TestAHiddenGuidedTabTellsItsSection(t *testing.T) {
	in := &inactive{section: newNotConnectedSection(core.Header{}, nil)}
	g := newGuidedSection(core.DomainTasks, in, core.NewSetup(nil, core.SetupOptions{}))
	g.activate()
	g.deactivate()
	if in.on != 1 || in.off != 1 {
		t.Fatalf("shown %d, hidden %d: a hidden tab behind a guard keeps polling at full rate", in.on, in.off)
	}
}

// The workspace answers of a session that was left never paint the one on screen: the tags are the tab names,
// the same in both.
func TestWorkspaceAnswersOfAnOldSessionAreDropped(t *testing.T) {
	r := newWSRunner(t)
	m, _, _ := wsLive(t, r, nil, 120, 40)
	x := m.(*Model)
	l := x.hosts[0].layer()
	l.busy, l.outBusy, l.rep, l.out = true, true, nil, nil
	old := x.sessionID + 1000
	item := core.WorkspaceItem{Kind: core.WorkspaceLease, ID: "bd-43"}
	for _, msg := range []tea.Msg{
		workspaceMsg{tag: l.tag, session: old, rep: core.WorkspaceReport{Placements: []core.Placement{{Item: item, Session: "s"}}}},
		wsOutputMsg{tag: l.tag, session: old, item: item},
		wsActionMsg{tag: l.tag, session: old, item: item, act: core.PlaceFocus},
	} {
		if _, cmd := m.Update(msg); cmd != nil {
			t.Errorf("%T of an old session started something", msg)
		}
	}
	if l.rep != nil || l.out != nil || len(l.note) != 0 || !l.busy || !l.outBusy {
		t.Fatalf("an old session's answer was taken: %+v", l)
	}
	l.busy = false
	cmd := l.fetch(x.hosts[0].wsItems())
	if msg := cmd().(workspaceMsg); msg.session != x.sessionID {
		t.Fatalf("a read carries session %d, want %d", msg.session, x.sessionID)
	}
}

// The selection moved while a terminal was being read: the row it moved to is read next.
func TestTheRowMovedToDuringACaptureIsReadToo(t *testing.T) {
	r := newWSRunner(t)
	r.resp[kBlk] = wsResp{out: `{"blocks":[{"block_id":"` + tBlk43 + `","label":"bd-43"},{"block_id":"` + tAnch + `","label":"bd-77"}]}`}
	r.resp["--autostart=false capture -s "+tSessA+" -b "+tAnch+" --trim"] = wsResp{out: "second terminal\n"}
	m, _, _ := wsLive(t, r, nil, 120, 40)
	h := m.(*Model).hosts[0]
	slow := h.layer().captureCmd(h, true)
	if slow == nil {
		t.Fatal("setup: no capture")
	}
	m, cmd := m.Update(runeKey("j")) // one read at a time: nothing is asked for yet
	m = drive(t, m, cmd)
	m, cmd = m.Update(slow())
	drive(t, m, cmd)
	if out := h.layer().out; out == nil || out.item.ID != "bd-77" {
		t.Fatalf("the detail has no output for the selected row: %+v", out)
	}
}

// Cancel, then ask for the same task again: the first re-read still running is not the second one's answer.
func TestACancelledReReadIsNotTheNextOnesAnswer(t *testing.T) {
	r := newTasksRig(t)
	m, first := r.m.Update(runeKey("x"))
	m = press(m, "esc")
	m, second := m.Update(runeKey("x"))
	s := tasksSec(m)
	if first == nil || second == nil || s.mode != modeVerify {
		t.Fatal("setup: x must re-read the task")
	}
	m = run(t, m, first)
	if s.mode != modeVerify {
		t.Fatalf("the cancelled read opened the confirm screen (mode %d)", s.mode)
	}
	if run(t, m, second); s.mode != modeConfirm {
		t.Fatalf("the second read must open it (mode %d)", s.mode)
	}
}

func TestMonitorRefreshKeepsOneTimer(t *testing.T) {
	reads := 0
	m := newMonitorModel(func(context.Context) core.AgentsReport { reads++; return core.AgentsReport{} }, time.Millisecond, "", time.Now)
	var timers []tea.Cmd // outstanding timers
	step := func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		_, next := m.Update(cmd()) // a read answers, and starts a timer
		timers = append(timers, next)
	}
	step(m.Init())
	for range 5 { // r, five times, each pressed before the running timer ends
		_, cmd := m.Update(runeKey("r"))
		step(cmd)
	}
	started := 0
	for _, timer := range timers {
		if _, cmd := m.Update(timer()); cmd != nil {
			started++
			m.busy = false
		}
	}
	if started != 1 {
		t.Fatalf("%d timers each started a read, want 1", started)
	}
	_, cmd := m.Update(monitorTickMsg{gen: m.gen})
	if cmd == nil {
		t.Fatal("the current timer must read")
	}
}

// Switching to demo data must not wait on the event loop for the change feed's child process.
func TestLeavingASessionDoesNotWaitForItsFeed(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	m := sized(New(sessionIdentityLiveEntries(t), WithTheme(asciiTheme()), WithSessions(demoEntries, nil)), 100, 30).(*Model)
	w := &slowWatcher{release: release}
	m.watch = newWsWatch(w)
	m.watch.start()
	done := make(chan struct{})
	go func() { m.adopt(demoEntries()); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("adopt waited for a feed that is slow to stop")
	}
}

type slowWatcher struct{ release chan struct{} }

func (w *slowWatcher) Watch(ctx context.Context, _ func()) { <-ctx.Done(); <-w.release }

// The task being read is gone after a refresh: the row now selected is read from its top.
func TestADisappearedTaskDoesNotLeaveItsScrollBehind(t *testing.T) {
	m := manyTasks(t, 40, 120, 36)
	s := tasksSec(m)
	m = keys(m, "j", "j")
	s.list.dOff = 7
	snap := core.TaskSnapshot{ReadAt: goldenNow}
	for i, r := range s.rows() {
		if i != 2 {
			snap.Issues = append(snap.Issues, core.TaskIssue{ID: r.ID, Title: r.Title, Status: "open", Priority: 2})
		}
	}
	same := s.list.view
	s.recompute()
	if s.list.view != same || s.list.dOff != 7 {
		t.Fatal("a refresh that keeps the task must keep the scroll")
	}
	gone := s.selected
	m.Update(taskSnapshotMsg{snap: snap})
	if s.selected == gone || s.list.dOff != 0 {
		t.Fatalf("selected %s (was %s) scrolled to line %d", s.selected, gone, s.list.dOff)
	}
}

// The card open in the Kanban detail is gone after a refresh: the board comes back, not another card's text.
func TestADisappearedCardClosesItsDetail(t *testing.T) {
	m := manyTasks(t, 6, 120, 36)
	s := tasksSec(m)
	for range 6 {
		if s.list.cur != viewKanban {
			m = press(m, "v")
		}
	}
	m = keys(m, "j", "enter")
	if s.list.cur != viewKanban || !s.kb.detail || s.kb.sel == "" {
		t.Fatalf("setup: view %v detail %v card %q", s.list.cur, s.kb.detail, s.kb.sel)
	}
	snap := core.TaskSnapshot{ReadAt: goldenNow}
	for _, r := range s.list.rep.Rows {
		if r.ID != s.kb.sel {
			snap.Issues = append(snap.Issues, core.TaskIssue{ID: r.ID, Title: r.Title, Status: "open", Priority: 2})
		}
	}
	m.Update(taskSnapshotMsg{snap: snap})
	if s.kb.detail {
		t.Fatal("the detail silently shows another card")
	}
}

// Stacked, the drilled run is gone after a refresh and none is left: the list says so, not an empty detail.
func TestQueuesLeavesTheDetailWhenNoRunIsLeft(t *testing.T) {
	s := newLambeSection(lambe.New(lambe.Options{StateDir: t.TempDir()}), nil)
	s.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	s.Update(lambeViewMsg{view: lambe.View{Snapshot: lambe.Snapshot{Runs: []lambe.Run{{Issue: "A", Session: "1"}}}}})
	s.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !s.drilled {
		t.Fatal("setup: enter drills into the run")
	}
	s.Update(lambeViewMsg{view: lambe.View{}})
	if s.drilled {
		t.Fatal("the detail of no run is on screen")
	}
}
