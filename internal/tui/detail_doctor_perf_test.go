package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestInlineMDAndMdLinesParityAndPlainZeroAlloc(t *testing.T) {
	s := newTasksSection(core.Providers{}, &config{audit: &memAudit{}})
	s.SetTheme(asciiTheme())

	// Plain prose lines without ** or ` must skip regexes and allocate nothing.
	plain := "Investigate lease renewal retries when network drops between polls."
	if got := s.inlineMD(plain); got != plain {
		t.Fatalf("inlineMD(plain) = %q, want %q", got, plain)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_ = s.inlineMD(plain)
	}); allocs != 0 {
		t.Errorf("inlineMD(plain) allocated %.0f times, want 0", allocs)
	}

	// Bold, inline code, headings, bullets, numbered items, and fenced code render cleanly.
	doc := strings.Join([]string{
		"# Heading One",
		"##not-a-heading",
		"",
		"See **bold text** and `code_val` here.",
		"- bullet item with **strong**",
		"  2. numbered item with `cmd`",
		"```go",
		"fmt.Println(1)",
		"```",
	}, "\n")
	lines := s.mdLines(doc, 80)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"Heading One", "##not-a-heading", "bold text", "code_val", "bullet item", "2. numbered item", "fmt.Println(1)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("mdLines missing %q in:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "**") || strings.Contains(joined, "`") {
		t.Errorf("mdLines left raw markdown delimiters:\n%s", joined)
	}
}

func TestDoctorSectionCachesLinesAcrossScrollMoves(t *testing.T) {
	ds := newDoctorSection(nil)
	ds.SetTheme(asciiTheme())
	ds.Update(tea.WindowSizeMsg{Width: 90, Height: 12})
	ds.Update(doctorMsg{
		seq: 0,
		report: core.Report{
			Overview: &core.Overview{
				Ready: true,
				Domains: []core.DomainLine{
					{Domain: core.DomainTasks, Title: "Tasks", State: core.Connected, Line: "connected"},
					{Domain: core.DomainBoard, Title: "Board", State: core.Connected, Line: "connected"},
				},
			},
			Modules: []core.ModuleReport{
				{
					ID:        "bd",
					Name:      "Tasks",
					Detection: core.Detection{State: core.Ready},
					Checks: []core.Check{
						{Name: "binary", Status: core.StatusOK, Detail: "bd ready"},
						{Name: "tracker", Status: core.StatusOK, Detail: "workspace healthy"},
						{Name: "export", Status: core.StatusWarn, Detail: "slow export detected", Fix: "run bd compact"},
						{Name: "sync", Status: core.StatusOK, Detail: "up to date"},
						{Name: "deps", Status: core.StatusOK, Detail: "graph valid"},
					},
				},
			},
		},
	})

	_ = ds.View()
	if !ds.cache.valid || len(ds.cache.lines) == 0 {
		t.Fatalf("expected populated doctor lines cache, valid=%v len=%d", ds.cache.valid, len(ds.cache.lines))
	}
	cached := ds.cache.lines

	// Scrolling reuses the cached rendered lines slice without rebuilding panels.
	ds.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	_ = ds.View()
	if &ds.cache.lines[0] != &cached[0] {
		t.Fatal("scrolling rebuilt doctor cached lines")
	}

	// Toggling advanced components invalidates the cache.
	ds.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	_ = ds.View()
	if ds.cache.key.advanced != true {
		t.Fatal("expected cache key advanced=true after pressing a")
	}
}
