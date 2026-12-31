package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

// boardCacheSection is a board section sized wide enough for the side-by-side
// layout, with the clock pinned by golden_test.go's init.
func boardCacheSection(t *testing.T) *boardSection {
	t.Helper()
	s := newBoardSection(boardFake())
	s.active = true
	s.resize(tea.WindowSizeMsg{Width: 120, Height: 40})
	return s
}

func feedBoard(t *testing.T, s *boardSection, r core.BoardReport) {
	t.Helper()
	if _, cmd := s.Update(boardMsg{report: r}); cmd != nil {
		t.Fatal("boardMsg returned a command")
	}
}

// A filter change replaces the visible row set, and fit measures every row in
// it: a task line fitted against the unfiltered set must not be served for the
// filtered one. Without the refilter revision bump, the second draw hits the
// cache and keeps the wide claimant column of the first draw.
func TestBoardCacheFilterChangeRefitsRows(t *testing.T) {
	th := asciiTheme().WithASCII(true)
	s := boardCacheSection(t)
	report := core.BoardReport{Threads: nil, Tasks: []core.BoardTask{
		{ID: "1", Channel: "work", State: "ready", Claimant: "a-very-long-claimant-name", Text: "first"},
		{ID: "2", Channel: "work", State: "ready", Claimant: "x", Text: "second"},
	}}
	feedBoard(t, s, report)

	dst := make([]string, 2)
	s.taskRows(s.visibleReport().Tasks, -1).draw(th, 80, dst, 0, 2)
	if !strings.Contains(dst[0], "a-very-long") {
		t.Fatalf("first draw did not fit the long claimant: %q", dst[0])
	}

	q, err := query.Parse("id:2")
	if err != nil {
		t.Fatal(err)
	}
	s.setFilter("id:2", q)
	if got := s.ids(); len(got) != 1 || got[0] != "k:2" {
		t.Fatalf("filtered ids = %v, want [k:2]", got)
	}

	got := make([]string, 1)
	s.taskRows(s.visibleReport().Tasks, -1).draw(th, 80, got, 0, 1)

	// The same draw with no cache is what the filtered set must produce.
	s.rowCache = nil
	want := make([]string, 1)
	s.taskRows(s.visibleReport().Tasks, -1).draw(th, 80, want, 0, 1)
	if got[0] != want[0] {
		t.Fatalf("filtered draw %q, want uncached %q", got[0], want[0])
	}
	if strings.Contains(got[0], "a-very-long-claimant-name") {
		t.Fatalf("filtered draw still carries the unfiltered fit: %q", got[0])
	}
}

// markSeen changes the ● marker markCell reads, so it must invalidate cached
// lines when it actually changes a mark — and only then, or every frame
// would miss and the cache would never hit.
func TestBoardCacheMarkSeenClearsNewMarker(t *testing.T) {
	th := asciiTheme().WithASCII(true)
	s := boardCacheSection(t)
	ready := core.BoardReport{Tasks: []core.BoardTask{{ID: "1", Channel: "work", State: "ready", Text: "first"}}}
	feedBoard(t, s, ready) // baseline: nothing is new
	feedBoard(t, s, core.BoardReport{Tasks: []core.BoardTask{{ID: "1", Channel: "work", State: "claimed", Text: "first"}}})
	if !s.isNew("k:1") {
		t.Fatal("changed task is not marked new")
	}

	dst := make([]string, 1)
	s.taskRows(s.visibleReport().Tasks, -1).draw(th, 80, dst, 0, 1)
	if !strings.Contains(dst[0], "●") {
		t.Fatalf("cached draw lost the new marker: %q", dst[0])
	}

	s.cursor = 0
	s.markSeen()
	if s.isNew("k:1") {
		t.Fatal("markSeen did not mark the row seen")
	}
	rev := s.rev
	s.markSeen() // already seen: no change, no invalidation
	if s.rev != rev {
		t.Fatalf("markSeen on a seen row bumped rev %d -> %d", rev, s.rev)
	}

	got := make([]string, 1)
	s.taskRows(s.visibleReport().Tasks, -1).draw(th, 80, got, 0, 1)
	if strings.Contains(got[0], "●") {
		t.Fatalf("draw after markSeen still shows the new marker: %q", got[0])
	}
}

// Thread ages depend on the wall clock, so thread rows must not be cached:
// advancing the clock past a SearchAge bucket boundary must change the age
// cell on the next draw, not only after the next report.
func TestBoardThreadAgeFollowsClock(t *testing.T) {
	th := asciiTheme().WithASCII(true)
	s := boardCacheSection(t)
	at := goldenNow.Add(-59 * time.Minute).Format(time.RFC3339)
	report := core.BoardReport{Threads: []core.BoardThread{
		{Root: core.BoardMessage{ID: "1", Channel: "work", Author: "ada", At: at, Text: "hello"}},
	}}
	feedBoard(t, s, report)

	dst := make([]string, 1)
	s.threadRows(s.visibleReport().Threads).draw(th, 80, dst, 0, 1)
	if !strings.Contains(dst[0], "59m") {
		t.Fatalf("first draw age = %q, want 59m", dst[0])
	}

	old := nowFn
	defer func() { nowFn = old }()
	nowFn = func() time.Time { return goldenNow.Add(2 * time.Minute) }
	got := make([]string, 1)
	s.threadRows(s.visibleReport().Threads).draw(th, 80, got, 0, 1)
	if !strings.Contains(got[0], "1h") {
		t.Fatalf("draw after clock advance age = %q, want 1h", got[0])
	}
}
