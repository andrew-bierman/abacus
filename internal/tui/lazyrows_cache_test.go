package tui

import (
	"fmt"
	"testing"
)

// draw with a cache must produce the same lines as draw without one, and a
// second draw at the same width/revision/theme must not rebuild the cells of
// unselected rows. The cursor row is always rebuilt (selected styling).
func TestLazyRowsDrawCachesUnselectedRows(t *testing.T) {
	th := asciiTheme().WithASCII(true)
	tb := table{cols: []column{{min: 4, max: 20}}, gap: 2}
	cache := NewRenderCache(16, 0)
	calls := 0
	cells := func(i int, selected bool) []string {
		calls++
		if selected {
			return []string{fmt.Sprintf("sel-%d", i)}
		}
		return []string{fmt.Sprintf("row-%d", i)}
	}
	raw := func(i, c int) (string, int) { return fmt.Sprintf("row-%d", i), 0 }
	rows := lazyRows{tb: tb, cursor: 1, cache: cache, revision: 7,
		cacheKey: func(i int) string { return fmt.Sprintf("id-%d", i) },
		raw:      raw, cells: cells}

	want := make([]string, 3)
	rows.draw(th, 40, want, 0, 3)
	if calls == 0 {
		t.Fatal("first draw built no cells")
	}
	firstCalls := calls

	got := make([]string, 3)
	rows.draw(th, 40, got, 0, 3)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row %d: cached draw %q, want %q", i, got[i], want[i])
		}
	}
	// Only the cursor row (1) is rebuilt; rows 0 and 2 come from the cache.
	if extra := calls - firstCalls; extra != 1 {
		t.Fatalf("second draw rebuilt %d rows, want 1 (cursor only)", extra)
	}
	if st := cache.Stats(); st.Hits != 2 || st.Misses != 2 {
		t.Fatalf("Stats = %+v, want 2 hits and 2 misses", st)
	}

	// A new revision must miss: the cached text belongs to the old data.
	rows.revision = 8
	rows.draw(th, 40, make([]string, 3), 0, 3)
	if calls-firstCalls-1 != 3 {
		t.Fatalf("revision bump rebuilt %d rows, want 3 (cursor + 2 unselected)", calls-firstCalls-1)
	}
}
