package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestBoardAndKanbanSavedFiltersSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saved-filters.json")
	start := func(tab string) *Model {
		b, p := boardFake(), tasksFake()
		m := New([]core.Entry{{Module: b, Detection: b.Det}, {Module: p, Detection: p.Det}},
			WithTheme(asciiTheme()), WithSavedFilters(core.SavedFilters{Path: path}))
		sized(m, 120, 40)
		m.Update(boardMsg{report: fixtureBoard()})
		m.Update(tasksMsg{report: fixtureTasks()})
		m.Update(taskSnapshotMsg{snap: fixtureSnapshot()})
		press(m, tab)
		if tab == "2" {
			press(m, "v")
		}
		return m
	}
	// Use the same name in both domains. Pinning must move the cursor with
	// the selected filter and the next session must see the same order.
	queries := []string{"channel:work", "label:ui"}
	for i, tab := range []string{"1", "2"} {
		m := start(tab)
		typeLine(press(m, "/"), queries[i])
		press(m, "enter")
		for _, name := range []string{"another", "mine"} {
			typeLine(press(m, "ctrl+s"), name)
			press(m, "enter")
		}
		press(press(press(m, "ctrl+o"), "j"), "p")
		if !strings.Contains(m.View(), "▸ * mine") {
			t.Fatalf("pin missing in %s:\n%s", tab, m.View())
		}
	}
	for i, tab := range []string{"1", "2"} {
		m := start(tab)
		press(m, "ctrl+o")
		if !strings.Contains(m.View(), "▸ * mine") || !strings.Contains(m.View(), queries[i]) {
			t.Fatalf("picker after restart in %s:\n%s", tab, m.View())
		}
		press(m, "enter")
		if tab == "1" {
			b := inner(m.active()).(*boardSection)
			if got := strings.Join(b.ids(), " "); got != "k:16 k:6" {
				t.Fatalf("filtered board rows %q", got)
			}
		} else {
			s := tasksSec(m)
			if s.list.cur != viewKanban || s.list.text != queries[i] || !strings.Contains(s.View(), "ac-15") {
				t.Fatalf("filtered Kanban:\n%s", s.View())
			}
		}
		press(press(press(m, "ctrl+o"), "d"), "y")
		if strings.Contains(m.View(), "mine") || !strings.Contains(m.View(), "another") {
			t.Fatalf("delete in %s:\n%s", tab, m.View())
		}
		if len((core.SavedFilters{Path: path, Board: tab == "1", Kanban: tab == "2"}).List()) != 1 {
			t.Fatal("delete did not persist")
		}
	}
}

func TestBoardFilterKeepsRefreshSearchAndReplyTargetsConsistent(t *testing.T) {
	s, _, _ := composeRig(t, 120, 32)
	typeLine(press(s, "/"), "watching")
	press(s, "enter")
	if got := strings.Join(s.ids(), " "); got != "t:15" {
		t.Fatalf("matching reply must select its parent thread: %s", got)
	}
	press(s, "esc")
	typeLine(press(s, "/"), "status:ready")
	press(s, "enter")
	r := fixtureBoard()
	r.Tasks[1].Cut = true
	s.Update(boardMsg{report: r})
	if got := strings.Join(s.ids(), " "); got != "k:6" || !s.cursorCut() || !strings.Contains(s.View(), "review the fix") {
		t.Fatalf("filtered task after refresh: %s\n%s", got, s.View())
	}
	if len(s.searchFeed().Docs) != len(core.BoardSearchDocs(r)) {
		t.Fatal("global search lost the hidden rows")
	}
	press(s, "c")
	if s.draft.to != "6" {
		t.Fatalf("reply addressed to %q", s.draft.to)
	}
	press(s, "esc")
	if result, _ := s.jumpTo(core.SearchResult{ID: "t:2"}); result != jumpOK || s.selected != "t:2" || s.filter.text != "" {
		t.Fatal("jump to hidden row should clear filter and select the search hit")
	}
}

func TestBoardInvalidFilterKeepsLastMatchAndCannotBeSaved(t *testing.T) {
	s, _, _ := newInspectSection()
	s.Update(boardMsg{report: fixtureBoard()})
	typeLine(press(s, "/"), "id:2")
	press(s, " bogus:")
	if got := strings.Join(s.ids(), " "); got != "t:2" {
		t.Fatalf("invalid filter lost last match: %s", got)
	}
	press(s, "ctrl+s")
	if !s.Capturing() || s.fil.mode != filterNone || !strings.Contains(s.View(), "Invalid filter") {
		t.Fatalf("invalid query was accepted:\n%s", s.View())
	}
	press(s, "esc")
	if s.Capturing() || len(s.ids()) != 4 {
		t.Fatal("escape must clear filter")
	}
}
