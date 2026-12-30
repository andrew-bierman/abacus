package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestMonitorTableWindowsLargeAgentFleetAndBoundsCPUHistory(t *testing.T) {
	const n = 2000
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	pct := 42.0
	agents := make([]core.Agent, n)
	for i := range agents {
		agents[i] = core.Agent{
			ID:           fmt.Sprintf("ag-%04d", i),
			Harness:      "claude",
			State:        core.AgentRunning,
			Repo:         fmt.Sprintf("repo-%04d", i),
			Branch:       "main",
			Task:         fmt.Sprintf("Working on task %d", i),
			LastActivity: now.Add(-time.Duration(i) * time.Second).Format(time.RFC3339),
			ContextPct:   &pct,
			TurnTokens:   []int64{100, 200, 400, 300, 500},
		}
	}
	rep := core.AgentsReport{Header: core.Header{State: core.Connected}, Agents: agents}
	top := 0
	v := monitorView{
		th:     asciiTheme(),
		theme:  "mono",
		rep:    rep,
		now:    now,
		readAt: now,
		sel:    500,
		top:    &top,
		w:      120,
		h:      24,
	}
	got := v.tablePanel(72, 18)
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "repo-0500") {
		t.Fatalf("expected selected agent 500 in table panel:\n%s", joined)
	}
	// Windowed draw over 2,000 agents must allocate O(window), not O(N).
	allocs := testing.AllocsPerRun(5, func() {
		_ = v.tablePanel(72, 18)
	})
	if allocs > 1500 {
		t.Errorf("monitor tablePanel(%d agents, 18 rows) allocated %.0f times, want <= 1500", n, allocs)
	}

	// Repeated CPU samples must not grow the backing array past monitorHistory.
	m := newMonitorModel(nil, time.Second, "mono", func() time.Time { return now })
	for i := 0; i < monitorHistory*5; i++ {
		val := float64(i % 100)
		m.accept(core.AgentsReport{
			Header: core.Header{State: core.Connected},
			Host:   &core.HostVitals{CPUPercent: &val},
		})
	}
	if len(m.cpu) != monitorHistory || cap(m.cpu) > monitorHistory*2 {
		t.Fatalf("m.cpu len=%d cap=%d, want bounded around %d", len(m.cpu), cap(m.cpu), monitorHistory)
	}
	// Verify PgDn / PgUp paging in monitorModel.
	m.accept(rep)
	m.w, m.h = 120, 24
	m.sel = 0
	m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.sel <= 0 {
		t.Fatalf("PgDown did not advance selection: sel=%d", m.sel)
	}
	afterDown := m.sel
	m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	if m.sel >= afterDown {
		t.Fatalf("PgUp did not move selection up: sel=%d afterDown=%d", m.sel, afterDown)
	}
}

func TestInsightsCachesSectionsAcrossCursorMoves(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	snap := core.TaskSnapshot{
		ReadAt: now,
		Issues: []core.TaskIssue{
			{ID: "ac-1", Title: "Alpha task", Status: "open", Priority: 1, UpdatedAt: now, CreatedAt: now},
			{ID: "ac-2", Title: "beta task", Status: "open", Priority: 2, UpdatedAt: now, CreatedAt: now},
			{ID: "ac-3", Title: "Gamma task", Status: "in_progress", Priority: 1, UpdatedAt: now, CreatedAt: now},
		},
	}
	s := newTasksSection(core.Providers{}, &config{audit: &memAudit{}})
	s.SetTheme(asciiTheme())
	s.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	s.Update(tasksMsg{report: fixtureTasks()})
	s.Update(taskSnapshotMsg{snap: snap})
	s.insights = &core.InsightsReport{
		Header: core.Header{State: core.Connected},
		TopPicks: []core.Pick{
			{ID: "ac-1", Title: "Alpha task", Unblocks: 2},
			{ID: "ac-2", Title: "beta task", Unblocks: 1},
		},
		Bottlenecks: []core.Ranked{
			{ID: "ac-3", Value: 0.75},
		},
	}
	s.list.cur = viewInsights

	_ = s.View()
	if !s.insNav.cacheValid || len(s.insNav.cacheFlat) != 3 {
		t.Fatalf("expected cached insights with 3 entries, valid=%v len=%d", s.insNav.cacheValid, len(s.insNav.cacheFlat))
	}
	cachedPtr := &s.insNav.cacheFlat[0]

	// Cursor movement reuses cached insights sections without rebuilding.
	s.insKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	_ = s.View()
	if &s.insNav.cacheFlat[0] != cachedPtr {
		t.Fatal("cursor move rebuilt cached insights slice")
	}

	// Changing sort invalidates cache cleanly.
	s.insKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	if s.insNav.sort == insRank {
		t.Fatal("expected s to cycle insight sort")
	}
}
