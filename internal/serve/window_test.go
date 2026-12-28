package serve_test

import (
	"context"
	"math"
	"sync/atomic"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func list(t *testing.T, c *client, p map[string]any) core.TaskListReport {
	t.Helper()
	var out core.TaskListReport
	c.call("tasks.list", p).into(t, &out)
	return out
}

// limit and offset window the rows; matched and total still count the whole list, and the windows tile it.
func TestTasksListWindowTilesTheList(t *testing.T) {
	c, _ := readyClient(t)
	all := list(t, c, map[string]any{"preset": "all"})
	if len(all.Rows) < 6 || all.Offset != 0 || all.Limit != 0 {
		t.Fatalf("whole list: %d rows, offset %d limit %d", len(all.Rows), all.Offset, all.Limit)
	}
	var got []string
	for off := 0; off < len(all.Rows)+3; off += 4 {
		w := list(t, c, map[string]any{"preset": "all", "limit": 4, "offset": off})
		if w.Matched != all.Matched || w.Total != all.Total || len(w.Rows) > 4 {
			t.Fatalf("window at %d: %+v", off, w)
		}
		got = append(got, rowIDs(w.Rows)...)
	}
	if want := rowIDs(all.Rows); len(got) != len(want) {
		t.Fatalf("windows hold %d rows, the list %d", len(got), len(want))
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("row %d: %s != %s", i, got[i], want[i])
			}
		}
	}
	if r := c.call("tasks.list", map[string]any{"limit": -1}); r.Error == nil {
		t.Fatal("a negative limit was accepted")
	}
}

// max_age_ms lets a view change reuse the last read; the default, and a write, read fresh.
func TestTasksListMaxAgeReusesTheLastRead(t *testing.T) {
	c, f := readyClient(t)
	var reads atomic.Int32
	f.tasks.mu.Lock()
	f.tasks.snapHook = func(context.Context) error { reads.Add(1); return nil }
	f.tasks.mu.Unlock()
	list(t, c, nil)
	base := reads.Load()
	list(t, c, nil)
	if reads.Load() != base+1 {
		t.Fatalf("a request with no max_age_ms must read fresh: %d -> %d", base, reads.Load())
	}
	before := reads.Load()
	for i := 0; i < 5; i++ {
		list(t, c, map[string]any{"max_age_ms": 60000, "query": "status:open", "sort": "title"})
	}
	if reads.Load() != before {
		t.Fatalf("a recent read was not reused: %d reads", reads.Load()-before)
	}
	if r := c.call("tasks.list", map[string]any{"max_age_ms": -5}); r.Error == nil {
		t.Fatal("a negative max_age_ms was accepted")
	}
}

// A max_age_ms too large to be a duration is the cap, not a wrapped-around age (which would be negative, so
// that the request asking for the oldest data read the tracker afresh every time).
func TestTasksListMaxAgeIsCappedNotWrapped(t *testing.T) {
	c, f := readyClient(t)
	var reads atomic.Int32
	f.tasks.mu.Lock()
	f.tasks.snapHook = func(context.Context) error { reads.Add(1); return nil }
	f.tasks.mu.Unlock()
	list(t, c, nil)
	before := reads.Load()
	// the first is the smallest value that wraps when multiplied into a duration
	for _, ms := range []int64{9223372036855, math.MaxInt64} {
		if r := c.call("tasks.list", map[string]any{"max_age_ms": ms, "query": "status:open", "sort": "title"}); r.Error != nil {
			t.Fatalf("max_age_ms %d: %v", ms, r.Error)
		}
		if reads.Load() != before {
			t.Fatalf("max_age_ms %d read the tracker again (%d reads) instead of reusing the last read", ms, reads.Load()-before)
		}
	}
}
