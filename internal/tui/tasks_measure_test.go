package tui

import (
	"math"
	"strconv"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

// measureRows sizes the list's columns from plainWidths instead of building every row's cells. It must
// measure exactly what plainCells makes, in every theme and at every width, or a column is cut or padded.
func TestPlainWidthsMatchPlainCells(t *testing.T) {
	rows := []core.TaskRow{
		{ID: "ab-1", Title: "Plain ASCII title", Status: "open", Priority: 2, Type: "task", Age: "3d", Assignee: "ada"},
		{ID: "ab-22", Title: "Epic with children", Status: "in_progress", Priority: 0, Type: "feature", ChildDone: 7, ChildTotal: 120, Labels: []string{"perf", "tui"}},
		{ID: "ws:ab-333", Title: "日本語のタイトル café", Status: "blocked", Priority: 4, Type: "bug", BlockedBy: 12, Blocks: 3, Labels: []string{"日本", "x"}},
		{ID: "ab-4", Title: "Held by an ancestor", Status: "deferred", Priority: 1, HeldBy: "ab-1", Blocks: 1000},
		{ID: "ab-5", Title: "Hostile \x1b[31mred\x1b[0m\ttab", Status: "closed", Priority: -3, Assignee: "eve\x07", Labels: []string{"a\x1bb", ""}},
		{ID: "ab-6", Title: "", Status: "weird", Priority: math.MinInt, Blocks: math.MaxInt},
		{ID: "ab-7", Title: "Zero-width\u200bjoin", Status: "missing", BlockedBy: 1, Age: "", Type: ""},
	}
	themes := map[string]Theme{"color": colorTheme(), "ascii": asciiTheme(), "color-ascii-glyphs": colorTheme().WithASCII(true)}
	for name, th := range themes {
		for _, w := range []int{80, bpWide, bpUltra, bpUltra + 40} {
			s := newTasksSection(core.Providers{}, &config{})
			s.SetTheme(th)
			s.Update(tea.WindowSizeMsg{Width: w, Height: 32})
			for _, r := range rows {
				cells := s.plainCells(nil, r)
				got := s.plainWidths(nil, r)
				if len(got) != len(cells) {
					t.Fatalf("%s/%d %s: %d widths for %d cells", name, w, r.ID, len(got), len(cells))
				}
				for c, cell := range cells {
					if want := cellWidth(cell); got[c] != want {
						t.Errorf("%s/%d %s column %d (%q): width %d, want %d", name, w, r.ID, c, cell, got[c], want)
					}
				}
			}
		}
	}
}

// Measuring a row allocates nothing: it runs once per task on every filter keystroke.
func TestPlainWidthsDoNotAllocate(t *testing.T) {
	s := newTasksSection(core.Providers{}, &config{})
	s.SetTheme(colorTheme())
	s.Update(tea.WindowSizeMsg{Width: bpUltra + 20, Height: 32})
	r := core.TaskRow{ID: "ab-22", Title: "Epic with children", Status: "in_progress", Priority: 3, Type: "feature", Age: "2h", Assignee: "ada",
		ChildDone: 7, ChildTotal: 120, BlockedBy: 4, Blocks: 9, Labels: []string{"perf", "tui", "scale"}}
	buf := make([]int, 0, 16)
	if n := testing.AllocsPerRun(100, func() { buf = s.plainWidths(buf[:0], r) }); n != 0 {
		t.Errorf("plainWidths took %v allocations per row, want 0", n)
	}
}

func TestIntWidthMatchesItoa(t *testing.T) {
	for _, n := range []int{0, 1, 9, 10, 99, 100, 12345, -1, -9, -10, -12345, math.MaxInt, math.MinInt, math.MinInt + 1} {
		if got, want := intWidth(n), len(strconv.Itoa(n)); got != want {
			t.Errorf("intWidth(%d) = %d, want %d", n, got, want)
		}
	}
}

// refReanchor is listNav.reanchor as it was written over a slice of ids, the behavior reanchorFunc keeps.
func refReanchor(n *listNav, ids []string, follow bool) {
	for i, id := range ids {
		if n.selected != "" && id == n.selected {
			n.cursor = i
			return
		}
	}
	n.cursor = min(n.cursor, max(0, len(ids)-1))
	if follow || n.selected == "" {
		n.remember(ids)
	}
}

// reanchorFunc keeps the selection on the same id without a slice of every id, as reanchor did.
func TestReanchorFuncMatchesReanchor(t *testing.T) {
	ids := []string{"a", "b", "c", "d"}
	for _, tc := range []struct {
		sel    string
		cursor int
		follow bool
		ids    []string
	}{
		{"c", 0, true, ids}, {"gone", 3, true, ids}, {"gone", 9, false, ids}, {"", 2, false, ids},
		{"a", 0, true, nil}, {"", 0, true, nil}, {"d", 1, false, []string{"d"}},
	} {
		want := listNav{selected: tc.sel, cursor: tc.cursor}
		refReanchor(&want, tc.ids, tc.follow)
		got := listNav{selected: tc.sel, cursor: tc.cursor}
		got.reanchorFunc(len(tc.ids), func(i int) string { return tc.ids[i] }, tc.follow)
		if got != want {
			t.Errorf("sel=%q cursor=%d follow=%v ids=%v: reanchorFunc %+v, reanchor %+v", tc.sel, tc.cursor, tc.follow, tc.ids, got, want)
		}
	}
}
