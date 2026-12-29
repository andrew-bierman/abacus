package tui

import (
	"context"
	"strings"
	"testing"
	"time"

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
