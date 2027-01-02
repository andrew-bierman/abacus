package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
)

func sampleFactorySnapshot() core.FactorySnapshot {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	pct42 := 42.0
	pct96 := 96.0
	return core.BuildFactorySnapshot(core.FactoryInput{
		Now: now,
		Queues: core.QueuesReport{
			Runs: []core.QueueRun{
				{Issue: "ac-12", State: core.RunRunning, Phase: "pr-review", Machine: "nucbox", Workflow: "ship"},
				{Issue: "ac-19", State: core.RunRunning, Phase: "build", Machine: "macmini", Stalled: true, Workflow: "ios"},
			},
			Attention: []core.Attention{
				{Issue: "ac-19", Reason: "approval required", Detail: "needs signoff"},
			},
			Queue: []core.QueueItem{
				{ID: "ac-30", Title: "Deploy worker", Blocked: true},
			},
			History: []core.HistoryItem{
				{Issue: "ac-10", Title: "Add probe schemas", Outcome: "completed", UpdatedAt: "2026-12-28T22:50:00Z"},
			},
		},
		RunAge: map[string]string{"ac-12": "4m", "ac-19": "18m"},
		Agents: core.AgentsReport{
			Agents: []core.Agent{
				{ID: "ag-1", Harness: "claude", Repo: "abacus", Branch: "feat-401", State: core.AgentRunning, LastActivity: "2026-12-28T22:58:00Z"},
			},
			RateLimits: []core.RateLimit{
				{Harness: "claude", Account: "work", SourceHost: "nucbox", FiveHourPct: &pct42, UpdatedAt: "2026-12-28T22:59:00Z"},
				{Harness: "codex", Account: "pro", SourceHost: "macmini", FiveHourPct: &pct96, UpdatedAt: "2026-12-28T22:59:00Z"},
			},
		},
	})
}

func factorySectionWith(snap core.FactorySnapshot, w, h int) *factorySection {
	s := &factorySection{
		th:      asciiTheme(),
		read:    func(context.Context) (core.FactorySnapshot, error) { return snap, nil },
		rexArgv: func(host string) []string { return []string{"rex", "attach", host} },
		demo:    true,
	}
	s.resize(tea.WindowSizeMsg{Width: w, Height: h})
	s.Update(factoryMsg{snap: snap})
	return s
}

func TestFactorySectionRendersRailHostLanesAndCardStream(t *testing.T) {
	s := factorySectionWith(sampleFactorySnapshot(), 120, 30)
	v := s.View()
	for _, want := range []string{
		"Needs You / Blocked",
		"ac-19",
		"approval required",
		"Live Lanes",
		"macmini",
		"nucbox",
		"5h 42%",
		"Moving Cards",
		"Card Stream",
		"Merged/Done",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("wide Factory view missing %q:\n%s", want, v)
		}
	}
}

func TestFactorySectionFilterDrillDescribeAndStaleSessionGuards(t *testing.T) {
	s := factorySectionWith(sampleFactorySnapshot(), 80, 24)
	s.setSession(7)
	s.setGen(2)

	// Stale session/seq messages must be ignored.
	s.Update(factoryMsg{snap: core.FactorySnapshot{}, session: 6, seq: 2})
	if len(s.visibleItems()) != 3 {
		t.Fatalf("stale session overwrote factory items: got %d", len(s.visibleItems()))
	}
	s.Update(factoryMsg{snap: core.FactorySnapshot{}, session: 7, seq: 1})
	if len(s.visibleItems()) != 3 {
		t.Fatalf("stale seq overwrote factory items: got %d", len(s.visibleItems()))
	}

	// Live filter narrows lanes to nucbox.
	var m tea.Model = s
	m = press(m, "/")
	if !s.Capturing() {
		t.Fatal("filter mode should capture keys")
	}
	for _, r := range "nucbox" {
		m = press(m, string(r))
	}
	m = press(m, "enter")
	if s.Capturing() {
		t.Fatal("enter should exit filter typing")
	}
	if got := len(s.visibleItems()); got != 1 || s.visibleItems()[0].Host != "nucbox" {
		t.Fatalf("filtered items = %+v, want 1 nucbox item", s.visibleItems())
	}

	// Describe selected item works cleanly.
	item, reason := s.describeSelected()
	if reason != "" || !strings.Contains(item.title, "ac-12") {
		t.Fatalf("describeSelected = (%+v, %q), want ac-12", item, reason)
	}

	// Narrow layout: enter drills into detail/stream, esc closes detail, second esc clears filter.
	m = press(m, "enter")
	if !s.drilled || !strings.Contains(m.View(), "Card Stream") {
		t.Fatalf("enter on narrow layout should drill into Card Stream:\n%s", m.View())
	}
	m = press(m, "esc")
	if s.drilled || s.filter == "" {
		t.Fatalf("first esc should peel detail only: drilled=%v filter=%q", s.drilled, s.filter)
	}
	m = press(m, "esc")
	if s.filter != "" || len(s.visibleItems()) != 3 {
		t.Fatalf("second esc should clear filter: filter=%q count=%d", s.filter, len(s.visibleItems()))
	}
}

func TestFactoryTabNavigationAndRexProgramStatus(t *testing.T) {
	m := sized(New(demoEntries(), WithTheme(asciiTheme()), WithFullView(noFullView)), 120, 32)
	// Digit 6 jumps to Factory tab.
	m = press(m, "6")
	if got := activeTab(m); got != "Factory" {
		t.Fatalf("key 6 selected %q, want Factory", got)
	}
	// `:factory` from Board jumps to Factory.
	m = press(m, "1")
	if got := activeTab(m); got != "Board" {
		t.Fatalf("key 1 selected %q, want Board", got)
	}
	m = cmd(m, "factory")
	if got := activeTab(m); got != "Factory" {
		t.Fatalf(":factory selected %q, want Factory", got)
	}
	// Feed a snapshot with NeedsYouCount > 0 and confirm Rex programStatus reports blocked.
	f := inner(m.(*Model).tabs[m.(*Model).sel].sec).(*factorySection)
	f.Update(factoryMsg{snap: sampleFactorySnapshot(), session: f.session, seq: f.seq})
	if st := m.(*Model).programStatus(); st.state != "blocked" {
		t.Errorf("programStatus = %+v, want blocked when NeedsYouCount > 0", st)
	}
}

func TestFactorySectionNeverOverflowsAnyGridSize(t *testing.T) {
	snap := sampleFactorySnapshot()
	for _, w := range gridWidths {
		for _, h := range gridHeights {
			s := factorySectionWith(snap, w, h)
			v := s.View()
			ls := strings.Split(strings.TrimRight(v, "\n"), "\n")
			if h > 0 && len(ls) > h {
				t.Fatalf("%dx%d: rendered %d lines (> %d):\n%s", w, h, len(ls), h, v)
			}
			for _, ln := range ls {
				if lipgloss.Width(ln) > w {
					t.Fatalf("%dx%d: line width %d > %d: %q", w, h, lipgloss.Width(ln), w, ln)
				}
			}
		}
	}
}

func TestModelWithFactoryTasksSurfacesHubPeersInFactoryTab(t *testing.T) {
	m := New(nil,
		WithTheme(asciiTheme()),
		WithFullView(noFullView),
		WithTab("factory"),
		WithFactoryTasks(func(context.Context) core.TaskSnapshot {
			return core.TaskSnapshot{
				Issues: []core.TaskIssue{
					{ID: "hub-1", Title: "Tailscale peer run", Status: "in_progress", Workspace: "hetzner-1"},
					{ID: "hub-2", Title: "Needs review", Status: "blocked", Workspace: "nucbox"},
				},
			}
		}),
	)
	f := inner(m.tabs[m.sel].sec).(*factorySection)
	snap, err := f.read(context.Background())
	if err != nil {
		t.Fatalf("factory read failed: %v", err)
	}
	if snap.HostCount != 2 || snap.NeedsYouCount != 1 {
		t.Fatalf("unexpected factory snap from WithFactoryTasks: %+v", snap)
	}
}

func TestFactorySectionReadsConcurrentlyAndAttachesHostSpend(t *testing.T) {
	start := time.Now()
	m := New(nil,
		WithTheme(asciiTheme()),
		WithFullView(noFullView),
		WithTab("factory"),
		WithFactoryTasks(func(context.Context) core.TaskSnapshot {
			time.Sleep(60 * time.Millisecond)
			return core.TaskSnapshot{
				Issues: []core.TaskIssue{
					{ID: "hub-1", Title: "Peer run", Status: "in_progress", Workspace: "hetzner-5"},
				},
			}
		}),
		WithFactoryHostSpend(func(context.Context) map[string]string {
			time.Sleep(60 * time.Millisecond)
			return map[string]string{"hetzner-5": "$12.50 · 150.0K"}
		}),
	)
	f := inner(m.tabs[m.sel].sec).(*factorySection)
	snap, err := f.read(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("factory read failed: %v", err)
	}
	if elapsed >= 110*time.Millisecond {
		t.Fatalf("expected concurrent factory reads (<110ms), took %v", elapsed)
	}
	if len(snap.Lanes) != 1 || snap.Lanes[0].SpendSummary != "$12.50 · 150.0K" {
		t.Fatalf("expected SpendSummary attached to lane, got %+v", snap.Lanes)
	}
}

func TestFactorySectionAttentionToggleJumpAndOfflineLane(t *testing.T) {
	snap := sampleFactorySnapshot()
	snap.OfflineHosts = []string{"offline-box"}
	snap.Lanes = append(snap.Lanes, core.FactoryHostLane{
		Host:    "offline-box",
		Offline: true,
	})
	snap.Attention = append(snap.Attention, core.FactoryAttentionItem{
		Kind:   "unreachable",
		ID:     "offline-box",
		Host:   "offline-box",
		Reason: "host unreachable",
		Tone:   core.ToneFail,
	})
	snap.NeedsYouCount = len(snap.Attention)
	snap.HostCount = len(snap.Lanes)

	s := factorySectionWith(snap, 100, 28)
	var m tea.Model = s

	// 'a' jumps cursor to the stalled item (ac-12).
	m = press(m, "a")
	if got := s.visibleItems()[s.cursor].ID; got != "ac-12" && got != "ac-19" {
		t.Fatalf("after 'a' jump, cursor item = %q, want attention item", got)
	}

	// '!' toggles attentionOnly mode: keeps attention items & offline lanes, hides healthy-only items.
	m = press(m, "!")
	if !s.attentionOnly {
		t.Fatal("expected '!' to enable attentionOnly")
	}
	v := s.View()
	if !strings.Contains(v, "attention only") || !strings.Contains(v, "offline-box") || !strings.Contains(v, "offline") {
		t.Fatalf("expected attentionOnly banner and offline lane in:\n%s", v)
	}
	for _, it := range s.visibleItems() {
		if !isAttentionLaneItem(it) {
			t.Fatalf("non-attention item %+v leaked in attentionOnly mode", it)
		}
	}

	// 'esc' clears attentionOnly mode.
	m = press(m, "esc")
	if s.attentionOnly {
		t.Fatal("expected esc to clear attentionOnly")
	}
	if got := len(s.visibleItems()); got != 3 {
		t.Fatalf("visibleItems after esc = %d, want 3", got)
	}
}

func TestFactorySectionRendersLaneSpendSummary(t *testing.T) {
	snap := sampleFactorySnapshot()
	snap.Lanes[0].SpendSummary = "$12.50 · 150K"
	s := factorySectionWith(snap, 120, 30)
	v := s.View()
	if !strings.Contains(v, "$12.50 · 150K") {
		t.Fatalf("expected SpendSummary in Factory lane header:\n%s", v)
	}
}

func TestReadFactorySnapshotRunsProvidersConcurrently(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	agentsStarted := make(chan struct{})
	tasksStarted := make(chan struct{})

	snap, err := readFactorySnapshot(
		ctx,
		nil,
		nil,
		nil,
		func(ctx context.Context) core.AgentsReport {
			close(agentsStarted)
			select {
			case <-tasksStarted:
			case <-ctx.Done():
			}
			return core.AgentsReport{
				Agents: []core.Agent{{ID: "ag-1", Harness: "claude", Repo: "abacus", State: core.AgentRunning}},
			}
		},
		func(ctx context.Context) core.TaskSnapshot {
			close(tasksStarted)
			select {
			case <-agentsStarted:
			case <-ctx.Done():
			}
			return core.TaskSnapshot{
				Issues: []core.TaskIssue{{ID: "ac-1", Title: "Parallelize reads", Status: "in_progress"}},
			}
		},
		nil,
		true,
	)
	if err != nil {
		t.Fatalf("readFactorySnapshot failed: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatalf("providers did not run concurrently: %v", ctx.Err())
	}
	if snap.TotalAgents != 1 || len(snap.Events) == 0 {
		t.Fatalf("unexpected snapshot from concurrent read: %+v", snap)
	}
}

func TestFactorySectionHostFilterCyclingAndEsc(t *testing.T) {
	s := factorySectionWith(sampleFactorySnapshot(), 120, 30)
	hosts := s.availableHosts()
	if len(hosts) < 2 {
		t.Fatalf("expected >= 2 hosts in sample snapshot, got %v", hosts)
	}
	v := s.View()
	if !strings.Contains(v, "hosts:") || !strings.Contains(v, "[All]") {
		t.Fatalf("expected host filter bar in wide view:\n%s", v)
	}

	var m tea.Model = s
	// 'h' cycles to first host.
	m = press(m, "h")
	firstHost := hosts[0]
	if s.hostFilter != firstHost {
		t.Fatalf("after h, hostFilter = %q, want %q", s.hostFilter, firstHost)
	}
	for _, l := range s.filteredLanes() {
		if !strings.EqualFold(l.Host, firstHost) {
			t.Fatalf("filteredLanes leaked host %q when filtering for %q", l.Host, firstHost)
		}
	}
	for _, ev := range s.filteredEvents() {
		if !strings.EqualFold(ev.Host, firstHost) {
			t.Fatalf("filteredEvents leaked host %q when filtering for %q", ev.Host, firstHost)
		}
	}
	if !strings.Contains(m.View(), "@"+firstHost) {
		t.Fatalf("expected @%s indicator in filtered view:\n%s", firstHost, m.View())
	}

	// 'H' cycles backward to All.
	m = press(m, "H")
	if s.hostFilter != "" {
		t.Fatalf("after H from first host, hostFilter = %q, want empty (All)", s.hostFilter)
	}

	// 'H' from All wraps to last host; 'esc' clears hostFilter.
	m = press(m, "H")
	if s.hostFilter != hosts[len(hosts)-1] {
		t.Fatalf("after H from All, hostFilter = %q, want %q", s.hostFilter, hosts[len(hosts)-1])
	}
	m = press(m, "esc")
	if s.hostFilter != "" {
		t.Fatalf("esc should clear hostFilter, got %q", s.hostFilter)
	}
}

func TestFactorySectionMultiPaneFocusNeedsYouAndEvents(t *testing.T) {
	s := factorySectionWith(sampleFactorySnapshot(), 120, 30)
	var m tea.Model = s

	// ']' focuses Needs You rail.
	m = press(m, "]")
	if s.pane != factoryPaneAttention {
		t.Fatalf("after ], pane = %v, want factoryPaneAttention", s.pane)
	}
	v := m.View()
	if !strings.Contains(v, "Needs You / Blocked") || !strings.Contains(v, "focused") || !strings.Contains(v, "Needs You: ") {
		t.Fatalf("expected focused Needs You rail and inspector:\n%s", v)
	}
	desc, reason := s.describeSelected()
	if reason != "" || desc.title == "" {
		t.Fatalf("describeSelected in Needs You = (%+v, %q)", desc, reason)
	}

	// 'o' in Needs You triggers demo rex notice when item has a remote host.
	m = press(m, "o")
	if !strings.Contains(s.notice, "rex attach") && !strings.Contains(s.notice, "local") {
		// Find an attention item with a remote host and try again.
		m = press(m, "j")
		m = press(m, "o")
	}

	// ']' moves to Card Stream pane.
	m = press(m, "]")
	if s.pane != factoryPaneEvents {
		t.Fatalf("after second ], pane = %v, want factoryPaneEvents", s.pane)
	}
	v = m.View()
	if !strings.Contains(v, "Moving Cards") || !strings.Contains(v, "Selected Card:") {
		t.Fatalf("expected focused Card Stream inspector:\n%s", v)
	}
	desc, reason = s.describeSelected()
	if reason != "" || desc.title == "" {
		t.Fatalf("describeSelected in Card Stream = (%+v, %q)", desc, reason)
	}

	// 'enter' on an event whose ID exists in Live Lanes focuses it in Lanes.
	evs := s.filteredEvents()
	for i, ev := range evs {
		if ev.ID == "ac-12" || ev.ID == "ac-19" {
			s.eventNav.cursor = i
			break
		}
	}
	wantID := evs[s.eventNav.cursor].ID
	m = press(m, "enter")
	if s.pane != factoryPaneLanes {
		t.Fatalf("enter on active card event should switch to Lanes, got pane=%v", s.pane)
	}
	rows := s.laneRows()
	if s.cursor < 0 || s.cursor >= len(rows) || rows[s.cursor].item.ID != wantID {
		t.Fatalf("expected cursor on %q after enter from Card Stream, got rows=%+v cursor=%d", wantID, rows, s.cursor)
	}

	// '[' cycles backward directly to Card Stream; 'esc' returns focus to Lanes without clearing filters.
	s.hostFilter = "nucbox"
	s.reanchorAll()
	m = press(m, "[")
	if s.pane == factoryPaneLanes && len(s.paneOrder()) > 1 {
		t.Fatalf("[ should switch away from Lanes")
	}
	m = press(m, "esc")
	if s.pane != factoryPaneLanes || s.hostFilter != "nucbox" {
		t.Fatalf("esc from non-Lanes pane should restore Lanes without clearing hostFilter: pane=%v host=%q", s.pane, s.hostFilter)
	}
}

func TestFactorySectionCollapseExpandHostLane(t *testing.T) {
	s := factorySectionWith(sampleFactorySnapshot(), 120, 30)
	var m tea.Model = s

	initialRows := s.laneRows()
	if len(initialRows) < 2 {
		t.Fatalf("expected >= 2 lane rows, got %d", len(initialRows))
	}
	targetHost := initialRows[0].lane.Host

	// 'c' collapses the first host lane into a selectable summary header row.
	m = press(m, "c")
	if !s.collapsedHosts[targetHost] {
		t.Fatalf("expected %q to be collapsed", targetHost)
	}
	rows := s.laneRows()
	if s.cursor >= len(rows) || !rows[s.cursor].isHeader || rows[s.cursor].lane.Host != targetHost {
		t.Fatalf("expected cursor on collapsed header for %q, got %+v", targetHost, rows)
	}
	v := m.View()
	if !strings.Contains(v, "[+") || !strings.Contains(v, "Host: "+targetHost) {
		t.Fatalf("expected collapsed [+N] marker and Host inspector:\n%s", v)
	}
	desc, reason := s.describeSelected()
	if reason != "" || !strings.Contains(desc.title, targetHost) {
		t.Fatalf("describeSelected on collapsed host = (%+v, %q)", desc, reason)
	}

	// 'enter' on a collapsed host header expands it back to its items.
	m = press(m, "enter")
	if s.collapsedHosts[targetHost] {
		t.Fatalf("enter on collapsed host header should expand %q", targetHost)
	}
	if len(s.laneRows()) != len(initialRows) {
		t.Fatalf("laneRows after expand = %d, want %d", len(s.laneRows()), len(initialRows))
	}
}

func TestFactorySectionCopyIDViaInjectedCopyFn(t *testing.T) {
	s := factorySectionWith(sampleFactorySnapshot(), 120, 30)
	var copied string
	s.copyFn = func(v string) error {
		copied = v
		return nil
	}
	wantID := s.laneRows()[s.cursor].item.ID
	_, cmd := s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Y")})
	if cmd == nil {
		t.Fatal("expected copy tea.Cmd from Y")
	}
	msg := cmd()
	s.Update(msg)
	if copied != wantID {
		t.Fatalf("copied = %q, want %q", copied, wantID)
	}
	if !strings.Contains(s.notice, "Copied "+wantID) {
		t.Fatalf("expected copy notice, got %q", s.notice)
	}
}

func TestFactorySectionGoToJumpsAcrossTabsInModel(t *testing.T) {
	m := sized(New(demoEntries(), WithTheme(asciiTheme()), WithFullView(noFullView)), 120, 32)
	// Visit Queues and Agents first so their demo snapshots are populated, then open Factory.
	m = press(m, "4")
	m = press(m, "5")
	m = press(m, "6")
	if got := activeTab(m); got != "Factory" {
		t.Fatalf("expected Factory tab, got %q", got)
	}

	mm := m.(*Model)
	f := inner(mm.tabs[mm.sel].sec).(*factorySection)
	// Load Factory snapshot with an agent item so 'g' jumps to Agents tab.
	snap := sampleFactorySnapshot()
	f.Update(factoryMsg{snap: snap, session: f.session, seq: f.seq})

	// Select the agent item (ag-1) in Live Lanes.
	rows := f.laneRows()
	agentIdx := -1
	for i, r := range rows {
		if !r.isHeader && r.item.Kind == "agent" {
			agentIdx = i
			break
		}
	}
	if agentIdx < 0 {
		t.Fatalf("expected an agent row in sampleFactorySnapshot, got %+v", rows)
	}
	f.cursor = agentIdx
	f.selected = rows[agentIdx].key

	updated, cmd := mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")})
	if cmd == nil {
		t.Fatal("expected tea.Cmd from pressing g in Factory")
	}
	jumpMsg := cmd()
	updated, _ = updated.Update(jumpMsg)
	if got := activeTab(updated); got != "Agents" {
		t.Fatalf("g on agent lane item jumped to %q, want Agents", got)
	}
}

func TestFactorySectionBindingsNeverCollideWithShellAndNeverOverflowAllStates(t *testing.T) {
	m0 := sized(New(demoEntries(), WithTheme(asciiTheme()), WithFullView(noFullView)), 120, 32)
	m0 = press(m0, "6")
	mm := m0.(*Model)
	f := inner(mm.tabs[mm.sel].sec).(*factorySection)
	f.Update(factoryMsg{snap: sampleFactorySnapshot(), session: f.session, seq: f.seq})

	shell := map[string]string{}
	for name, b := range map[string]key.Binding{
		"quit": keyQuit, "next": keyNext, "prev": keyPrev, "jump": keyJump,
		"help": keyHelp, "search": keySearch, "prompt": keyPrompt, "doctor": keyDoctor,
	} {
		for _, k := range b.Keys() {
			shell[k] = name
		}
	}

	for _, pane := range []factoryPane{factoryPaneLanes, factoryPaneAttention, factoryPaneEvents} {
		f.pane = pane
		for _, w := range []int{60, 120} {
			mm.w = w
			f.resize(tea.WindowSizeMsg{Width: w, Height: 28})
			for _, k := range keyStrings(f.Bindings()) {
				if g, clash := shell[k]; clash && k != "esc" {
					t.Errorf("pane=%v w=%d: factory binds %q which collides with shell %s", pane, w, k, g)
				}
				if k == "d" || k == "y" {
					t.Errorf("pane=%v w=%d: factory binds %q which collides with describe/json", pane, w, k)
				}
			}
			seen := map[string]bool{}
			for _, k := range keyStrings(mm.ShortHelp()) {
				if seen[k] && k != "esc" {
					t.Errorf("pane=%v w=%d: ShortHelp lists %q twice", pane, w, k)
				}
				seen[k] = true
			}
		}
	}

	// Verify grid overflow invariants with collapsed lane + Needs You focus + Event focus.
	snap := sampleFactorySnapshot()
	for _, pane := range []factoryPane{factoryPaneLanes, factoryPaneAttention, factoryPaneEvents} {
		for _, w := range gridWidths {
			for _, h := range gridHeights {
				s := factorySectionWith(snap, w, h)
				s.pane = pane
				s.collapsedHosts = map[string]bool{"nucbox": true}
				s.reanchorAll()
				v := s.View()
				ls := strings.Split(strings.TrimRight(v, "\n"), "\n")
				if h > 0 && len(ls) > h {
					t.Fatalf("pane=%v %dx%d: rendered %d lines (> %d):\n%s", pane, w, h, len(ls), h, v)
				}
				for _, ln := range ls {
					if lipgloss.Width(ln) > w {
						t.Fatalf("pane=%v %dx%d: line width %d > %d: %q", pane, w, h, lipgloss.Width(ln), w, ln)
					}
				}
			}
		}
	}
}

// WithFactoryAdapter wires the resolved adapter into the Factory tab: the
// section acts through it instead of the registry Queues provider.
func TestFactorySectionUsesInjectedAdapter(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "adapter.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncase \"$1\" in\nversion) printf '%s\\n' '{\"version\":\"fake-1\",\"api_version\":1,\"capabilities\":{\"actions\":true}}' ;;\nact) printf '%s\\n' '{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"ISS-1\",\"dry_run\":true,\"applied\":false}' ;;\nesac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := New(nil, WithFactoryAdapter(func() []string { return []string{script} }))
	sec := m.build(core.DomainFactory)
	fs, ok := sec.sec.(*factorySection)
	if !ok {
		t.Fatalf("factory tab = %T, want *factorySection", sec)
	}
	if fs.actor == nil {
		t.Fatal("factory section has no actor; the injected adapter was not used")
	}
	if len(fs.adapterArgv) != 1 || fs.adapterArgv[0] != script {
		t.Fatalf("adapterArgv = %v, want [%s]", fs.adapterArgv, script)
	}
	if err := fs.actor.ActionsSupported(context.Background()); err != nil {
		t.Fatalf("actor ActionsSupported: %v", err)
	}
}

// The Factory tab shows a second adapter's sessions by title beside the first
// one's runs, opens one in the browser, and says when a source cannot be read.
func TestFactorySectionShowsSources(t *testing.T) {
	script := func(body string) []string {
		p := filepath.Join(t.TempDir(), "adapter.sh")
		if err := os.WriteFile(p, []byte("#!/bin/sh\ncase \"$1\" in\n"+body+"\n*) exit 2 ;;\nesac\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return []string{p}
	}
	queues := script(`runs) echo '{"schema_version":1,"runs":[{"id":"ISS-1","state":"running","machine":"bot-a"}]}' ;;
queue) echo '{"schema_version":1,"queue":[]}' ;;
history) echo '{"schema_version":1,"history":[]}' ;;
attention) echo '{"schema_version":1,"attention":[]}' ;;`)
	sessions := script(`lanes) echo '{"schema_version":1,"lanes":[{"host":"bot-b","blocked_count":1,"items":[{"key":"s","kind":"session","id":"0123456789abcdef","title":"Build the search page","host":"bot-b","state":"failed","actor":"codex","tone":"fail","url":"https://sessions.example/c/1"}]}]}' ;;
attention) echo '{"schema_version":1,"attention":[{"kind":"failed","id":"0123456789abcdef","title":"Build the search page","host":"bot-b","reason":"failed 2h ago","tone":"fail","url":"https://sessions.example/c/1"}]}' ;;`)
	refused := script(`lanes|attention) echo '{"schema_version":1,"error":{"code":"failed","message":"answered 401"}}'; exit 1 ;;`)

	s := newFactorySection(nil, nil, nil, nil, false, queues)
	s.sources = func() []core.FactorySource {
		return []core.FactorySource{{Name: "omnigent", Command: sessions}, {Name: "other", Command: refused}}
	}
	opened := ""
	s.openURL = func(u string) error { opened = u; return nil }
	s.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	s.Update(s.fetch()())

	v := s.View()
	for _, want := range []string{"ISS-1", "Build the search page", "codex", "failed 2h ago", "could not read other", "answered 401"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	if !s.focusLaneByID("0123456789abcdef") {
		t.Fatal("the session has no lane row")
	}
	_, cmd := s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")})
	if cmd == nil {
		t.Fatal("g did nothing on a session")
	}
	cmd()
	if opened != "https://sessions.example/c/1" {
		t.Errorf("opened %q", opened)
	}
}

// The built-in lambe adapter answers for one daemon, so the tab reads lambe through the
// Queues provider: a program that cannot run is never asked.
func TestFactorySectionReadsLambeThroughTheQueuesProvider(t *testing.T) {
	m := New(nil, WithFactoryAdapter(func() []string { return []string{"/nonexistent/abacus", "adapter", "lambe"} }))
	snap, err := m.build(core.DomainFactory).sec.(*factorySection).read(context.Background())
	if err != nil || len(snap.Attention) != 0 {
		t.Fatalf("the adapter was asked: %v %+v", err, snap.Attention)
	}
}
