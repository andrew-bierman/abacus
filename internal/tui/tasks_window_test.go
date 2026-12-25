package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// The Tasks list draws the rows on screen from column widths it measured once and kept (layoutFor). These
// tests hold it to what drawing everything afresh would show.

// windowSnap is a tracker with something in every column: the hostile tree (wide runes, a deep chain, a
// parent cycle), then n tasks under a few epics. The longest cell of each column sits far down the list, so
// widths taken from the rows on screen alone would be wrong. long makes the ids, names and labels longer.
func windowSnap(t testing.TB, n int, long bool) core.TaskSnapshot {
	t.Helper()
	snap := hostileTreeSnapshot(t)
	status := []string{"open", "in_progress", "blocked", "closed", "deferred"}
	kinds := []string{"bug", "feature", "task", ""}
	for i := 0; i < n; i++ {
		it := core.TaskIssue{ID: fmt.Sprintf("w%d", i), Title: fmt.Sprintf("work %d", i), Status: status[i%len(status)], Priority: i % 5, Type: kinds[i%len(kinds)], CreatedAt: goldenNow.Add(-time.Duration(i*i) * time.Hour)}
		if i%3 == 0 {
			it.Assignee, it.Labels = "al", []string{"ui"}
		}
		if i >= 6 {
			it.Deps = []core.TaskDep{{DependsOn: fmt.Sprintf("w%d", i%6), Type: "parent-child"}, {DependsOn: fmt.Sprintf("w%d", i-1), Type: "blocks"}}
		}
		if i == n-10 { // not closed, so the open filter keeps it
			it.ID, it.Title, it.Assignee, it.Labels = "w-longer-id-50", "漢字 work", "alexandra", []string{"backend", "slow", "everywhere"}
			if long {
				it.ID, it.Labels = "w-the-longest-id-of-them-all", []string{"backend", "slow", "everywhere", "again"}
			}
		}
		snap.Issues = append(snap.Issues, it)
	}
	return snap
}

// windowPlaces is a workspace report that places a few of windowSnap's tasks.
func windowPlaces(label string) *core.WorkspaceReport {
	at := func(id, label string) core.Placement {
		it, _ := taskItem(core.Task{ID: id})
		return core.Placement{ID: id, Item: it, Host: "mac-one", Session: "s", Label: label, Match: core.MatchExact}
	}
	two, _ := taskItem(core.Task{ID: "w2"})
	return &core.WorkspaceReport{State: core.Connected, Placements: []core.Placement{at("w1", "one"), at("w40", label)},
		Ambiguous: []core.Ambiguity{{Item: two, Candidates: []core.Placement{at("w2", "a"), at("w2", "b")}}}}
}

// walkList takes one section through everything that changes what the list shows, calling check after each step.
func walkList(t *testing.T, th, other Theme, w int, tree bool, check func(step string, s *tasksSection)) {
	t.Helper()
	s := newTasksSection(core.Providers{}, &config{})
	s.SetTheme(th)
	s.Update(tea.WindowSizeMsg{Width: w, Height: 26})
	s.Update(tasksMsg{})
	s.Update(taskSnapshotMsg{snap: windowSnap(t, 60, false)})
	if !tree {
		send(s, "T")
	}
	if s.treeOn() != tree {
		t.Fatalf("tree %v, want %v", s.treeOn(), tree)
	}
	do := func(step string, f func()) {
		t.Helper()
		f()
		check(step, s)
	}
	press := func(keys ...string) {
		t.Helper()
		do(strings.Join(keys, " "), func() { send(s, keys...) })
	}
	do("start", func() {})
	press("j")
	press("space", "j", "space")
	do("to the end", func() { send(s, slices.Repeat([]string{"j"}, 90)...) })
	press("k", "k", "R")
	do("up a screen", func() { send(s, slices.Repeat([]string{"k"}, 25)...) })
	press("s")
	press("S")
	press("f")
	do("open filter again", func() {
		for s.list.preset != taskview.PresetOpen {
			send(s, "f")
		}
	})
	press("/", "w", "o", "r", "k")
	press("backspace", "enter")
	press("esc")
	press("h")
	press("-")
	press("+")
	do("other theme", func() { s.SetTheme(other) })
	do("first theme", func() { s.SetTheme(th) })
	do("hidden columns", func() { s.setUI(core.UIConfig{Columns: map[string][]string{"tasks": {"type", "dep", "done"}}}) })
	do("shown columns", func() { s.setUI(core.UIConfig{}) })
	do("workspace", func() {
		s.ws = &wsLayer{rep: windowPlaces("two")}
		s.ws.rep.Ambiguous = nil // "ambiguous" would be the widest cell before and after the move
	})
	do("workspace moved", func() { s.ws.rep = windowPlaces("a much longer place") })
	do("workspace, all workspaces", func() { s.sc.global = true })
	do("workspace, one workspace", func() { s.sc.global = false })
	do("workspace gone", func() { s.ws.rep = nil })
	do("all workspaces", func() { s.sc.global = true })
	do("one workspace", func() { s.sc.global = false })
	do("refresh", func() { s.Update(taskSnapshotMsg{snap: windowSnap(t, 66, true)}) })
	do("wider", func() { s.Update(tea.WindowSizeMsg{Width: w + 45, Height: 26}) })
	do("shorter", func() { s.Update(tea.WindowSizeMsg{Width: w, Height: 14}) })
	do("no height", func() { s.Update(tea.WindowSizeMsg{Width: w}) })
}

// drawAll is the list drawn the plain way: every row's cells, the widths fitted to all of them, every line.
// It uses nothing that was kept.
func drawAll(s *tasksSection, iw int) []string {
	th := s.th
	kept := s.layout
	s.layout = listLayout{}
	defer func() { s.layout = kept }()
	ly := *s.layoutFor(iw)
	hide := s.ui.Columns["tasks"]
	var styled, plain [][]string
	for i := range ly.rows {
		st, pl := s.rowCells(&ly, i)
		styled, plain = append(styled, st), append(plain, pl)
	}
	tb, hdr := ly.tb, ly.hdr
	var keep []int
	for i, name := range hdr {
		if !slices.Contains(hide, name) {
			keep = append(keep, i)
		}
	}
	tb = table{cols: pick(tb.cols, keep), gap: tb.gap}
	all := [][]string{pick(hdr, keep)}
	for i := range styled {
		styled[i], plain[i] = pick(styled[i], keep), pick(plain[i], keep)
		all = append(all, styled[i])
	}
	widths := tb.favor(1, 1, listTitleWant, max(iw-2, 1), tb.widestCells(all)).fitRows(max(iw-2, 1), all)
	lines := []string{"  " + th.Text(KindMuted, tb.rowT(th, widths, all[0]))}
	for i, r := range ly.rows {
		lead, marked := "  ", s.mk.set[r.ID]
		switch {
		case i == s.cursor && marked:
			lead = th.G("▸") + "+"
		case i == s.cursor:
			lead = th.G("▸") + " "
		case marked:
			lead = th.Text(KindAccent, "+") + " "
		}
		if i == s.cursor {
			lines = append(lines, th.Selected.Render(padTo(th.Trunc(lead+tb.rowT(th, widths, plain[i]), iw), iw)))
		} else {
			lines = append(lines, lead+tb.rowT(th, widths, styled[i]))
		}
	}
	return lines
}

func TestTheListOnScreenIsTheWholeListsWindow(t *testing.T) {
	oldNow := nowFn
	nowFn = func() time.Time { return goldenNow }
	t.Cleanup(func() { nowFn = oldNow })
	plain, color := NewTheme(asciiTheme().r).WithASCII(false), colorTheme().WithASCII(false)
	for _, th := range []struct {
		name       string
		one, other Theme
	}{{"no color", plain, plain.WithASCII(true)}, {"color", color, color.WithASCII(true)}, {"ascii", color.WithASCII(true), plain}} {
		for _, w := range []int{40, 60, 100, 139, 140, 170} { // the workspace column fits at 140 in the list and at 170 in the tree
			for _, tree := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/tree=%v", th.name, w, tree), func(t *testing.T) {
					placed := false
					walkList(t, th.one, th.other, w, tree, func(step string, s *tasksSection) {
						t.Helper()
						// A frame drawn with what was kept is the frame drawn without it.
						got := s.View()
						top := s.top
						s.layout = listLayout{}
						if want := s.View(); got != want {
							t.Fatalf("%s: the kept layout is stale\ngot\n%s\nwant\n%s", step, got, want)
						}
						// The rows on screen are the whole list's, wherever it was scrolled to.
						iw := duoLayout(s.width(), 0).listInner()
						all := drawAll(s, iw)
						head := strings.Contains(all[0], " where") // what is drawn, not what was decided
						if measured := s.layoutFor(iw).where; measured != head {
							t.Fatalf("%s: the workspace column is measured %v but drawn %v", step, measured, head)
						}
						placed = placed || head
						for _, h := range []int{0, 1, 2, 9} {
							for _, from := range []int{0, top, len(s.rows())} {
								wantTop := from
								want := windowLines(s.th, all, s.cursor+1, h, &wantTop)
								s.top = from
								if got := s.listLines(iw, h); !slices.Equal(got, want) || s.top != wantTop {
									t.Fatalf("%s: h %d from %d: top %d, want %d\ngot\n%s\nwant\n%s", step, h, from, s.top, wantTop, strings.Join(got, "\n"), strings.Join(want, "\n"))
								}
							}
						}
						s.top = top
					})
					if want := w >= 170; placed != want { // at 140 these rows leave it no room
						t.Errorf("the workspace column was on screen: %v, want %v", placed, want)
					}
				})
			}
		}
	}
}

// A column is as wide as its widest cell in the whole list, on screen or not.
func TestAWideCellFarDownTheListSetsItsColumn(t *testing.T) {
	for _, tree := range []bool{false, true} {
		width := func(id string) int {
			snap := core.TaskSnapshot{ReadAt: goldenNow}
			for i := 0; i < 200; i++ {
				it := core.TaskIssue{ID: fmt.Sprintf("a%03d", i), Title: "task", Status: "open"}
				if i == 199 {
					it.ID = id
				}
				if tree && i > 0 {
					it.Deps = []core.TaskDep{{DependsOn: "a000", Type: "parent-child"}}
				}
				snap.Issues = append(snap.Issues, it)
			}
			s := treeSection(t, snap, nil)
			head := s.listLines(60, 10)[0]
			return strings.Index(head, "title")
		}
		if short, long := width("z1"), width("z123456789"); long-short != 6 {
			t.Errorf("tree %v: the title starts at %d, and at %d with a ten-cell id off screen; want 6 more", tree, short, long)
		}
	}
}
