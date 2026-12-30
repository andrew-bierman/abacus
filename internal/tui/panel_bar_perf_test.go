package tui

import (
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestPanelBlankRowReuseAndStaticDashes(t *testing.T) {
	th := asciiTheme()
	body := make([]string, 40)
	body[0] = "header"
	body[1] = "item"

	out := panel(th, "Detail", body, 80, 42, false)
	if len(out) != 42 {
		t.Fatalf("len(out) = %d, want 42", len(out))
	}
	if out[3] != "│"+strings.Repeat(" ", 78)+"│" {
		t.Fatalf("unexpected blank row: %q", out[3])
	}
	for i := 4; i < 41; i++ {
		if out[i] != out[3] {
			t.Fatalf("row %d differs from row 3: %q vs %q", i, out[i], out[3])
		}
	}

	// ASCII theme and wide widths > panelStaticCap still render exact frame widths.
	thASCII := asciiTheme()
	thASCII.ascii = true
	wide := panel(thASCII, "Wide", []string{"ok", ""}, 300, 4, true)
	if len(wide) != 4 || len(wide[0]) != 300 || len(wide[3]) != 300 {
		t.Fatalf("wide ASCII panel wrong dimensions: len=%d top=%d bot=%d", len(wide), len(wide[0]), len(wide[3]))
	}
}

func TestStackBarLowAllocFastPath(t *testing.T) {
	// Static glyph runs must allocate zero times for all task-bar glyphs.
	if allocs := testing.AllocsPerRun(50, func() {
		_ = repeatBarGlyph("▒", 16)
		_ = repeatBarGlyph("█", 12)
		_ = repeatBarGlyph("▓", 8)
		_ = repeatBarGlyph("░", 4)
		_ = repeatBarGlyph("·", 2)
	}); allocs != 0 {
		t.Fatalf("repeatBarGlyph allocated %.0f times, want 0", allocs)
	}

	th := asciiTheme()
	segs := taskBarSegments(core.TaskCounts{Total: 100, Open: 40, InProgress: 20, Blocked: 15, Deferred: 10, Closed: 15})
	allocs := testing.AllocsPerRun(50, func() {
		_ = th.stackBar(40, segs)
	})
	if allocs > 35 {
		t.Fatalf("stackBar(40, 5 segs) allocated %.0f times, want <= 35", allocs)
	}
}

func TestPadRowsNoCopyWhenSufficient(t *testing.T) {
	lines := []string{"a", "b", "c"}
	got := padRows(lines, 3)
	if &got[0] != &lines[0] {
		t.Fatal("padRows copied slice when len(lines) >= n")
	}
	padded := padRows(lines, 5)
	if len(padded) != 5 || padded[3] != "" || padded[4] != "" {
		t.Fatalf("unexpected padded slice: %q", padded)
	}
}

func TestJSONLinesCachesWidthAndMatchesStreaming(t *testing.T) {
	th := asciiTheme()
	rep := map[string]any{
		"id":    "ac-1",
		"title": "Long JSON payload line that wraps cleanly at narrow widths",
		"items": []string{"alpha", "beta", "gamma"},
	}
	fn := jsonLines(th, rep)
	first := fn(40)
	if len(first) == 0 {
		t.Fatal("expected formatted JSON lines")
	}
	second := fn(40)
	if &second[0] != &first[0] {
		t.Fatal("jsonLines rebuilt lines for unchanged width")
	}
	allocs := testing.AllocsPerRun(20, func() {
		_ = fn(40)
	})
	if allocs != 0 {
		t.Fatalf("cached jsonLines(40) allocated %.0f times, want 0", allocs)
	}
	wider := fn(80)
	if len(wider) == 0 || &wider[0] == &first[0] {
		t.Fatal("expected width change to re-wrap JSON lines")
	}
}
