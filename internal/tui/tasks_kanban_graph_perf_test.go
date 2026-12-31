package tui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// allocBytesPerRun measures the stack-independent heap bytes allocated by one call.
func allocBytesPerRun(fn func()) int64 {
	r := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			fn()
		}
	})
	return r.AllocedBytesPerOp()
}

func TestKanbanLargeColumnWindowsWithoutAllocatingFullSlice(t *testing.T) {
	const n = 5000
	cards := make([]core.KanbanCard, n)
	for i := range cards {
		cards[i] = core.KanbanCard{
			ID:       fmt.Sprintf("ac-%05d", i),
			Title:    fmt.Sprintf("Card title number %d", i),
			Status:   "open",
			Priority: i % 5,
		}
	}
	col := core.KanbanColumn{Key: "open", Title: "Open", Count: n, P0P1: 1000, Cards: cards}
	s := newTasksSection(core.Providers{}, &config{audit: &memAudit{}})
	s.SetTheme(asciiTheme())
	s.kb.sel = cards[2500].ID
	s.kb.row = 2500

	got := s.columnBody(col, true, true, 40, 18)
	if len(got) != 18 {
		t.Fatalf("len(columnBody) = %d, want 18", len(got))
	}
	joined := strings.Join(got, "\n")
	if !strings.Contains(joined, "ac-02500") || !strings.Contains(joined, "more") {
		t.Fatalf("expected selected card ac-02500 and more marker in window:\n%s", joined)
	}

	// Drawing one window over 5,000 cards must allocate O(window), never O(N).
	allocs := testing.AllocsPerRun(10, func() {
		lines := s.columnBody(col, true, true, 40, 18)
		if len(lines) != 18 {
			t.Fatalf("unexpected rows %d", len(lines))
		}
	})
	if allocs > 600 {
		t.Errorf("columnBody(%d cards, 18 rows) allocated %.0f times, want <= 600", n, allocs)
	}
	bytes := allocBytesPerRun(func() { _ = s.columnBody(col, true, true, 40, 18) })
	if bytes > 64<<10 {
		t.Errorf("columnBody(%d cards, 18 rows) allocated %d bytes, want <= %d: it must not allocate O(N) rows", n, bytes, 64<<10)
	}
}

func TestKanbanCacheHitDoesNotAllocate(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	snap := core.TaskSnapshot{ReadAt: now, Issues: make([]core.TaskIssue, 1000)}
	for i := range snap.Issues {
		snap.Issues[i] = core.TaskIssue{
			ID:        fmt.Sprintf("ac-%04d", i),
			Title:     fmt.Sprintf("Task %d", i),
			Status:    "open",
			Priority:  i % 5,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
			CreatedAt: now.Add(-time.Duration(i) * time.Hour),
		}
	}
	s := newTasksSection(core.Providers{}, &config{audit: &memAudit{}})
	s.SetTheme(asciiTheme())
	s.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	s.Update(tasksMsg{report: fixtureTasks()})
	s.Update(taskSnapshotMsg{snap: snap})
	s.list.cur = viewKanban

	// Warm the board cache, then step through cards with j/k.
	_ = s.View()
	startID := s.kb.sel
	if startID == "" {
		t.Fatal("expected initial kanban selection")
	}
	for i := 0; i < 5; i++ {
		s.kanbanKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
	if s.kb.row != 5 || s.kb.sel == startID {
		t.Fatalf("after 5 j presses: row=%d sel=%q", s.kb.row, s.kb.sel)
	}
	// Ensure board cache hit does not allocate (replaces reflect.DeepEqual).
	cacheAllocs := testing.AllocsPerRun(50, func() {
		_ = s.ensureBoardCache()
	})
	if cacheAllocs != 0 {
		t.Errorf("ensureBoardCache() hit allocated %.0f times, want 0", cacheAllocs)
	}
}

func TestWholeGraphWindowReusesCachedIndicesAcrossCursorMoves(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	const n = 4000
	snap := core.TaskSnapshot{ReadAt: now, Issues: make([]core.TaskIssue, n)}
	for i := 0; i < n; i++ {
		var deps []core.TaskDep
		if i > 0 {
			deps = []core.TaskDep{{Type: "blocks", DependsOn: fmt.Sprintf("ac-%04d", i/2)}}
		}
		snap.Issues[i] = core.TaskIssue{
			ID:        fmt.Sprintf("ac-%04d", i),
			Title:     fmt.Sprintf("Node %d", i),
			Status:    "open",
			Priority:  i % 5,
			Deps:      deps,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
			CreatedAt: now.Add(-time.Duration(i) * time.Hour),
		}
	}
	s := newTasksSection(core.Providers{}, &config{audit: &memAudit{}})
	s.SetTheme(asciiTheme())
	s.Update(tea.WindowSizeMsg{Width: 120, Height: 28})
	s.Update(tasksMsg{report: fixtureTasks()})
	s.Update(taskSnapshotMsg{snap: snap})
	s.list.cur = viewGraph
	s.graph.whole = true

	first := s.View()
	if !strings.Contains(first, "layer 0") {
		t.Fatalf("expected whole graph layers in view:\n%s", first)
	}
	cachedSeq := s.graph.seqBoxes
	if len(cachedSeq) == 0 || len(s.graph.wholeMeta) == 0 {
		t.Fatalf("expected populated graph cache: seq=%d layers=%d", len(cachedSeq), len(s.graph.wholeMeta))
	}

	// Cursor movement reuses cached seq/wholeMeta and renders the new selection cleanly.
	s.graphKeys(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	second := s.View()
	if &s.graph.seqBoxes[0] != &cachedSeq[0] {
		t.Fatal("cursor move rebuilt cached graph seq")
	}
	if second == first {
		t.Fatal("expected view to change after moving whole-graph cursor down")
	}

	// Windowed whole-graph draw allocates O(window), never O(N).
	gv := s.graphModel()
	allocs := testing.AllocsPerRun(10, func() {
		vis := s.wholeWindowLines(gv, 80, 20)
		if len(vis) != 20 {
			t.Fatalf("got %d rows, want 20", len(vis))
		}
	})
	if allocs > 800 {
		t.Errorf("wholeWindowLines(%d nodes, 20 rows) allocated %.0f times, want <= 800", n, allocs)
	}
	bytes := allocBytesPerRun(func() { _ = s.wholeWindowLines(gv, 80, 20) })
	if bytes > 64<<10 {
		t.Errorf("wholeWindowLines(%d nodes, 20 rows) allocated %d bytes, want <= %d: it must not allocate O(N) lines", n, bytes, 64<<10)
	}
}

func TestGraphCanvasASCIIRuneSwitchMatchesThemeG(t *testing.T) {
	th := asciiTheme().WithASCII(true)
	if !th.ascii {
		t.Fatal("test theme must have ASCII rendering enabled")
	}
	boxRunes := []rune{' ', '─', '━', '│', '┃', '║', '═', '┌', '┐', '└', '┘', '├', '┤', '┬', '┴', '┼', '┏', '┓', '┗', '┛', '┳', '┻', '╔', '╗', '╚', '╝', '╤', '╧'}
	var b strings.Builder
	for _, r := range boxRunes {
		b.Reset()
		writeCanvasRune(&b, th, r)
		want := th.G(string(r))
		if b.String() != want {
			t.Errorf("writeCanvasRune(%q) = %q, want %q", r, b.String(), want)
		}
	}
}

func TestGraphKeysIgnoreStaleCacheWhenDependenciesAreUnknown(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	snap := core.TaskSnapshot{ReadAt: now, Issues: []core.TaskIssue{
		{ID: "ac-0001", Title: "Focus", Status: "open", UpdatedAt: now, CreatedAt: now},
		{ID: "ac-0002", Title: "Blocker", Status: "open", UpdatedAt: now, CreatedAt: now,
			Deps: []core.TaskDep{{Type: "blocks", DependsOn: "ac-0001"}}},
	}}
	s := newTasksSection(core.Providers{}, &config{audit: &memAudit{}})
	s.SetTheme(asciiTheme())
	s.Update(tea.WindowSizeMsg{Width: 120, Height: 28})
	s.Update(tasksMsg{report: fixtureTasks()})
	s.Update(taskSnapshotMsg{snap: snap})
	s.list.cur = viewGraph
	_ = s.View() // populate the graph and its selection cache
	before := s.graph.sel
	if before == "" {
		t.Fatal("expected a selected graph node before losing dependency data")
	}
	s.list.depsUnknown = true
	s.graphKeys(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	if s.graph.sel != before {
		t.Fatalf("a graph without dependency data moved the selection from %q to %q", before, s.graph.sel)
	}
}

// A windowed draw must be what cutting the full draw (rows 0) would give, at every scroll position.
func TestWindowedDrawsMatchCuttingTheFullDraw(t *testing.T) {
	s := newTasksSection(core.Providers{}, &config{audit: &memAudit{}})
	s.SetTheme(asciiTheme())

	col := core.KanbanColumn{Key: "open", Title: "Open", Count: 5, P0P1: 2}
	for i := 0; i < 5; i++ {
		col.Cards = append(col.Cards, core.KanbanCard{ID: fmt.Sprintf("ac-%d", i), Title: "Card", Status: "open", Priority: i})
	}
	for sel, card := range col.Cards {
		for rows := 1; rows <= 18; rows++ {
			for top := 0; top <= 16; top++ {
				for _, active := range []bool{true, false} {
					s.kb.sel, s.kb.row, s.kb.top = card.ID, sel, 0
					full := slices.Clone(s.columnBody(col, true, active, 30, 0))
					want, wantTop := clipLines(s.th, full, rows), top
					if active {
						cursor := 1 + 3*sel + 1 // the summary line, then three rows a card
						want = windowLines(s.th, full, cursor, rows, &wantTop)
					}
					s.kb.top = top
					got := s.columnBody(col, true, active, 30, rows)
					if !slices.Equal(got, want) || (active && s.kb.top != wantTop) {
						t.Fatalf("column sel=%d rows=%d top=%d active=%v:\ngot  %q (top %d)\nwant %q (top %d)", sel, rows, top, active, got, s.kb.top, want, wantTop)
					}
				}
			}
		}
	}

	gv := core.GraphView{Mode: core.GraphWhole, Layers: []core.GraphLayer{
		{Layer: 0, Nodes: []string{"a", "b"}, More: 3},
		{Layer: 1, Nodes: []string{"c", "d", "e"}},
	}}
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		gv.Nodes = append(gv.Nodes, core.GraphNode{ID: id, Title: "Node", Status: "open", InCycle: id == "d"})
	}
	s.graph.gv = gv
	s.graph.rebuildGraphCache()
	for _, n := range gv.Nodes {
		for room := 1; room <= 10; room++ {
			for top := 0; top <= 9; top++ {
				s.graph.sel, s.graph.top = n.ID, 0
				full := s.wholeWindowLines(gv, 40, 0)
				wantTop := top
				want := windowLines(s.th, full, s.graph.wholeLineOf[n.ID], room, &wantTop)
				s.graph.top = top
				if got := s.wholeWindowLines(gv, 40, room); !slices.Equal(got, want) || s.graph.top != wantTop {
					t.Fatalf("graph sel=%s room=%d top=%d:\ngot  %q\nwant %q", n.ID, room, top, got, want)
				}
			}
		}
	}
}

// boardOptsEqual lists fields by hand, so a new one must be added there before this count is raised.
func TestBoardCacheKeyKnowsEveryQueryField(t *testing.T) {
	for _, c := range []struct {
		v      any
		fields int
	}{{taskview.BoardOptions{}, 3}, {query.Query{}, 2}, {query.Word{}, 2}, {query.Pred{}, 5}} {
		if typ := reflect.TypeOf(c.v); typ.NumField() != c.fields {
			t.Errorf("%s has %d fields, boardOptsEqual compares %d", typ, typ.NumField(), c.fields)
		}
	}
}
