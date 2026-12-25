package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The question a staged setting asks, and the row it is about, are on screen at every size the cockpit
// draws: y applies it, so it must never be below the fold.
func TestSettingsConfirmAndCursorStayOnScreenInAShortTerminal(t *testing.T) {
	for _, sz := range [][2]int{{40, 12}, {60, 20}, {80, 24}, {100, 40}} {
		m, _, _, _ := settingsModel(t, false)
		m = press(sized(m, sz[0], sz[1]), ",")
		last := len(m.(*Model).settings.rows) - 1
		for i := 0; i < last; i++ {
			m = press(m, "down")
			if v, want := m.View(), "▸ [x] "+m.(*Model).settings.rows[i+1].label(); !strings.Contains(v, want) {
				t.Fatalf("%v: the cursor row %q is off screen:\n%s", sz, want, v)
			}
		}
		m = press(m, " ")
		v := m.View()
		if m.(*Model).settings.staged == nil || !strings.Contains(v, "n cancel") || !strings.Contains(v, "set ui.columns.tasks") {
			t.Errorf("%v: the staged change is not whole on screen:\n%s", sz, v)
		}
		// The longest question: every view hidden.
		m = press(m, "n")
		o := m.(*Model).settings
		o.stage("ui.hidden_views", strings.Join(core.UIViewNames, ","))
		if v := m.View(); !strings.Contains(v, "set ui.hidden_views") || !strings.Contains(v, "n cancel") {
			t.Errorf("%v: the longest question is cut:\n%s", sz, v)
		}
	}
}

// Going from one panel to two at 100 columns gives the list less room than it had at 80: it is the columns
// the detail repeats that go, not the titles.
func TestTaskTitlesOutrankTheMinorColumnsBesideTheDetail(t *testing.T) {
	for _, flat := range []bool{false, true} {
		s := treeSection(t, realTreeSnapshot(t), nil)
		s.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		if flat {
			send(s, "T")
		}
		v := s.View()
		for _, title := range []string{"Wire the lease heartbeat", "Queue attention digest", "Kanban cards show blockers"} {
			if !strings.Contains(v, title) {
				t.Errorf("flat=%v: %q is cut while minor columns are kept:\n%s", flat, title, v)
			}
		}
	}
}

// favor never widens the table, never costs a column that matters as much, and leaves a table with no room alone.
func TestFavorKeepsTheImportantColumnsAndTheWidth(t *testing.T) {
	long := strings.Repeat("x", 60)
	rows := [][]string{{"tr-09k.1.2", long, "o", "P1", "!1>1", "chore", "120d", "somebody"}}
	for w := 1; w <= 160; w++ {
		plain, got := listTable.fitRows(w, rows), listTable.favor(1, 1, listTitleWant, w, listTable.widestCells(rows)).fitRows(w, rows)
		if sum(got)+max(kept(got)-1, 0) > w {
			t.Fatalf("w=%d: %v is too wide", w, got)
		}
		for i := 0; i < 5; i++ { // id, title, status, priority and the dependency marks
			if plain[i] > 0 && got[i] == 0 {
				t.Fatalf("w=%d: column %d was lost: %v, was %v", w, i, got, plain)
			}
		}
		if got[1] < plain[1] {
			t.Fatalf("w=%d: the title shrank: %v, was %v", w, got, plain)
		}
	}
	if listTable.cols[1].min != 14 {
		t.Fatal("favor changed the shared table")
	}
}

// At 140 columns the evidence column gives way to the task and the branch; with room for all, it is back.
func TestAgentsTaskOutranksEvidence(t *testing.T) {
	m := agentsModel(t, fixtureAgents())
	if v := sized(m, 140, 36).View(); strings.Contains(v, "~transcri") || !strings.Contains(v, "Bump the lockfile ") {
		t.Errorf("140 columns:\n%s", v)
	}
	if v := sized(m, 200, 36).View(); !strings.Contains(v, "~transcript") || !strings.Contains(v, "Rename the barrel type everywhere") {
		t.Errorf("200 columns:\n%s", v)
	}
}

// With one panel at a time, enter and esc are the only way in and out of the detail: the footer names them at
// every width, on every tab with rows.
func TestNarrowFooterNamesTheWayIntoTheDetailAndBack(t *testing.T) {
	foot := func(v string) string { l := strings.Split(v, "\n"); return l[len(l)-1] }
	for _, w := range []int{40, 60, 80, 99} {
		m := sized(load(t, asciiTheme(), nil), w, 24)
		for _, tab := range []string{"1", "2", "3", "4"} {
			m = press(m, tab)
			if f := foot(m.View()); !strings.Contains(f, "enter details") || !strings.Contains(f, "q quit") || lipgloss.Width(f) > w {
				t.Errorf("w=%d tab %s: %q", w, tab, f)
			}
			m = press(m, "enter")
			if f := foot(m.View()); !strings.Contains(f, "esc back") {
				t.Errorf("w=%d tab %s, in the detail: %q", w, tab, f)
			}
			m = press(m, "esc")
		}
	}
}

func TestHelpNeverCutsACommandGroupTitle(t *testing.T) {
	for _, w := range []int{60, 80, 140} {
		m := press(sized(load(t, asciiTheme(), nil), w, 60), "?")
		if v := m.View(); !strings.Contains(v, "Demo data and first run  demo live welcome") {
			t.Errorf("w=%d: a group title is cut:\n%s", w, v)
		}
	}
}
