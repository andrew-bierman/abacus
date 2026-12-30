package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestFactorySectionCachesDerivedAndWindowsLargeFleet(t *testing.T) {
	const (
		hostCount = 10
		perHost   = 200
		attnCount = 300
		evCount   = 500
	)
	lanes := make([]core.FactoryHostLane, hostCount)
	for h := 0; h < hostCount; h++ {
		host := fmt.Sprintf("host-%02d", h)
		items := make([]core.FactoryLaneItem, perHost)
		for i := 0; i < perHost; i++ {
			id := fmt.Sprintf("ac-%02d-%03d", h, i)
			items[i] = core.FactoryLaneItem{
				Key:      host + "/" + id,
				Kind:     "run",
				ID:       id,
				Title:    fmt.Sprintf("Task %s", id),
				Host:     host,
				State:    "running",
				Step:     "build",
				Duration: "2m",
				Tone:     core.ToneOK,
			}
		}
		lanes[h] = core.FactoryHostLane{
			Host:        host,
			ActiveCount: perHost,
			Items:       items,
		}
	}
	attn := make([]core.FactoryAttentionItem, attnCount)
	for i := range attn {
		attn[i] = core.FactoryAttentionItem{
			Kind:   "blocked",
			ID:     fmt.Sprintf("blk-%03d", i),
			Host:   fmt.Sprintf("host-%02d", i%hostCount),
			Reason: "waiting for review",
			Tone:   core.ToneWarn,
		}
	}
	events := make([]core.FactoryEvent, evCount)
	for i := range events {
		events[i] = core.FactoryEvent{
			ID:        fmt.Sprintf("ev-%03d", i),
			FromStage: "Queued",
			ToStage:   "Running",
			Host:      fmt.Sprintf("host-%02d", i%hostCount),
			At:        "1m ago",
			Tone:      core.ToneOK,
		}
	}

	s := newFactorySection(nil, nil, nil, nil, false)
	s.SetTheme(asciiTheme())
	s.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	s.Update(factoryMsg{
		snap: core.FactorySnapshot{
			CollectedAt:   "2026-12-08T12:00:00Z",
			HostCount:     hostCount,
			NeedsYouCount: attnCount,
			Lanes:         lanes,
			Attention:     attn,
			Events:        events,
		},
	})

	// Prime cache and verify cursor movement reuses derived slices without allocating ID slices.
	_ = s.View()
	rowsPtr := &s.derived().rows[0]
	keyJ := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")}
	keyK := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")}
	keyAllocs := testing.AllocsPerRun(20, func() {
		s.Update(keyJ)
		s.Update(keyK)
	})
	if &s.derived().rows[0] != rowsPtr {
		t.Fatal("cursor movement invalidated derived factory cache")
	}
	if keyAllocs > 8 {
		t.Fatalf("j/k navigation over %d items allocated %.0f times, want <= 8", hostCount*perHost, keyAllocs)
	}

	// Move deep into the fleet and verify windowed View() renders the selected item in O(viewport) allocs.
	s.cursor = 1050
	s.selected = s.derived().rows[1050].key
	view := s.View()
	if !strings.Contains(view, "ac-05-050") {
		t.Fatalf("expected selected item ac-05-050 in windowed factory view:\n%s", view)
	}
	viewAllocs := testing.AllocsPerRun(5, func() {
		_ = s.View()
	})
	if viewAllocs > 1500 {
		t.Fatalf("Factory View() over %d items / %d attn / %d events allocated %.0f times, want <= 1500", hostCount*perHost, attnCount, evCount, viewAllocs)
	}

	// The attention rail and event stream panes must window around their focused cursor too.
	s.pane = factoryPaneAttention
	s.attnNav.cursor = 250
	attnView := s.View()
	if !strings.Contains(attnView, "Needs You: blk-250") ||
		!strings.Contains(attnView, "blk-247") ||
		!strings.Contains(attnView, "blk-250") ||
		!strings.Contains(attnView, "+296 more") {
		t.Fatalf("expected attention rail window around blk-247..blk-250:\n%s", attnView)
	}
	if strings.Contains(attnView, "blk-000") || strings.Contains(attnView, "blk-251") {
		t.Fatalf("attention rail rendered rows outside its window:\n%s", attnView)
	}

	s.pane = factoryPaneEvents
	s.eventNav.cursor = 420
	eventView := s.View()
	if !strings.Contains(eventView, "ev-419") ||
		!strings.Contains(eventView, "ev-420") ||
		!strings.Contains(eventView, "more") {
		t.Fatalf("expected event stream window ending at ev-420:\n%s", eventView)
	}
	if strings.Contains(eventView, "ev-421") || strings.Contains(eventView, "ev-000") {
		t.Fatalf("event stream rendered rows outside its window:\n%s", eventView)
	}
}

func TestFactoryFilterCtrlWAndCtrlUEditingAndMultiWordMatch(t *testing.T) {
	s := newFactorySection(nil, nil, nil, nil, false)
	s.SetTheme(asciiTheme())
	s.Update(factoryMsg{
		snap: core.FactorySnapshot{
			CollectedAt: "2026-12-08T12:00:00Z",
			HostCount:   1,
			Lanes: []core.FactoryHostLane{{
				Host:        "nucbox",
				ActiveCount: 2,
				Items: []core.FactoryLaneItem{
					{Key: "nucbox/ac-1", ID: "ac-1", Title: "Alpha search", Host: "nucbox", State: "running", Step: "test"},
					{Key: "nucbox/ac-2", ID: "ac-2", Title: "Beta build", Host: "nucbox", State: "blocked", Step: "lint"},
				},
			}},
		},
	})

	// Enter filter typing mode and test multi-word cross-field match, Ctrl+W, and Ctrl+U.
	s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	for _, ch := range "ac-1 alpha" {
		s.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}})
	}
	if len(s.visibleItems()) != 1 || s.visibleItems()[0].ID != "ac-1" {
		t.Fatalf("multi-word filter failed: %+v", s.visibleItems())
	}
	s.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
	if s.filter != "ac-1 " {
		t.Fatalf("Ctrl+W filter = %q, want %q", s.filter, "ac-1 ")
	}
	s.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if s.filter != "" || len(s.visibleItems()) != 2 {
		t.Fatalf("Ctrl+U filter = %q items=%d, want empty / 2", s.filter, len(s.visibleItems()))
	}
}
