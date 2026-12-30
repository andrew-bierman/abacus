package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

func TestDisplayWidthMatchesLipglossAcrossRunesAndANSI(t *testing.T) {
	// Every box-drawing and block-element rune in oneCellStrict must have exact width 1.
	for r := rune('─'); r <= '▟'; r++ {
		s := string(r)
		if got, want := displayWidth(s), lipgloss.Width(s); got != want {
			t.Fatalf("U+%04X %q: displayWidth=%d lipgloss=%d", r, s, got, want)
		}
	}
	// Every glyph in asciiGlyphs must agree with lipgloss.Width.
	for g := range asciiGlyphs {
		if got, want := displayWidth(g), lipgloss.Width(g); got != want {
			t.Fatalf("glyph %q: displayWidth=%d lipgloss=%d", g, got, want)
		}
	}
	cases := []string{
		"",
		"plain ascii 123",
		"\x1b[38;5;240mac-0001\x1b[0m \x1b[1mTask\x1b[0m",
		"\x1b[38;2;88;166;255m▸\x1b[0m ├─ ○ ac-12 · ⊘2→1",
		"e\u0301 combining",
		"你好 wide CJK",
		"line1\nline2 longer",
		"😀 emoji",
		"\x1b]8;;https://example.com\x07link\x1b]8;;\x07",
		"▸\ufe0f variation",
	}
	for _, s := range cases {
		if got, want := displayWidth(s), lipgloss.Width(s); got != want {
			t.Errorf("%q: displayWidth=%d lipgloss=%d", s, got, want)
		}
	}
	// Fast path over styled ASCII + TUI glyphs must not allocate.
	styled := "\x1b[38;5;240m├─ \x1b[0m○ ac-0042 · Lease heartbeat ⊘2→1"
	if allocs := testing.AllocsPerRun(50, func() { _ = displayWidth(styled) }); allocs != 0 {
		t.Errorf("displayWidth(styled) allocated %.0f times, want 0", allocs)
	}
}

func TestTreeGuideWidthMatchesRenderedGuideAcrossThemes(t *testing.T) {
	guides := []string{"▾ ", "▹ ", "├── ", "└─▾ ", "│ └─▹ ", "… ", "… ├── ", "◇ ", "  "}
	for _, th := range []Theme{Theme{}, Theme{}.WithASCII(true)} {
		for _, g := range guides {
			got := treeGuideWidth(th, g)
			want := cellWidth(treeGuide(th, core.TaskTreeRow{Guide: g}))
			if got != want {
				t.Errorf("ascii=%v guide %q: treeGuideWidth=%d, rendered=%d", th.ascii, g, got, want)
			}
		}
	}
}

func TestTableRowTAndFitToAllocations(t *testing.T) {
	th := DefaultTheme()
	tb := table{
		cols: []column{
			{min: 6, max: 14, prio: 0},
			{min: 12, prio: 0},
			{min: 6, max: 10, prio: 1, right: true},
			{min: 4, max: 8, prio: 2},
		},
		gap: 2,
	}
	widths := tb.fit(80)
	cells := []string{"ac-0042", "Lease heartbeat renewal", "12m", "open"}
	row := tb.rowT(th, widths, cells)
	if w := lipgloss.Width(row); w != 80 {
		t.Fatalf("row width = %d, want 80: %q", w, row)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_ = tb.rowT(th, widths, cells)
	}); allocs > 2 {
		t.Errorf("table.rowT allocated %.0f times, want <= 2", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_ = tb.fit(80)
	}); allocs > 2 {
		t.Errorf("table.fit allocated %.0f times, want <= 2", allocs)
	}
	// Theme.fitTo exact-width hit allocates nothing.
	exact := strings.Repeat("a", 40)
	if allocs := testing.AllocsPerRun(50, func() {
		if got := th.fitTo(exact, 40); got != exact {
			t.Fatalf("unexpected fitTo %q", got)
		}
	}); allocs != 0 {
		t.Errorf("Theme.fitTo(exact) allocated %.0f times, want 0", allocs)
	}
}

func TestTreeClimbAndTableStatsAvoidPerFrameLargeAllocs(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	const n = 2000
	snap := core.TaskSnapshot{ReadAt: now, Issues: make([]core.TaskIssue, n)}
	snap.Issues[0] = core.TaskIssue{ID: "ep-1", Title: "Epic root", Status: "open", Priority: 1, UpdatedAt: now, CreatedAt: now}
	for i := 1; i < n; i++ {
		snap.Issues[i] = core.TaskIssue{
			ID:        fmt.Sprintf("ac-%04d", i),
			Title:     fmt.Sprintf("Child task %d", i),
			Status:    "open",
			Priority:  i % 5,
			Deps:      []core.TaskDep{{Type: "parent-child", DependsOn: "ep-1"}},
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
			CreatedAt: now.Add(-time.Duration(i) * time.Hour),
		}
	}
	s := newTasksSection(core.Providers{}, &config{audit: &memAudit{}})
	s.SetTheme(DefaultTheme())
	s.list.view = taskview.Build(snap, now)
	s.recomputeTree()
	if len(s.list.tree.rows) != n {
		t.Fatalf("got %d tree rows, want %d", len(s.list.tree.rows), n)
	}
	s.selected = s.list.tree.rows[100].ID
	s.cursor = 100

	// climbToListed when selected task is visible must allocate nothing.
	if allocs := testing.AllocsPerRun(50, func() {
		s.climbToListed()
	}); allocs != 0 {
		t.Errorf("climbToListed(visible) allocated %.0f times, want 0", allocs)
	}

	// Folding ep-1 hides ac-0100; climbToListed climbs to ep-1.
	s.list.tree.folded = map[string]bool{"ep-1": true}
	s.recomputeTree()
	s.climbToListed()
	if s.selected != "ep-1" {
		t.Fatalf("climbToListed selected = %q, want ep-1", s.selected)
	}

	// Unfold and check cached treeWidthStats allocates nothing after initial warm-up.
	s.list.tree.folded = map[string]bool{}
	s.recomputeTree()
	g0, id0 := s.treeWidthStats()
	if g0 == 0 || id0 == 0 {
		t.Fatalf("expected non-zero tree stats, got guide=%d id=%d", g0, id0)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		g, id := s.treeWidthStats()
		if g != g0 || id != id0 {
			t.Fatalf("cached stats changed: %d/%d vs %d/%d", g, id, g0, id0)
		}
	}); allocs != 0 {
		t.Errorf("cached treeWidthStats allocated %.0f times, want 0", allocs)
	}
}
