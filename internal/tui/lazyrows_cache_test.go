package tui

import (
	"fmt"
	"strings"
	"testing"
)

// The cache key must include the row-set size: fit measures every row, so a
// line fitted against two rows is wrong for a one-row draw at the same width
// and revision. Row 1 is the wide one, so the one-row draw must be narrow.
func TestLazyRowsDrawCacheKeyIncludesRowSetSize(t *testing.T) {
	th := asciiTheme().WithASCII(true)
	tb := table{cols: []column{{min: 4, max: 20}}, gap: 2}
	cache := NewRenderCache(16, 0)
	raw := func(i, c int) (string, int) {
		if i == 1 {
			return "aaaaaaaaaaaaaaaaaaaa", 0 // 20 cells: widens the column
		}
		return "x", 0
	}
	cells := func(i int, selected bool) []string { return []string{fmt.Sprintf("row-%d", i)} }
	rows := lazyRows{tb: tb, cursor: -1, cache: cache, revision: 7,
		cacheKey: func(i int) string { return fmt.Sprintf("id-%d", i) },
		raw:      raw, cells: cells}

	both := make([]string, 2)
	rows.draw(th, 40, both, 0, 2)
	if !strings.Contains(both[0], "row-0") {
		t.Fatalf("two-row draw = %q", both[0])
	}
	one := make([]string, 1)
	rows.draw(th, 40, one, 0, 1)
	if one[0] != both[0] {
		// The one-row draw must be narrower than the two-row fit.
		if len(one[0]) >= len(both[0]) {
			t.Fatalf("one-row draw %q not narrower than two-row draw %q", one[0], both[0])
		}
	}
	// And it must match a draw with no cache at all.
	rows.cache = nil
	want := make([]string, 1)
	rows.draw(th, 40, want, 0, 1)
	if one[0] != want[0] {
		t.Fatalf("cached one-row draw %q, want uncached %q", one[0], want[0])
	}
}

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
