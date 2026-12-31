package tui

import (
	"container/list"
	"hash/fnv"
	"sync"

	"github.com/charmbracelet/lipgloss"
)

// RenderCache memoizes rendered item text keyed by item ID, render width, data
// revision, and theme hash. It is a bounded, thread-safe LRU: the map lookup
// itself is O(1), and the least recently used entry is evicted when the entry
// cap or the optional byte budget is exceeded, so heap growth stays bounded
// no matter how many distinct widths or revisions are seen. The theme hash is
// the one non-trivial part of a key, so callers that look up many rows in one
// frame (lazyRows.draw) compute it once and use the *WithHash variants.
//
// The zero value is usable: it lazily initializes with defaultMaxRenderCacheEntries
// entries and no byte budget. Prefer NewRenderCache to set explicit caps.
type RenderCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int // 0 = no byte budget
	entries    map[renderCacheKey]*list.Element
	order      *list.List // front is most recently used; elements hold *renderCacheEntry
	bytes      int
	hits       uint64
	misses     uint64
	evictions  uint64
}

const defaultMaxRenderCacheEntries = 256

type renderCacheKey struct {
	id       string
	width    int
	revision uint64
	theme    uint64
	// count is the number of rows the line was fitted against: fit measures
	// every row, so the same row at the same width can need a different
	// line when the row set around it changes size.
	count int
}

type renderCacheEntry struct {
	key   renderCacheKey
	value string
}

// NewRenderCache returns a cache holding at most maxEntries entries and,
// when maxBytes > 0, at most maxBytes of rendered text. A non-positive
// maxEntries selects the default cap; a non-positive maxBytes disables the
// byte budget.
func NewRenderCache(maxEntries, maxBytes int) *RenderCache {
	c := &RenderCache{maxEntries: maxEntries, maxBytes: maxBytes}
	c.initLocked()
	return c
}

func (c *RenderCache) initLocked() {
	if c.entries == nil {
		c.entries = make(map[renderCacheKey]*list.Element)
	}
	if c.order == nil {
		c.order = list.New()
	}
	if c.maxEntries <= 0 {
		c.maxEntries = defaultMaxRenderCacheEntries
	}
	if c.maxBytes < 0 {
		c.maxBytes = 0
	}
}

// Get returns the cached text for the key, reporting whether it was present.
// A hit makes the entry most recently used.
func (c *RenderCache) Get(id string, width int, revision uint64, th Theme) (string, bool) {
	return c.getWithHash(id, width, revision, ThemeHash(th), 0)
}

// getWithHash is Get with the theme hash already computed, so a frame that
// looks up many rows pays ThemeHash once instead of once per row.
func (c *RenderCache) getWithHash(id string, width int, revision uint64, theme uint64, count int) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	key := renderCacheKey{id: id, width: width, revision: revision, theme: theme, count: count}
	if el, ok := c.entries[key]; ok {
		c.order.MoveToFront(el)
		c.hits++
		return el.Value.(*renderCacheEntry).value, true
	}
	c.misses++
	return "", false
}

// Set stores value under the key, replacing any existing entry for the same
// key, then evicts least recently used entries until both caps hold. A value
// larger than the byte budget on its own is not stored at all; if it replaces
// an existing entry, that entry is dropped rather than kept stale.
func (c *RenderCache) Set(id string, width int, revision uint64, th Theme, value string) {
	c.setWithHash(id, width, revision, ThemeHash(th), value, 0)
}

func (c *RenderCache) setWithHash(id string, width int, revision uint64, theme uint64, value string, count int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	key := renderCacheKey{id: id, width: width, revision: revision, theme: theme, count: count}
	if c.maxBytes > 0 && len(value) > c.maxBytes {
		if el, ok := c.entries[key]; ok {
			c.removeLocked(el)
		}
		return
	}
	if el, ok := c.entries[key]; ok {
		e := el.Value.(*renderCacheEntry)
		c.bytes += len(value) - len(e.value)
		e.value = value
		c.order.MoveToFront(el)
	} else {
		el := c.order.PushFront(&renderCacheEntry{key: key, value: value})
		c.entries[key] = el
		c.bytes += len(value)
	}
	c.evictLocked()
}

// InvalidateItem drops every entry for id, at any width, revision, or theme.
// It returns how many entries were removed.
func (c *RenderCache) InvalidateItem(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	removed := 0
	for key, el := range c.entries {
		if key.id == id {
			c.removeLocked(el)
			removed++
		}
	}
	return removed
}

// InvalidateRevisionBefore drops every entry rendered at a revision older
// than revision, so a data change invalidates all stale renders at once.
// It returns how many entries were removed.
func (c *RenderCache) InvalidateRevisionBefore(revision uint64) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	removed := 0
	for el := c.order.Back(); el != nil; {
		prev := el.Prev()
		if el.Value.(*renderCacheEntry).key.revision < revision {
			c.removeLocked(el)
			removed++
		}
		el = prev
	}
	return removed
}

// Clear drops every entry. Hit, miss, and eviction counters are cumulative
// and are not reset.
func (c *RenderCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	for el := c.order.Back(); el != nil; {
		prev := el.Prev()
		c.removeLocked(el)
		el = prev
	}
}

// Len reports the number of cached entries.
func (c *RenderCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	return len(c.entries)
}

// RenderCacheStats is a snapshot of cache counters.
type RenderCacheStats struct {
	Hits      uint64
	Misses    uint64
	Evictions uint64
	Entries   int
	Bytes     int
}

// Stats returns a snapshot of the cache's counters and current occupancy.
func (c *RenderCache) Stats() RenderCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	return RenderCacheStats{
		Hits: c.hits, Misses: c.misses, Evictions: c.evictions,
		Entries: len(c.entries), Bytes: c.bytes,
	}
}

func (c *RenderCache) removeLocked(el *list.Element) {
	e := el.Value.(*renderCacheEntry)
	delete(c.entries, e.key)
	c.bytes -= len(e.value)
	c.order.Remove(el)
}

func (c *RenderCache) evictLocked() {
	for el := c.order.Back(); el != nil && (len(c.entries) > c.maxEntries || (c.maxBytes > 0 && c.bytes > c.maxBytes)); {
		c.removeLocked(el)
		c.evictions++
		el = c.order.Back()
	}
}

// ThemeHash returns a deterministic hash of everything in a Theme that can
// change rendered output: the color profile, the plain/basic/ascii flags, and
// the rendered form of each exported style. Two themes with the same hash
// render identically; a theme whose styles differ hashes differently.
func ThemeHash(th Theme) uint64 {
	h := fnv.New64a()
	var b [1]byte
	writeBool := func(v bool) {
		if v {
			b[0] = 1
		} else {
			b[0] = 0
		}
		h.Write(b[:])
	}
	writeBool(th.plain)
	writeBool(th.basic)
	writeBool(th.ascii)
	if th.r != nil {
		_, _ = h.Write([]byte{byte(th.r.ColorProfile()), byte(th.r.ColorProfile() >> 8)})
	}
	for _, s := range []lipgloss.Style{th.Selected, th.Header, th.Title, th.Label, th.TabActive, th.TabIdle, th.TabDim, th.Divider, th.Border, th.BorderFocus} {
		_, _ = h.Write([]byte(s.Render("x")))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}
