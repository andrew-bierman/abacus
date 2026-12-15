package tui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

func startupFilterModel(path, tab string, th Theme) *Model {
	b, p := boardFake(), tasksFake()
	return New([]core.Entry{{Module: b, Detection: b.Det}, {Module: p, Detection: p.Det}},
		WithTheme(th), WithTab(tab), WithSavedFilters(core.SavedFilters{Path: path}))
}

func TestBoardAndKanbanSavedFiltersSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saved-filters.json")
	start := func(tab string) *Model {
		m := startupFilterModel(path, "tasks", asciiTheme())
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
			if s.list.cur != viewKanban || s.list.text != queries[i] || kanbanCardIDs(s) != "ac-15 ac-30 ac-33" {
				t.Fatalf("filtered Kanban:\n%s", s.View())
			}
		}
		press(press(press(m, "ctrl+o"), "d"), "y")
		if strings.Contains(m.View(), "mine") || !strings.Contains(m.View(), "another") {
			t.Fatalf("delete in %s:\n%s", tab, m.View())
		}
		if len((core.SavedFilters{Path: path, Board: tab == "1"}).List()) != 1 {
			t.Fatal("delete did not persist")
		}
	}
}

func TestBoardAndKanbanStartupFiltersAreIndependentAcrossSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saved-filters.json")
	tasks, board := core.SavedFilters{Path: path}, core.SavedFilters{Path: path, Board: true}
	for _, preset := range []struct {
		store core.SavedFilters
		text  string
	}{{tasks, "label:ui"}, {board, "channel:work"}} {
		if err := preset.store.Save("mine", preset.text); err != nil {
			t.Fatal(err)
		}
	}
	start := func(tab string, loaded bool) *Model {
		m := startupFilterModel(path, tab, asciiTheme())
		sized(m, 120, 40)
		if loaded {
			m.Update(boardMsg{report: fixtureBoard()})
		}
		m.Update(taskSnapshotMsg{snap: fixtureSnapshot()})
		m.Init()
		if !loaded {
			m.Update(boardMsg{report: fixtureBoard()})
		}
		return m
	}
	toggle := func(m *Model) {
		press(press(press(m, "ctrl+o"), "P"), "esc")
	}
	m := start("board", false)
	b := inner(m.active()).(*boardSection)
	toggle(m)
	if b.filter.text != "" || len(b.ids()) != 4 {
		t.Fatal("pin changed the current Board filter")
	}
	press(press(m, "2"), "v")
	s := tasksSec(m)
	toggle(m)
	if s.board().Shown != 12 {
		t.Fatal("pin changed the current Kanban filter")
	}

	for _, loaded := range []bool{false, true} {
		m = start("board", loaded)
		b = inner(m.active()).(*boardSection)
		if got := b.ids(); !slices.Equal(got, []string{"k:16", "k:6"}) {
			t.Fatalf("Board startup rows (loaded=%t): %v", loaded, got)
		}
		cmd(press(m, "2"), "kanban")
		if got := kanbanCardIDs(tasksSec(m)); got != "ac-15 ac-30 ac-33" {
			t.Fatalf("Kanban startup cards: %s", got)
		}
	}
	if result, _ := b.jumpTo(core.SearchResult{ID: "t:2"}); result != jumpCleared {
		t.Fatal("search hit unavailable after clearing Board startup query")
	}
	press(m, "1")
	if b.filter.text != "" || b.selected != "t:2" {
		t.Fatal("revisiting Board reset the search jump")
	}
	toggle(m)
	m = start("board", false)
	b = inner(m.active()).(*boardSection)
	if b.filter.text != "" || len(b.ids()) != 4 {
		t.Fatal("Board startup query remained after unpin")
	}

	// Delete a pinned shared Tasks preset from List, and a pinned Board preset from Board.
	if err := board.SetStartup("mine", true); err != nil {
		t.Fatal(err)
	}
	press(press(press(m, "ctrl+o"), "d"), "y")
	press(m, "2")
	press(press(press(m, "ctrl+o"), "d"), "y")
	m = start("board", true)
	if b = inner(m.active()).(*boardSection); len(b.ids()) != 4 {
		t.Fatalf("deleted Board choice restored: %v", b.ids())
	}
	press(press(m, "2"), "v")
	if tasksSec(m).board().Shown != 12 || len(tasks.List()) != 0 || len(board.List()) != 0 {
		t.Fatal("deletion did not clear both presets and defaults")
	}
}

func TestBoardStartupFilterLeavesCtrlSForTheComposer(t *testing.T) {
	s, _, _ := composeRig(t, 120, 32)
	store := core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json"), Board: true}
	if err := store.Save("work", "channel:work"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStartup("work", true); err != nil {
		t.Fatal(err)
	}
	s.fil.store = store
	s.activate()
	if s.filter.text != "channel:work" || !slices.Equal(s.ids(), []string{"k:16", "k:6"}) {
		t.Fatalf("unexpected Board startup results: %s %v", s.filter.text, s.ids())
	}
	press(s, "c")
	typeLine(s, "a reply for review")
	_, review := s.Update(bk("ctrl+s"))
	if review == nil || s.fil.mode != filterNone {
		t.Fatal("Ctrl+S failed to start draft review")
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
	for _, tc := range []struct {
		id   string
		want jumpResult
	}{{"t:gone", jumpGone}, {"k:6", jumpOK}} {
		if result, _ := s.jumpTo(core.SearchResult{ID: tc.id}); result != tc.want || s.filter.text != "status:ready" {
			t.Fatalf("jump to %s changed the filter or returned %v", tc.id, result)
		}
	}
	if result, _ := s.jumpTo(core.SearchResult{ID: "t:2"}); result != jumpCleared || s.selected != "t:2" || s.filter.text != "" {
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

func TestBoardFirstVisitThroughSearchClearsPinOnlyForSession(t *testing.T) {
	store := core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json"), Board: true}
	if err := store.Save("work", "channel:work"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStartup("work", true); err != nil {
		t.Fatal(err)
	}
	board, tasks := boardFake(), tasksFake()
	m := New([]core.Entry{{Module: board, Detection: board.Det}, {Module: tasks, Detection: tasks.Det}},
		WithTab("tasks"), WithTheme(asciiTheme()), WithSavedFilters(core.SavedFilters{Path: store.Path}))
	sized(m, 120, 40)
	m.Update(boardMsg{report: fixtureBoard()})
	r := fixtureBoard()
	r.Tasks[0].State, r.Threads[1].Replies = "changed", r.Threads[1].Replies+1
	m.Update(boardMsg{report: r})
	for _, k := range ctrlK("deploys") {
		press(m, k)
	}
	press(m, "enter")
	s := secAt(m, tabBoard).(*boardSection)
	if activeTab(m) != "Board" || s.selected != "t:2" || s.filter.text != "" || !strings.Contains(m.note, "Cleared the filter in Board") {
		t.Fatalf("search jump: tab %q, row %q, filter %q, notice %q", activeTab(m), s.selected, s.filter.text, m.note)
	}
	if !s.isNew("k:16") || s.isNew("t:2") {
		t.Fatal("only the final jump target should have been marked seen")
	}
	m.Update(boardMsg{report: r})
	if s.selected != "t:2" || s.filter.text != "" {
		t.Fatal("refresh restored the pin or changed the jump selection")
	}
	if pin, ok := store.Startup(); !ok || pin.Name != "work" {
		t.Fatalf("search jump changed the stored pin: %+v", pin)
	}
}

func TestBoardRefreshLeavesHiddenDetailUnreadAndResetsScroll(t *testing.T) {
	b, tasks := boardFake(), tasksFake()
	m := New([]core.Entry{{Module: b, Detection: b.Det}, {Module: tasks, Detection: tasks.Det}}, WithTheme(asciiTheme()))
	sized(m, 120, 40)
	press(m, "1")
	m.Update(boardMsg{report: fixtureBoard()})
	press(m, "2")
	report := fixtureBoard()
	report.Threads[0].Replies++
	m.Update(boardMsg{report: report})
	s := secAt(m, tabBoard).(*boardSection)
	if !s.isNew("t:15") {
		t.Fatal("inactive detail was marked read")
	}
	sized(m, 80, 40)
	press(m, "1")
	if !s.isNew("t:15") {
		t.Fatal("stacked list must not mark detail read")
	}
	press(m, "enter")
	if s.isNew("t:15") || !s.drilled || !strings.Contains(m.View(), "latest:") {
		t.Fatal("opening the stacked detail must show it and mark it seen")
	}
	s.detailOff = 4
	report.Threads = report.Threads[1:]
	m.Update(boardMsg{report: report})
	if s.selected != "t:2" || s.detailOff != 0 {
		t.Fatalf("refresh reanchored to %q at scroll %d", s.selected, s.detailOff)
	}
	report.Threads, report.Tasks = nil, nil
	m.Update(boardMsg{report: report})
	if s.drilled || s.selected != "" {
		t.Fatalf("empty refresh left a drilled detail or selection %q", s.selected)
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
	press(m, "esc")
	if s.isNew("t:15") || !strings.Contains(m.View(), "latest:") {
		t.Fatal("dismissed search must expose and mark the side-by-side detail seen")
	}
}

func TestBoardCancelRestoresFilterAndBoundsPastedText(t *testing.T) {
	s, _, _ := newInspectSection()
	s.Update(boardMsg{report: fixtureBoard()})
	typeLine(press(s, "/"), "channel:work")
	press(s, "enter")
	press(press(s, "/"), "ctrl+u")
	press(s, strings.Repeat("é", query.MaxLen+1))
	if got := len([]rune(s.filter.text)); got != query.MaxLen {
		t.Fatalf("pasted query has %d runes, want %d", got, query.MaxLen)
	}
	press(s, "esc")
	if s.filter.text != "channel:work" || s.filter.typing || !slices.Equal(s.ids(), []string{"k:16", "k:6"}) {
		t.Fatalf("cancel lost filter %q, rows %v", s.filter.text, s.ids())
	}
	press(s, "esc")
	if len(s.ids()) != 4 {
		t.Fatal("escape while browsing must clear the query")
	}
}
