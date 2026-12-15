package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func boardFiltersModel(store core.SavedFilters) *Model {
	b := &boardWriteFake{boardProv: boardFake()}
	p := tasksFake()
	m := New([]core.Entry{{Module: b, Detection: b.Det}, {Module: p, Detection: p.Det}},
		WithTheme(asciiTheme()), WithSavedFilters(store), WithAudit(&memAudit{}),
		WithTreeState(core.NewTreeState(filepath.Join(filepath.Dir(store.Path), "tasks-tree.json"))))
	sized(m, 120, 40)
	m.Update(tasksMsg{report: fixtureTasks()})
	m.Update(taskSnapshotMsg{snap: fixtureSnapshot()})
	return m
}

func visitBoardWithReport(m *Model) *boardSection {
	press(m, "1")
	m.Update(boardMsg{report: fixtureBoard()})
	return inner(m.active()).(*boardSection)
}

func TestBoardAndKanbanSavedFiltersSurviveRestart(t *testing.T) {
	store := core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json")}
	m := boardFiltersModel(store)
	b := visitBoardWithReport(m)
	press(typeLine(press(m, "/"), "channel:work"), "enter")
	boardIDs := strings.Join(b.ids(), " ")
	if boardIDs != "k:16 k:6" {
		t.Fatalf("typed Board query matched %q", boardIDs)
	}
	press(typeLine(press(m, "ctrl+s"), "mine"), "enter")
	press(press(m, "ctrl+o"), "P")
	if out := m.View(); !strings.Contains(out, "[default] mine") {
		t.Fatalf("Board picker did not mark its startup default:\n%s", out)
	}
	press(m, "esc")

	press(press(m, "2"), "v")
	press(typeLine(press(m, "/"), "label:ui"), "enter")
	press(typeLine(press(m, "ctrl+s"), "mine"), "enter")
	press(press(m, "ctrl+o"), "P")

	m = boardFiltersModel(store)
	press(m, "1")
	b = inner(m.active()).(*boardSection)
	if b.filter.text != "channel:work" || b.loaded {
		t.Fatalf("first activation before fetch: filter %q, loaded %t", b.filter.text, b.loaded)
	}
	m.Update(boardMsg{report: fixtureBoard()})
	if got := strings.Join(b.ids(), " "); got != boardIDs {
		t.Fatalf("restored Board query matched %q, want %q", got, boardIDs)
	}
	press(press(m, "2"), "v")
	if got := kanbanFilterCards(tasksSec(m)); got != "ac-15 ac-30 ac-33" {
		t.Fatalf("restored Kanban query matched %q", got)
	}

	press(m, "1")
	press(m, "esc")
	press(press(m, "ctrl+o"), "enter")
	if got := strings.Join(b.ids(), " "); got != boardIDs {
		t.Fatalf("saved Board query matched %q, typed query matched %q", got, boardIDs)
	}
}

func TestBoardPickerReplacesUnpinsAndDeletesStartupDefault(t *testing.T) {
	store := core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json")}
	board := core.SavedFilters{Path: store.Path, Board: true}
	for _, sf := range []core.SavedFilter{{Name: "ready", Query: "status:ready"}, {Name: "work", Query: "channel:work"}} {
		if err := board.Save(sf.Name, sf.Query); err != nil {
			t.Fatal(err)
		}
	}
	m := boardFiltersModel(store)
	visitBoardWithReport(m)
	press(press(m, "ctrl+o"), "P")
	press(press(m, "j"), "P")
	if out := m.View(); !strings.Contains(out, "[default] work") || strings.Contains(out, "[default] ready") {
		t.Fatalf("replacement did not update the marker:\n%s", out)
	}
	if got := visitBoardWithReport(boardFiltersModel(store)).filter.text; got != "channel:work" {
		t.Fatalf("replacement restored %q", got)
	}

	press(m, "P")
	if _, ok := board.Default(); ok || len(board.List()) != 2 {
		t.Fatal("unpin must clear the preference and keep both entries")
	}
	if got := visitBoardWithReport(boardFiltersModel(store)).filter.text; got != "" {
		t.Fatalf("unpin restored %q", got)
	}
	press(m, "P")
	press(press(m, "d"), "n")
	if sf, ok := board.Default(); !ok || sf.Name != "work" {
		t.Fatal("cancelled delete lost the default")
	}
	press(press(m, "d"), "y")
	if entries := board.List(); len(entries) != 1 || entries[0].Name != "ready" {
		t.Fatalf("confirmed delete left %+v", entries)
	}
	if got := visitBoardWithReport(boardFiltersModel(store)).filter.text; got != "" {
		t.Fatalf("deleted default restored %q", got)
	}
}

func TestBoardIgnoresUnusableStartupDefaults(t *testing.T) {
	for _, tc := range []struct{ name, file string }{
		{"missing", `{"schema_version":1,"pins":{"board":"gone"}}`},
		{"invalid query", `{"schema_version":1,"filters":[{"name":"mine","board":true,"query":"bogus:"}],"pins":{"board":"mine"}}`},
		{"malformed pin", `{"schema_version":1,"pins":{"board":42}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json")}
			if err := os.WriteFile(store.Path, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			m := boardFiltersModel(store)
			b := visitBoardWithReport(m)
			if b.filter.text != "" || len(b.ids()) != 4 {
				t.Fatalf("unusable default affected Board: filter %q, rows %v", b.filter.text, b.ids())
			}
			press(typeLine(press(m, "/"), "id:2"), "enter")
			if got := strings.Join(b.ids(), " "); got != "t:2" {
				t.Fatalf("Board filter matched %q", got)
			}
		})
	}
}

func TestBoardStartupFilterKeepsPollSearchAndReplyTargetsConsistent(t *testing.T) {
	store := core.SavedFilters{Path: filepath.Join(t.TempDir(), "saved-filters.json")}
	board := core.SavedFilters{Path: store.Path, Board: true}
	if err := board.Save("work", "channel:work"); err != nil {
		t.Fatal(err)
	}
	if err := board.ToggleDefault("work"); err != nil {
		t.Fatal(err)
	}
	m := boardFiltersModel(store)
	b := visitBoardWithReport(m)
	press(m, "j")
	if b.selected != "k:6" {
		t.Fatalf("filtered navigation selected %q", b.selected)
	}
	fetches := b.fetches
	m.Update(boardTickMsg{gen: b.gen})
	if b.fetches != fetches+1 {
		t.Fatal("visible Board did not start a poll")
	}
	r := fixtureBoard()
	r.Tasks[1].Cut = true
	m.Update(boardMsg{report: r})
	if got := strings.Join(b.ids(), " "); got != "k:16 k:6" || b.selected != "k:6" || !b.cursorCut() {
		t.Fatalf("after poll: rows %q, selected %q, cut %t", got, b.selected, b.cursorCut())
	}
	press(m, "c")
	if b.draft.to != "6" {
		t.Fatalf("reply addressed to %q", b.draft.to)
	}
	typeLine(m, "I can review the fix")
	_, review := m.Update(bk("ctrl+s"))
	if review == nil || b.mode != bmCheck {
		t.Fatal("ctrl+s did not review the reply")
	}
	m.Update(review())
	if b.mode != bmConfirm || !strings.Contains(m.View(), "board reply 6") {
		t.Fatalf("reply review did not show its target:\n%s", m.View())
	}
	press(press(m, "esc"), "esc")

	for _, k := range ctrlK("deploys") {
		press(m, k)
	}
	m.View()
	press(m, "enter")
	if b.selected != "t:2" || b.filter.text != "" {
		t.Fatalf("search jump: selected %q, filter %q", b.selected, b.filter.text)
	}
	press(press(m, "2"), "1")
	if b.filter.text != "" {
		t.Fatalf("return restored a cleared filter: %q", b.filter.text)
	}
	press(typeLine(press(m, "/"), "watching"), "enter")
	press(press(m, "2"), "1")
	if got := strings.Join(b.ids(), " "); got != "t:15" {
		t.Fatalf("return changed the live reply filter: rows %q, filter %q", got, b.filter.text)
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
