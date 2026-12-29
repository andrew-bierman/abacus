package tui

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/muesli/termenv"
)

func TestRenderCacheZeroValueAndDefaults(t *testing.T) {
	var c RenderCache
	if got := c.Cap(); got != DefaultRenderCacheCapacity {
		t.Fatalf("Cap() = %d, want %d", got, DefaultRenderCacheCapacity)
	}
	if got := c.MaxBytes(); got != DefaultRenderCacheMaxBytes {
		t.Fatalf("MaxBytes() = %d, want %d", got, DefaultRenderCacheMaxBytes)
	}
	if got := c.Stats().HitRate(); got != 0 {
		t.Fatalf("initial HitRate() = %v, want 0", got)
	}

	k := RenderCacheKey{ItemID: "task-1", Width: 80, Revision: 1, ThemeHash: ThemeHash(colorTheme())}
	if _, ok := c.Get(k); ok {
		t.Fatal("empty zero-value cache returned hit")
	}
	if !c.Set(k, "rendered line") {
		t.Fatal("Set returned false on zero-value cache")
	}
	got, ok := c.Get(k)
	if !ok || got != "rendered line" {
		t.Fatalf("Get() = (%q, %v), want (%q, true)", got, ok, "rendered line")
	}
	st := c.Stats()
	if st.Hits != 1 || st.Misses != 1 || st.Entries != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if st.Bytes != len(k.ItemID)+len("rendered line") {
		t.Fatalf("Bytes = %d, want %d", st.Bytes, len(k.ItemID)+len("rendered line"))
	}
	if st.HitRate() != 0.5 {
		t.Fatalf("HitRate() = %v, want 0.5", st.HitRate())
	}
}

func TestRenderCacheDisabledCapacity(t *testing.T) {
	for _, capVal := range []int{0, -10} {
		c := NewRenderCache(capVal)
		if c.Cap() != 0 {
			t.Fatalf("NewRenderCache(%d).Cap() = %d, want 0", capVal, c.Cap())
		}
		k := RenderCacheKey{ItemID: "a", Width: 40}
		if c.Set(k, "line") {
			t.Fatalf("disabled cache (%d) accepted Set", capVal)
		}
		if c.Len() != 0 || c.Bytes() != 0 {
			t.Fatalf("disabled cache has len=%d bytes=%d", c.Len(), c.Bytes())
		}
		calls := 0
		val, hit := c.GetOrRender(k, func() string {
			calls++
			return "fresh"
		})
		if hit || val != "fresh" || calls != 1 {
			t.Fatalf("GetOrRender = (%q, %v) calls=%d", val, hit, calls)
		}
	}
}

func TestRenderCacheDeterministicLRUOrderAndEviction(t *testing.T) {
	c := NewRenderCache(3)
	k1 := RenderCacheKey{ItemID: "1", Width: 80, Revision: 1}
	k2 := RenderCacheKey{ItemID: "2", Width: 80, Revision: 1}
	k3 := RenderCacheKey{ItemID: "3", Width: 80, Revision: 1}
	k4 := RenderCacheKey{ItemID: "4", Width: 80, Revision: 1}

	c.Set(k1, "one")
	c.Set(k2, "two")
	c.Set(k3, "three")
	if want := []RenderCacheKey{k3, k2, k1}; !slices.Equal(c.Keys(), want) {
		t.Fatalf("Keys() = %v, want %v", c.Keys(), want)
	}

	// Peek must NOT alter LRU order or stats.
	if v, ok := c.Peek(k1); !ok || v != "one" {
		t.Fatalf("Peek(k1) = (%q, %v)", v, ok)
	}
	if want := []RenderCacheKey{k3, k2, k1}; !slices.Equal(c.Keys(), want) {
		t.Fatalf("Peek altered LRU order: %v", c.Keys())
	}
	if st := c.Stats(); st.Hits != 0 || st.Misses != 0 {
		t.Fatalf("Peek mutated stats: %+v", st)
	}

	// Get promotes k1 to MRU; k2 becomes LRU.
	if v, ok := c.Get(k1); !ok || v != "one" {
		t.Fatalf("Get(k1) = (%q, %v)", v, ok)
	}
	if want := []RenderCacheKey{k1, k3, k2}; !slices.Equal(c.Keys(), want) {
		t.Fatalf("Keys() after Get(k1) = %v, want %v", c.Keys(), want)
	}

	// Updating k3 in place promotes it without changing Len or evicting.
	c.Set(k3, "THREE-UPDATED")
	if c.Len() != 3 {
		t.Fatalf("Len() after update = %d, want 3", c.Len())
	}
	if want := []RenderCacheKey{k3, k1, k2}; !slices.Equal(c.Keys(), want) {
		t.Fatalf("Keys() after update = %v, want %v", c.Keys(), want)
	}
	wantBytes := (len(k1.ItemID) + len("one")) + (len(k2.ItemID) + len("two")) + (len(k3.ItemID) + len("THREE-UPDATED"))
	if c.Bytes() != wantBytes {
		t.Fatalf("Bytes() = %d, want %d", c.Bytes(), wantBytes)
	}

	// Inserting k4 deterministically evicts k2 (the tail).
	c.Set(k4, "four")
	if _, ok := c.Peek(k2); ok {
		t.Fatal("expected k2 to be evicted")
	}
	if want := []RenderCacheKey{k4, k3, k1}; !slices.Equal(c.Keys(), want) {
		t.Fatalf("Keys() after eviction = %v, want %v", c.Keys(), want)
	}
	if st := c.Stats(); st.Evictions != 1 {
		t.Fatalf("Evictions = %d, want 1", st.Evictions)
	}
}

func TestRenderCacheByteBudgetAndOversized(t *testing.T) {
	c := NewRenderCacheWithConfig(RenderCacheConfig{MaxEntries: 10, MaxBytes: 24})
	k1 := RenderCacheKey{ItemID: "k1"} // 2 bytes
	k2 := RenderCacheKey{ItemID: "k2"}
	k3 := RenderCacheKey{ItemID: "k3"}

	// Each entry is 2 + 8 = 10 bytes; two fit (20 <= 24).
	if !c.Set(k1, "12345678") || !c.Set(k2, "abcdefgh") {
		t.Fatal("expected k1 and k2 to fit within 24 bytes")
	}
	if c.Bytes() != 20 || c.Len() != 2 {
		t.Fatalf("Len=%d Bytes=%d, want 2/20", c.Len(), c.Bytes())
	}

	// Inserting k3 (2 + 12 = 14 bytes) requires evicting k1 (20-10+14=24 <= 24).
	if !c.Set(k3, "0123456789ab") {
		t.Fatal("expected k3 to fit after evicting k1")
	}
	if _, ok := c.Peek(k1); ok {
		t.Fatal("expected k1 to be evicted for byte budget")
	}
	if c.Bytes() != 24 || c.Len() != 2 {
		t.Fatalf("Len=%d Bytes=%d, want 2/24", c.Len(), c.Bytes())
	}

	// Growing k3 in place to 2 + 20 = 22 bytes evicts k2 (22 <= 24).
	if !c.Set(k3, strings.Repeat("z", 20)) {
		t.Fatal("expected in-place growth of k3 to succeed")
	}
	if _, ok := c.Peek(k2); ok {
		t.Fatal("expected k2 to be evicted when k3 grew")
	}
	if c.Len() != 1 || c.Bytes() != 22 {
		t.Fatalf("Len=%d Bytes=%d, want 1/22", c.Len(), c.Bytes())
	}

	// Updating k3 with an oversized value (2 + 30 > 24) rejects it and drops stale k3.
	if c.Set(k3, strings.Repeat("x", 30)) {
		t.Fatal("expected oversized Set to return false")
	}
	if _, ok := c.Peek(k3); ok {
		t.Fatal("stale k3 should have been invalidated when oversized update failed")
	}
	if c.Len() != 0 || c.Bytes() != 0 {
		t.Fatalf("after oversized drop: Len=%d Bytes=%d", c.Len(), c.Bytes())
	}
	st := c.Stats()
	if st.Oversized != 1 || st.Invalidations != 1 || st.Evictions != 2 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestRenderCacheKeyDimensionsIsolation(t *testing.T) {
	c := NewRenderCache(16)
	thA := ThemeHash(colorTheme())
	thB := ThemeHash(asciiTheme())
	base := RenderCacheKey{ItemID: "t-1", Width: 80, Revision: 10, ThemeHash: thA, Selected: false}
	variants := []struct {
		name string
		key  RenderCacheKey
	}{
		{"base", base},
		{"different item", RenderCacheKey{ItemID: "t-2", Width: 80, Revision: 10, ThemeHash: thA, Selected: false}},
		{"different width", RenderCacheKey{ItemID: "t-1", Width: 100, Revision: 10, ThemeHash: thA, Selected: false}},
		{"different revision", RenderCacheKey{ItemID: "t-1", Width: 80, Revision: 11, ThemeHash: thA, Selected: false}},
		{"different theme", RenderCacheKey{ItemID: "t-1", Width: 80, Revision: 10, ThemeHash: thB, Selected: false}},
		{"selected", RenderCacheKey{ItemID: "t-1", Width: 80, Revision: 10, ThemeHash: thA, Selected: true}},
	}
	for _, v := range variants {
		c.Set(v.key, "val:"+v.name)
	}
	if c.Len() != len(variants) {
		t.Fatalf("Len() = %d, want %d", c.Len(), len(variants))
	}
	for _, v := range variants {
		got, ok := c.Get(v.key)
		if !ok || got != "val:"+v.name {
			t.Errorf("%s: Get() = (%q, %v), want %q", v.name, got, ok, "val:"+v.name)
		}
	}
}

func TestRenderCacheInvalidationHelpers(t *testing.T) {
	c := NewRenderCache(32)
	thDark := ThemeHash(NewTheme(rendererFor(termenv.TrueColor, true)))
	thLight := ThemeHash(NewTheme(rendererFor(termenv.TrueColor, false)))

	keys := []RenderCacheKey{
		{ItemID: "a", Width: 80, Revision: 1, ThemeHash: thDark, Selected: false},
		{ItemID: "a", Width: 80, Revision: 1, ThemeHash: thDark, Selected: true},
		{ItemID: "b", Width: 80, Revision: 2, ThemeHash: thDark, Selected: false},
		{ItemID: "c", Width: 120, Revision: 3, ThemeHash: thDark, Selected: false},
		{ItemID: "d", Width: 120, Revision: 4, ThemeHash: thLight, Selected: false},
	}
	for i, k := range keys {
		c.Set(k, fmt.Sprintf("line-%d", i))
	}

	if !c.Delete(keys[1]) || c.Delete(keys[1]) {
		t.Fatal("Delete should return true once then false")
	}
	if removed := c.InvalidateItem("a"); removed != 1 {
		t.Fatalf("InvalidateItem(a) = %d, want 1", removed)
	}
	if removed := c.RetainWidth(120); removed != 1 {
		t.Fatalf("RetainWidth(120) = %d, want 1 (item b at width 80)", removed)
	}
	if removed := c.RetainTheme(thLight); removed != 1 {
		t.Fatalf("RetainTheme(light) = %d, want 1 (item c in dark theme)", removed)
	}
	if removed := c.InvalidateBeforeRevision(5); removed != 1 {
		t.Fatalf("InvalidateBeforeRevision(5) = %d, want 1 (item d at rev 4)", removed)
	}
	if c.Len() != 0 || c.Bytes() != 0 {
		t.Fatalf("expected empty cache, got Len=%d Bytes=%d", c.Len(), c.Bytes())
	}

	c.Set(keys[0], "again")
	c.Clear()
	if c.Len() != 0 || c.Bytes() != 0 {
		t.Fatalf("Clear left Len=%d Bytes=%d", c.Len(), c.Bytes())
	}
	if c.Stats().Invalidations == 0 {
		t.Fatal("expected Clear to preserve/increment Invalidations")
	}
	c.ResetStats()
	if st := c.Stats(); st.Hits != 0 || st.Misses != 0 || st.Evictions != 0 || st.Invalidations != 0 || st.Oversized != 0 {
		t.Fatalf("ResetStats did not zero counters: %+v", st)
	}
}

func TestRenderCacheGetOrRenderAndReentrantCallback(t *testing.T) {
	c := NewRenderCache(8)
	parentKey := RenderCacheKey{ItemID: "parent", Width: 80, Revision: 1}
	childKey := RenderCacheKey{ItemID: "child", Width: 80, Revision: 1}

	// Nil callback returns miss cleanly without panicking.
	if val, hit := c.GetOrRender(parentKey, nil); hit || val != "" {
		t.Fatalf("nil callback = (%q, %v), want (\"\", false)", val, hit)
	}

	calls := 0
	val, hit := c.GetOrRender(parentKey, func() string {
		calls++
		// Re-entrant cache call must not deadlock.
		sub, _ := c.GetOrRender(childKey, func() string { return "sub-rendered" })
		return "parent:" + sub
	})
	if hit || val != "parent:sub-rendered" || calls != 1 {
		t.Fatalf("first GetOrRender = (%q, %v) calls=%d", val, hit, calls)
	}

	val2, hit2 := c.GetOrRender(parentKey, func() string {
		calls++
		return "should-not-run"
	})
	if !hit2 || val2 != "parent:sub-rendered" || calls != 1 {
		t.Fatalf("second GetOrRender = (%q, %v) calls=%d", val2, hit2, calls)
	}
}

func TestThemeHashDeterministicAndDistinguishesThemes(t *testing.T) {
	themes := []struct {
		name string
		th   Theme
	}{
		{"zero", Theme{}},
		{"truecolor-dark-unicode", NewTheme(rendererFor(termenv.TrueColor, true)).WithASCII(false)},
		{"truecolor-dark-ascii", NewTheme(rendererFor(termenv.TrueColor, true)).WithASCII(true)},
		{"truecolor-light-unicode", NewTheme(rendererFor(termenv.TrueColor, false)).WithASCII(false)},
		{"ansi256-dark-unicode", NewTheme(rendererFor(termenv.ANSI256, true)).WithASCII(false)},
		{"ansi16-dark-unicode", NewTheme(rendererFor(termenv.ANSI, true)).WithASCII(false)},
		{"ascii-dark-unicode", NewTheme(rendererFor(termenv.Ascii, true)).WithASCII(false)},
		{"ascii-dark-ascii", NewTheme(rendererFor(termenv.Ascii, true)).WithASCII(true)},
	}
	seen := make(map[uint64]string, len(themes))
	for _, tc := range themes {
		h1 := ThemeHash(tc.th)
		h2 := ThemeHash(tc.th)
		if h1 != h2 {
			t.Fatalf("%s: ThemeHash not deterministic (%d != %d)", tc.name, h1, h2)
		}
		if prev, dup := seen[h1]; dup {
			t.Errorf("ThemeHash collision between %q and %q (%x)", prev, tc.name, h1)
		}
		seen[h1] = tc.name
	}
	// Independently constructed equivalent themes must hash identically.
	a := NewTheme(rendererFor(termenv.TrueColor, true)).WithASCII(false)
	b := NewTheme(rendererFor(termenv.TrueColor, true)).WithASCII(false)
	if ThemeHash(a) != ThemeHash(b) {
		t.Fatal("equivalent themes produced different ThemeHash values")
	}
}

func TestRevisionAndWidthsHashDeterministicAndCollisionFree(t *testing.T) {
	if RevisionHash("ab", "c") == RevisionHash("a", "bc") {
		t.Fatal("RevisionHash collided on different part boundaries")
	}
	if RevisionHash("a", "") == RevisionHash("a") {
		t.Fatal("RevisionHash collided on part count")
	}
	if RevisionHash("task-1", "open", "P1") != RevisionHash("task-1", "open", "P1") {
		t.Fatal("RevisionHash is not deterministic")
	}
	if WidthsHash([]int{10, 20, 30}) == WidthsHash([]int{10, 21, 30}) {
		t.Fatal("WidthsHash failed to distinguish column width change")
	}
	if WidthsHash([]int{10, 20}) == WidthsHash([]int{10, 20, 0}) {
		t.Fatal("WidthsHash failed to distinguish column count")
	}
	if CombineRevision(1, 2) == CombineRevision(2, 1) {
		t.Fatal("CombineRevision should be order-sensitive")
	}
}

func TestRenderCacheConcurrency(t *testing.T) {
	c := NewRenderCacheWithConfig(RenderCacheConfig{MaxEntries: 64, MaxBytes: 8192})
	const workers = 8
	const iters = 250

	var wg sync.WaitGroup
	for g := 0; g < workers; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				k := RenderCacheKey{
					ItemID:    fmt.Sprintf("item-%d", (id*31+i)%96),
					Width:     80 + (i%3)*20,
					Revision:  uint64(i % 5),
					ThemeHash: uint64(id % 2),
					Selected:  i%4 == 0,
				}
				switch i % 6 {
				case 0:
					c.Set(k, fmt.Sprintf("rendered-%d-%d", id, i))
				case 1:
					_, _ = c.Get(k)
				case 2:
					_, _ = c.GetOrRender(k, func() string { return "computed-" + k.ItemID })
				case 3:
					_, _ = c.Peek(k)
				case 4:
					c.Delete(k)
				case 5:
					if i%25 == 0 {
						c.InvalidateItem(k.ItemID)
					} else {
						_ = c.Stats()
						_ = c.Keys()
					}
				}
			}
		}(g)
	}
	wg.Wait()

	st := c.Stats()
	if st.Entries > st.MaxEntries {
		t.Fatalf("Entries %d exceeded MaxEntries %d", st.Entries, st.MaxEntries)
	}
	if st.Bytes > st.MaxBytes {
		t.Fatalf("Bytes %d exceeded MaxBytes %d", st.Bytes, st.MaxBytes)
	}
	if got := len(c.Keys()); got != st.Entries {
		t.Fatalf("len(Keys()) = %d, want %d", got, st.Entries)
	}
}

// drawCached must always produce the exact same lines as lazyRows.draw across cursor moves,
// width changes, theme switches, row edits, off-screen width expansions, and empty item IDs.
func TestLazyRowsDrawCachedMatchesLazyRowsDraw(t *testing.T) {
	rnd := rand.New(rand.NewSource(42))
	words := []string{"", "a", "open", "in_progress", "日本語のタスク", "a rather long title that has to be cut", "tab\there", "e\u0301tat", "🚀 go"}
	tb := table{
		cols: []column{
			{min: 4, max: 9, prio: 0},
			{min: 3, prio: 1},
			{min: 6, max: 6, prio: 3},
			{min: 3, max: 12, prio: 2, right: true},
		},
		gap: 2,
	}
	cache := NewRenderCache(256)
	themes := []Theme{asciiTheme().WithASCII(true), colorTheme(), NewTheme(rendererFor(termenv.TrueColor, false))}

	for round := 0; round < 40; round++ {
		th := themes[round%len(themes)]
		n := 1 + rnd.Intn(14)
		text := make([][]string, n)
		for i := range text {
			text[i] = make([]string, len(tb.cols))
			for c := range tb.cols {
				text[i][c] = words[rnd.Intn(len(words))]
			}
		}
		cells := func(i int, selected bool) []string {
			out := []string{"● " + san(text[i][0])}
			for _, c := range text[i][1:] {
				out = append(out, san(c))
			}
			if !selected {
				out[3] = th.Text(KindWarn, out[3])
			}
			return out
		}
		idRev := func(i int) (string, uint64) {
			if i == n-1 && round%5 == 0 {
				return "", 0 // exercise empty-ID cache bypass
			}
			return fmt.Sprintf("r-%d-%d", round, i), RevisionHash(text[i]...)
		}
		rows := lazyRows{
			tb:     tb,
			cursor: rnd.Intn(n+2) - 1,
			cells:  cells,
			raw: func(i, c int) (string, int) {
				if c == 0 {
					return text[i][0], 2
				}
				return text[i][c], 0
			},
		}
		iw := 10 + rnd.Intn(60)
		lo, hi := rnd.Intn(n+2)-1, rnd.Intn(n+2)

		want := make([]string, n)
		rows.draw(th, iw, want, lo, hi)

		gotCold := make([]string, n)
		rows.drawCached(th, iw, gotCold, lo, hi, cache, idRev)
		if !slices.Equal(gotCold, want) {
			t.Fatalf("round %d cold mismatch:\n got %q\nwant %q", round, gotCold, want)
		}

		// Second identical draw must hit cache and match byte-for-byte.
		hitsBefore := cache.Stats().Hits
		gotWarm := make([]string, n)
		rows.drawCached(th, iw, gotWarm, lo, hi, cache, idRev)
		if !slices.Equal(gotWarm, want) {
			t.Fatalf("round %d warm mismatch:\n got %q\nwant %q", round, gotWarm, want)
		}
		clampedLo, clampedHi := max(lo, 0), min(hi, n)
		if clampedHi-clampedLo >= 2 && cache.Stats().Hits <= hitsBefore {
			t.Fatalf("round %d expected warm cache hits for span [%d,%d)", round, clampedLo, clampedHi)
		}

		// Mutate an off-screen/other row's first column width to verify layoutSalt invalidates cached alignments.
		text[0][0] = "wide-status-value"
		wantMut := make([]string, n)
		rows.draw(th, iw, wantMut, lo, hi)
		gotMut := make([]string, n)
		rows.drawCached(th, iw, gotMut, lo, hi, cache, idRev)
		if !slices.Equal(gotMut, wantMut) {
			t.Fatalf("round %d post-width-mutation mismatch:\n got %q\nwant %q", round, gotMut, wantMut)
		}
	}

	// Nil cache falls back cleanly to draw.
	dstNil := make([]string, 3)
	dstRef := make([]string, 3)
	simple := lazyRows{
		tb:    table{cols: []column{{min: 3, max: 10}}, gap: 1},
		raw:   func(row, col int) (string, int) { return "abc", 0 },
		cells: func(row int, selected bool) []string { return []string{"abc"} },
	}
	simple.draw(colorTheme(), 20, dstRef, 0, 3)
	simple.drawCached(colorTheme(), 20, dstNil, 0, 3, nil, nil)
	if !slices.Equal(dstNil, dstRef) {
		t.Fatalf("nil cache fallback mismatch: got %q want %q", dstNil, dstRef)
	}
}

func BenchmarkRenderCacheHit(b *testing.B) {
	c := NewRenderCache(1024)
	k := RenderCacheKey{ItemID: "t-42", Width: 120, Revision: 7, ThemeHash: ThemeHash(colorTheme())}
	c.Set(k, "  ● t-42  open  invented task title rendered in truecolor")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := c.Get(k); !ok {
			b.Fatal("unexpected miss")
		}
	}
}

func BenchmarkRenderCacheSetChurn(b *testing.B) {
	const capEntries = 256
	c := NewRenderCache(capEntries)
	keys := make([]RenderCacheKey, capEntries*2)
	for i := range keys {
		keys[i] = RenderCacheKey{ItemID: fmt.Sprintf("item-%d", i), Width: 120, Revision: 1, ThemeHash: 99}
	}
	const line = "  ● item  open  ordinary cached rendered row for churn benchmark"
	for i := 0; i < capEntries; i++ {
		c.Set(keys[i], line)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Set(keys[i%len(keys)], line)
	}
}

func BenchmarkThemeHash(b *testing.B) {
	th := colorTheme()
	b.ReportAllocs()
	b.ResetTimer()
	var sink uint64
	for i := 0; i < b.N; i++ {
		sink ^= ThemeHash(th)
	}
	if sink == 0 && b.N == -1 {
		b.Fatal("unreachable")
	}
}

func BenchmarkRevisionHash(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	var sink uint64
	for i := 0; i < b.N; i++ {
		sink ^= RevisionHash("t-1234", "in_progress", "P1", "agent-3", "implement bounded render cache")
	}
	if sink == 0 && b.N == -1 {
		b.Fatal("unreachable")
	}
}

func BenchmarkLazyRowsDrawCachedVsUncached(b *testing.B) {
	const totalRows = 500
	const viewHeight = 40
	th := colorTheme()
	tb := table{
		cols: []column{
			{min: 6, max: 10, prio: 0},
			{min: 8, max: 14, prio: 1},
			{min: 10, prio: 0},
			{min: 6, max: 10, prio: 2, right: true},
		},
		gap: 2,
	}
	ids := make([]string, totalRows)
	statuses := make([]string, totalRows)
	titles := make([]string, totalRows)
	ages := make([]string, totalRows)
	revs := make([]uint64, totalRows)
	for i := 0; i < totalRows; i++ {
		ids[i] = fmt.Sprintf("t-%04d", i)
		statuses[i] = "in_progress"
		titles[i] = fmt.Sprintf("invented task %d with a typical title length for layout", i)
		ages[i] = fmt.Sprintf("%dm", i%60)
		revs[i] = RevisionHash(ids[i], statuses[i], titles[i], ages[i])
	}
	rows := lazyRows{
		tb:     tb,
		cursor: 10,
		raw: func(i, c int) (string, int) {
			switch c {
			case 0:
				return ids[i], 2
			case 1:
				return statuses[i], 0
			case 2:
				return titles[i], 0
			default:
				return ages[i], 0
			}
		},
		cells: func(i int, selected bool) []string {
			id := "● " + ids[i]
			st, age := statuses[i], ages[i]
			if !selected {
				id = th.Text(KindAccent, "●") + " " + ids[i]
				st = th.Text(KindWarn, st)
				age = th.Text(KindMuted, age)
			}
			return []string{id, st, titles[i], age}
		},
	}
	idRev := func(i int) (string, uint64) { return ids[i], revs[i] }
	dst := make([]string, totalRows)

	b.Run("uncached", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rows.cursor = i % viewHeight
			rows.draw(th, 120, dst, 0, viewHeight)
		}
	})

	b.Run("cached", func(b *testing.B) {
		cache := NewRenderCache(256)
		rows.drawCached(th, 120, dst, 0, viewHeight, cache, idRev)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			rows.cursor = i % viewHeight
			rows.drawCached(th, 120, dst, 0, viewHeight, cache, idRev)
		}
	})
}
