package tui

import (
	"fmt"
	"sync"
	"testing"

	"github.com/muesli/termenv"
)

func TestRenderCacheZeroValueAndRoundTrip(t *testing.T) {
	var c RenderCache
	th := NewTheme(rendererFor(termenv.TrueColor, true))
	if _, ok := c.Get("a", 80, 1, th); ok {
		t.Fatal("empty cache reported a hit")
	}
	c.Set("a", 80, 1, th, "hello")
	if got, ok := c.Get("a", 80, 1, th); !ok || got != "hello" {
		t.Fatalf("Get = %q, %v; want hello, true", got, ok)
	}
	if st := c.Stats(); st.Hits != 1 || st.Misses != 1 || st.Entries != 1 || st.Bytes != 5 {
		t.Fatalf("Stats = %+v, want 1 hit, 1 miss, 1 entry, 5 bytes", st)
	}
}

func TestRenderCacheKeyDistinguishesWidthRevisionThemeAndID(t *testing.T) {
	c := NewRenderCache(16, 0)
	plain := NewTheme(rendererFor(termenv.Ascii, true))
	color := NewTheme(rendererFor(termenv.TrueColor, true))
	c.Set("a", 80, 1, plain, "plain-80")
	for name, get := range map[string]func() (string, bool){
		"width":    func() (string, bool) { return c.Get("a", 81, 1, plain) },
		"revision": func() (string, bool) { return c.Get("a", 80, 2, plain) },
		"theme":    func() (string, bool) { return c.Get("a", 80, 1, color) },
		"id":       func() (string, bool) { return c.Get("b", 80, 1, plain) },
	} {
		if got, ok := get(); ok {
			t.Errorf("%s: unexpected hit %q", name, got)
		}
	}
	if got, ok := c.Get("a", 80, 1, plain); !ok || got != "plain-80" {
		t.Fatalf("exact key = %q, %v; want plain-80, true", got, ok)
	}
}

func TestRenderCacheLRUEvictionOrder(t *testing.T) {
	c := NewRenderCache(2, 0)
	th := Theme{}
	c.Set("a", 80, 1, th, "a")
	c.Set("b", 80, 1, th, "b")
	if _, ok := c.Get("a", 80, 1, th); !ok { // a is now most recently used
		t.Fatal("a should hit")
	}
	c.Set("c", 80, 1, th, "c") // must evict b, not a
	if _, ok := c.Get("b", 80, 1, th); ok {
		t.Fatal("b should have been evicted")
	}
	for _, id := range []string{"a", "c"} {
		if _, ok := c.Get(id, 80, 1, th); !ok {
			t.Fatalf("%s should still be cached", id)
		}
	}
	if st := c.Stats(); st.Evictions != 1 || st.Entries != 2 {
		t.Fatalf("Stats = %+v, want 1 eviction and 2 entries", st)
	}
}

func TestRenderCacheByteBudgetEvictsAndSkipsOversized(t *testing.T) {
	c := NewRenderCache(16, 10)
	th := Theme{}
	c.Set("a", 80, 1, th, "12345")
	c.Set("b", 80, 1, th, "12345") // 10 bytes total, fits
	c.Set("c", 80, 1, th, "x")     // 11 bytes: evict LRU (a)
	if _, ok := c.Get("a", 80, 1, th); ok {
		t.Fatal("a should have been evicted by byte budget")
	}
	if _, ok := c.Get("b", 80, 1, th); !ok {
		t.Fatal("b should still be cached")
	}
	c.Set("big", 80, 1, th, "01234567890") // 11 bytes > budget: not stored
	if _, ok := c.Get("big", 80, 1, th); ok {
		t.Fatal("oversized entry should not be stored")
	}
	if st := c.Stats(); st.Bytes > 10 {
		t.Fatalf("Bytes = %d, want <= 10", st.Bytes)
	}
}

func TestRenderCacheUpdateExistingKey(t *testing.T) {
	c := NewRenderCache(2, 0)
	th := Theme{}
	c.Set("a", 80, 1, th, "one")
	c.Set("a", 80, 1, th, "two-two")
	if got, ok := c.Get("a", 80, 1, th); !ok || got != "two-two" {
		t.Fatalf("Get = %q, %v; want two-two, true", got, ok)
	}
	if st := c.Stats(); st.Entries != 1 || st.Evictions != 0 || st.Bytes != 7 {
		t.Fatalf("Stats = %+v, want 1 entry, 0 evictions, 7 bytes", st)
	}
}

func TestRenderCacheInvalidateItemAndRevision(t *testing.T) {
	c := NewRenderCache(16, 0)
	th := Theme{}
	c.Set("a", 80, 1, th, "a1")
	c.Set("a", 81, 2, th, "a2")
	c.Set("b", 80, 1, th, "b1")
	c.Set("b", 80, 3, th, "b3")
	if n := c.InvalidateRevisionBefore(3); n != 3 {
		t.Fatalf("InvalidateRevisionBefore(3) removed %d, want 3", n)
	}
	if _, ok := c.Get("b", 80, 3, th); !ok {
		t.Fatal("revision 3 entry should survive InvalidateRevisionBefore(3)")
	}
	if n := c.InvalidateItem("b"); n != 1 {
		t.Fatalf("InvalidateItem(b) removed %d, want 1", n)
	}
	if c.Len() != 0 {
		t.Fatalf("Len = %d, want 0", c.Len())
	}
}

func TestRenderCacheOversizedUpdateDropsStaleEntry(t *testing.T) {
	c := NewRenderCache(16, 10)
	th := Theme{}
	c.Set("a", 80, 1, th, "short")
	c.Set("a", 80, 1, th, "01234567890") // 11 bytes > budget: must not keep "short"
	if got, ok := c.Get("a", 80, 1, th); ok {
		t.Fatalf("Get = %q, true; want miss after oversized update", got)
	}
	if st := c.Stats(); st.Entries != 0 || st.Bytes != 0 {
		t.Fatalf("Stats = %+v, want empty cache", st)
	}
}

func TestRenderCacheClearKeepsCounters(t *testing.T) {
	c := NewRenderCache(4, 0)
	th := Theme{}
	c.Set("a", 80, 1, th, "a")
	c.Get("a", 80, 1, th)
	c.Clear()
	if c.Len() != 0 {
		t.Fatalf("Len = %d after Clear, want 0", c.Len())
	}
	if st := c.Stats(); st.Hits != 1 || st.Entries != 0 || st.Bytes != 0 {
		t.Fatalf("Stats = %+v, want cumulative hit kept, empty cache", st)
	}
}

func TestRenderCacheConcurrentAccess(t *testing.T) {
	c := NewRenderCache(32, 0)
	th := NewTheme(rendererFor(termenv.TrueColor, true))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				id := fmt.Sprintf("item-%d", (g+i)%16)
				c.Set(id, 80, uint64(i), th, "v")
				c.Get(id, 80, uint64(i), th)
				c.InvalidateRevisionBefore(uint64(i / 2))
			}
		}(g)
	}
	wg.Wait()
	if c.Len() > 32 {
		t.Fatalf("Len = %d exceeds cap 32", c.Len())
	}
}

func TestThemeHashDeterministicAndSensitive(t *testing.T) {
	plain := NewTheme(rendererFor(termenv.Ascii, true))
	plainAgain := NewTheme(rendererFor(termenv.Ascii, true))
	color := NewTheme(rendererFor(termenv.TrueColor, true))
	if ThemeHash(plain) != ThemeHash(plainAgain) {
		t.Fatal("identical themes hashed differently")
	}
	if ThemeHash(plain) == ThemeHash(color) {
		t.Fatal("Ascii and TrueColor themes hashed the same")
	}
	if ThemeHash(plain) == ThemeHash(plain.WithASCII(true)) {
		t.Fatal("ascii flag did not affect hash")
	}
	if ThemeHash(Theme{}) == ThemeHash(plain) {
		t.Fatal("zero theme hashed the same as a built theme")
	}
}

func BenchmarkRenderCacheGetHit(b *testing.B) {
	c := NewRenderCache(256, 0)
	th := NewTheme(rendererFor(termenv.TrueColor, true))
	c.Set("a", 80, 1, th, "cached")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Get("a", 80, 1, th)
	}
}

func BenchmarkRenderCacheSet(b *testing.B) {
	c := NewRenderCache(256, 0)
	th := NewTheme(rendererFor(termenv.TrueColor, true))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Set(fmt.Sprintf("item-%d", i%512), 80, uint64(i), th, "value")
	}
}

func BenchmarkThemeHash(b *testing.B) {
	th := NewTheme(rendererFor(termenv.TrueColor, true))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ThemeHash(th)
	}
}
