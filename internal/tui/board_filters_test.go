package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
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
		press(m, "ctrl+o")
		if !strings.Contains(m.View(), "▸ * mine") || !strings.Contains(m.View(), queries[i]) {
			t.Fatalf("picker after restart in %s:\n%s", tab, m.View())
		}
		press(m, "enter")
		press(press(press(m, "ctrl+o"), "d"), "y")
		if strings.Contains(m.View(), "mine") || !strings.Contains(m.View(), "another") {
			t.Fatalf("delete in %s:\n%s", tab, m.View())
		}
		if len((core.SavedFilters{Path: path, Board: tab == "1"}).List()) != 1 {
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
	typeLine(press(s, "/"), `"review the fix"`)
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
	if result, _ := s.jumpTo(core.SearchResult{ID: "t:gone"}); result != jumpGone || s.filter.text != `"review the fix"` {
		t.Fatal("gone jump should preserve the active filter")
	}
	if result, _ := s.jumpTo(core.SearchResult{ID: "k:6"}); result != jumpOK || s.filter.text != `"review the fix"` {
		t.Fatal("visible jump should preserve the active filter")
	}
	if result, _ := s.jumpTo(core.SearchResult{ID: "t:2"}); result != jumpCleared || s.selected != "t:2" || s.filter.text != "" {
		t.Fatal("jump to hidden row should clear filter and select the search hit")
	}
}

func TestBoardInvalidFilterKeepsLastMatchAndCannotBeSaved(t *testing.T) {
	s, _, _ := newInspectSection()
	s.Update(boardMsg{report: fixtureBoard()})
	typeLine(press(s, "/"), "channel:work")
	press(s, "enter")
	press(s, "/")
	press(s, " status:ready")
	if got := strings.Join(s.ids(), " "); got != "k:16 k:6" {
		t.Fatalf("invalid filter lost last match: %s", got)
	}
	press(s, "ctrl+s")
	if !s.Capturing() || s.fil.mode != filterNone || !strings.Contains(s.View(), "Invalid filter") {
		t.Fatalf("invalid query was accepted:\n%s", s.View())
	}
	press(s, "esc")
	if s.Capturing() || s.filter.text != "channel:work" || s.filter.err != nil {
		t.Fatal("escape should cancel the draft and restore the active filter")
	}
	typeLine(press(press(s, "/"), "ctrl+u"), strings.Repeat("é", query.MaxLen+1))
	if got := len([]rune(s.filter.draft)); got != query.MaxLen {
		t.Fatalf("query bounded at %d runes, got %d", query.MaxLen, got)
	}
	press(press(s, "esc"), "esc")
	if len(s.ids()) != 4 {
		t.Fatal("escape in browsing must clear the filter")
	}
}

func TestBoardFirstActivationDuringReadAndLaterVisits(t *testing.T) {
	s, _, _ := newInspectSection()
	s.fil.store = core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json"), Board: true}
	if err := s.fil.store.Save("work", "channel:work"); err != nil {
		t.Fatal(err)
	}
	if err := s.fil.store.TogglePin("work"); err != nil {
		t.Fatal(err)
	}
	tasks := core.SavedFilters{Path: s.fil.store.Path}
	if err := tasks.Save("ui", "label:ui"); err != nil {
		t.Fatal(err)
	}
	if err := tasks.TogglePin("ui"); err != nil {
		t.Fatal(err)
	}

	s.searchLoad()
	s.activate()
	if !s.busy || s.fetches != 1 || s.filter.text != "channel:work" {
		t.Fatalf("activation during read: busy=%v fetches=%d filter=%q", s.busy, s.fetches, s.filter.text)
	}
	s.Update(boardMsg{report: fixtureBoard()})
	if got := s.ids(); !slices.Equal(got, []string{"k:16", "k:6"}) {
		t.Fatalf("pin after first read: %v", got)
	}
	typeLine(press(press(s, "/"), "ctrl+u"), "deploys")
	press(s, "enter")
	s.deactivate()
	s.activate()
	if s.filter.text != "deploys" || !slices.Equal(s.ids(), []string{"t:2"}) {
		t.Fatalf("second visit: filter %q, rows %v", s.filter.text, s.ids())
	}

	typeLine(press(s, "ctrl+s"), "deploys")
	press(s, "enter")
	press(press(press(s, "ctrl+o"), "j"), "p")
	if pin, ok := s.fil.store.Pinned(); !ok || pin.Name != "deploys" {
		t.Fatalf("replacement pin: %+v", pin)
	}
	press(s, "p")
	if _, ok := s.fil.store.Pinned(); ok || len(s.fil.store.List()) != 2 {
		t.Fatal("unpin should keep both Board entries")
	}
	if pin, ok := tasks.Pinned(); !ok || pin.Name != "ui" {
		t.Fatalf("Kanban pin changed: %+v", pin)
	}
}

func TestBoardLegacyUnsupportedFilterKeepsCurrentQuery(t *testing.T) {
	s, _, _ := newInspectSection()
	s.fil.store = core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json"), Board: true}
	if err := os.WriteFile(s.fil.store.Path, []byte(`{"schema_version":1,"board_filters":[{"name":"legacy","query":"status:ready"}],"board_pin":"legacy"}`), 0600); err != nil {
		t.Fatal(err)
	}
	s.Update(boardMsg{report: fixtureBoard()})
	typeLine(press(s, "/"), "channel:work")
	press(s, "enter")
	s.activate()
	press(press(s, "ctrl+o"), "enter")
	if s.filter.text != "channel:work" || !strings.Contains(s.notice, "no longer parses") {
		t.Fatalf("legacy apply: filter %q, notice %q", s.filter.text, s.notice)
	}
}

func TestBoardFirstVisitThroughSearchClearsPinOnlyForSession(t *testing.T) {
	store := core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json"), Board: true}
	if err := store.Save("work", "channel:work"); err != nil {
		t.Fatal(err)
	}
	if err := store.TogglePin("work"); err != nil {
		t.Fatal(err)
	}
	board, tasks := boardFake(), tasksFake()
	m := New([]core.Entry{{Module: board, Detection: board.Det}, {Module: tasks, Detection: tasks.Det}},
		WithTab("tasks"), WithTheme(asciiTheme()), WithSavedFilters(core.SavedFilters{Path: store.Path}))
	sized(m, 120, 40)
	m.Update(boardMsg{report: fixtureBoard()})
	for _, k := range ctrlK("deploys") {
		press(m, k)
	}
	press(m, "enter")
	s := secAt(m, tabBoard).(*boardSection)
	if activeTab(m) != "Board" || s.selected != "t:2" || s.filter.text != "" || !strings.Contains(m.note, "Cleared the filter in Board") {
		t.Fatalf("search jump: tab %q, row %q, filter %q, notice %q", activeTab(m), s.selected, s.filter.text, m.note)
	}
	m.Update(boardMsg{report: fixtureBoard()})
	if s.selected != "t:2" || s.filter.text != "" {
		t.Fatal("refresh restored the pin or changed the jump selection")
	}
	if pin, ok := store.Pinned(); !ok || pin.Name != "work" {
		t.Fatalf("search jump changed the stored pin: %+v", pin)
	}
}

func TestBoardRefreshLeavesHiddenDetailUnreadAndResetsScroll(t *testing.T) {
	s, _, _ := newInspectSection()
	s.Update(boardMsg{report: fixtureBoard()})
	s.deactivate()
	report := fixtureBoard()
	report.Threads[0].Replies++
	s.Update(boardMsg{report: report})
	if !s.isNew("t:15") {
		t.Fatal("hidden detail was marked read")
	}
	s.activate()
	s.Update(boardMsg{report: report})
	if s.isNew("t:15") {
		t.Fatal("visible detail was left unread")
	}
	s.detailOff = 4
	report.Threads = report.Threads[1:]
	s.Update(boardMsg{report: report})
	if s.selected != "t:2" || s.detailOff != 0 {
		t.Fatalf("refresh reanchored to %q at scroll %d", s.selected, s.detailOff)
	}
}

func TestBoardRefreshLeavesDetailCoveredBySearchUnread(t *testing.T) {
	b := boardFake()
	m := New([]core.Entry{{Module: b, Detection: b.Det}}, WithTheme(asciiTheme()))
	sized(m, 120, 40)
	press(m, "1")
	m.Update(boardMsg{report: fixtureBoard()})
	press(m, "ctrl+k")
	r := fixtureBoard()
	r.Threads[0].Replies++
	m.Update(boardMsg{report: r})
	s := secAt(m, tabBoard).(*boardSection)
	if !s.active || m.search == nil || !s.isNew("t:15") {
		t.Fatal("search covers the selected Board detail")
	}
}
