package tui

import "sync"

const (
	// DefaultRenderCacheCapacity is the default entry ceiling for a zero-value RenderCache.
	DefaultRenderCacheCapacity = 2048
	// DefaultRenderCacheMaxBytes is the default payload byte ceiling (ItemID + rendered string)
	// for a zero-value RenderCache so large views cannot grow heap unboundedly.
	DefaultRenderCacheMaxBytes = 4 << 20 // 4 MiB

	renderCacheFNVOffset64 uint64 = 14695981039346656037
	renderCacheFNVPrime64  uint64 = 1099511628211
)

// RenderCacheKey uniquely identifies a cached rendered TUI line or block.
// All fields are comparable, so lookups incur zero key-formatting allocations.
type RenderCacheKey struct {
	ItemID    string // stable item identifier (e.g. task ID, thread ID, agent ID)
	Width     int    // target inner display width in terminal cells
	Revision  uint64 // monotonic item revision or content/layout hash
	ThemeHash uint64 // deterministic ThemeHash fingerprint for the active Theme
	Selected  bool   // whether the rendered line uses the Selected cursor style
}

// RenderCacheConfig bounds a RenderCache by entry count and optional payload byte budget.
type RenderCacheConfig struct {
	// MaxEntries caps the number of cached entries. Values <= 0 disable caching when
	// explicitly passed to NewRenderCache or NewRenderCacheWithConfig.
	MaxEntries int
	// MaxBytes optionally caps the total cached payload bytes (len(ItemID) + len(rendered)).
	// Values <= 0 disable the byte cap so only MaxEntries bounds the cache.
	MaxBytes int
}

// RenderCacheStats reports cumulative cache counters and current occupancy.
type RenderCacheStats struct {
	Hits          uint64
	Misses        uint64
	Evictions     uint64
	Invalidations uint64
	Oversized     uint64
	Entries       int
	Bytes         int
	MaxEntries    int
	MaxBytes      int
}

// HitRate returns Hits / (Hits + Misses), or 0 when no lookups have occurred.
func (s RenderCacheStats) HitRate() float64 {
	total := s.Hits + s.Misses
	if total == 0 {
		return 0
	}
	return float64(s.Hits) / float64(total)
}

type renderCacheEntry struct {
	key        RenderCacheKey
	val        string
	bytes      int
	prev, next *renderCacheEntry
}

// RenderCache is a bounded, thread-safe, deterministic LRU cache for rendered TUI rows
// and blocks. It uses an intrusive doubly-linked list with evicted-node reuse so steady-state
// hits and churn avoid per-operation list-element allocations.
//
// The zero value is ready to use with DefaultRenderCacheCapacity and DefaultRenderCacheMaxBytes.
type RenderCache struct {
	mu         sync.Mutex
	configured bool
	maxEntries int
	maxBytes   int
	entries    map[RenderCacheKey]*renderCacheEntry
	head, tail *renderCacheEntry // head is MRU, tail is LRU
	bytes      int
	stats      RenderCacheStats
}

// NewRenderCache creates a count-bounded RenderCache holding at most maxEntries items.
// Passing maxEntries <= 0 creates a disabled cache that never retains entries.
func NewRenderCache(maxEntries int) *RenderCache {
	return NewRenderCacheWithConfig(RenderCacheConfig{MaxEntries: maxEntries})
}

// NewRenderCacheWithConfig creates a RenderCache with explicit entry and byte limits.
func NewRenderCacheWithConfig(cfg RenderCacheConfig) *RenderCache {
	maxEntries := max(cfg.MaxEntries, 0)
	maxBytes := max(cfg.MaxBytes, 0)
	c := &RenderCache{
		configured: true,
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
	}
	if maxEntries > 0 {
		c.entries = make(map[RenderCacheKey]*renderCacheEntry, min(maxEntries, 256))
	}
	return c
}

func (c *RenderCache) ensureConfigLocked() {
	if !c.configured {
		c.configured = true
		c.maxEntries = DefaultRenderCacheCapacity
		c.maxBytes = DefaultRenderCacheMaxBytes
	}
}

// Get returns the cached rendered string for key and promotes it to most-recently-used.
func (c *RenderCache) Get(key RenderCacheKey) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.stats.Misses++
		return "", false
	}
	e, ok := c.entries[key]
	if !ok {
		c.stats.Misses++
		return "", false
	}
	c.moveToFrontLocked(e)
	c.stats.Hits++
	return e.val, true
}

// Peek returns the cached rendered string for key without changing LRU order or stats.
func (c *RenderCache) Peek(key RenderCacheKey) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return "", false
	}
	e, ok := c.entries[key]
	if !ok {
		return "", false
	}
	return e.val, true
}

// Set stores rendered under key, promoting it to MRU and deterministically evicting
// least-recently-used entries until the entry count and byte budget are satisfied.
// It returns true if the entry was stored, or false if the cache is disabled or the
// entry alone exceeds MaxBytes.
func (c *RenderCache) Set(key RenderCacheKey, rendered string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureConfigLocked()
	if c.maxEntries <= 0 {
		return false
	}
	entryBytes := len(key.ItemID) + len(rendered)
	if c.maxBytes > 0 && entryBytes > c.maxBytes {
		if existing, ok := c.entries[key]; ok {
			c.removeEntryLocked(existing)
			c.stats.Invalidations++
		}
		c.stats.Oversized++
		return false
	}
	if c.entries == nil {
		c.entries = make(map[RenderCacheKey]*renderCacheEntry, min(c.maxEntries, 256))
	}
	if existing, ok := c.entries[key]; ok {
		c.bytes += entryBytes - existing.bytes
		existing.val = rendered
		existing.bytes = entryBytes
		c.moveToFrontLocked(existing)
		for c.maxBytes > 0 && c.bytes > c.maxBytes && c.tail != nil && c.tail != existing {
			evicted := c.evictTailLocked()
			evicted.key = RenderCacheKey{}
			evicted.val = ""
		}
		return true
	}

	var recycled *renderCacheEntry
	for c.tail != nil && (len(c.entries) >= c.maxEntries || (c.maxBytes > 0 && c.bytes+entryBytes > c.maxBytes)) {
		evicted := c.evictTailLocked()
		if recycled == nil {
			recycled = evicted
		} else {
			evicted.key = RenderCacheKey{}
			evicted.val = ""
		}
	}

	e := recycled
	if e == nil {
		e = &renderCacheEntry{}
	}
	*e = renderCacheEntry{
		key:   key,
		val:   rendered,
		bytes: entryBytes,
	}
	c.pushFrontLocked(e)
	c.entries[key] = e
	c.bytes += entryBytes
	return true
}

// GetOrRender returns the cached string for key when present, or invokes render outside
// the cache lock, stores the result, and returns it. The boolean reports whether the
// call was served from cache.
func (c *RenderCache) GetOrRender(key RenderCacheKey, render func() string) (string, bool) {
	if v, ok := c.Get(key); ok {
		return v, true
	}
	if render == nil {
		return "", false
	}
	v := render()
	c.Set(key, v)
	return v, false
}

// Delete removes one exact key from the cache and reports whether it was present.
func (c *RenderCache) Delete(key RenderCacheKey) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return false
	}
	e, ok := c.entries[key]
	if !ok {
		return false
	}
	c.removeEntryLocked(e)
	e.key = RenderCacheKey{}
	e.val = ""
	c.stats.Invalidations++
	return true
}

// InvalidateItem removes all cached entries for itemID across widths, revisions, themes,
// and selection states, returning the number of removed entries.
func (c *RenderCache) InvalidateItem(itemID string) int {
	return c.removeWhere(func(k RenderCacheKey) bool { return k.ItemID == itemID })
}

// RetainWidth evicts every entry whose Width differs from keepWidth (e.g. on terminal resize)
// and returns the number of removed entries.
func (c *RenderCache) RetainWidth(keepWidth int) int {
	return c.removeWhere(func(k RenderCacheKey) bool { return k.Width != keepWidth })
}

// RetainTheme evicts every entry whose ThemeHash differs from keepThemeHash (e.g. after SetTheme)
// and returns the number of removed entries.
func (c *RenderCache) RetainTheme(keepThemeHash uint64) int {
	return c.removeWhere(func(k RenderCacheKey) bool { return k.ThemeHash != keepThemeHash })
}

// InvalidateBeforeRevision evicts every entry with Revision < minRevision and returns the
// number of removed entries.
func (c *RenderCache) InvalidateBeforeRevision(minRevision uint64) int {
	return c.removeWhere(func(k RenderCacheKey) bool { return k.Revision < minRevision })
}

func (c *RenderCache) removeWhere(match func(RenderCacheKey) bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for e := c.head; e != nil; {
		next := e.next
		if match(e.key) {
			c.removeEntryLocked(e)
			e.key = RenderCacheKey{}
			e.val = ""
			removed++
		}
		e = next
	}
	c.stats.Invalidations += uint64(removed)
	return removed
}

// Clear removes all entries while keeping cumulative stats counters intact.
func (c *RenderCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(c.entries)
	if n == 0 {
		return
	}
	clear(c.entries)
	c.head = nil
	c.tail = nil
	c.bytes = 0
	c.stats.Invalidations += uint64(n)
}

// ResetStats zeroes the cumulative Hits, Misses, Evictions, Invalidations, and Oversized counters.
func (c *RenderCache) ResetStats() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats = RenderCacheStats{}
}

// Len returns the number of cached entries.
func (c *RenderCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Bytes returns the total payload bytes currently held in the cache.
func (c *RenderCache) Bytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes
}

// Cap returns the configured entry capacity.
func (c *RenderCache) Cap() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureConfigLocked()
	return c.maxEntries
}

// MaxBytes returns the configured payload byte ceiling (0 means no byte cap).
func (c *RenderCache) MaxBytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureConfigLocked()
	return c.maxBytes
}

// Stats returns a consistent point-in-time snapshot of cache counters and occupancy.
func (c *RenderCache) Stats() RenderCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureConfigLocked()
	s := c.stats
	s.Entries = len(c.entries)
	s.Bytes = c.bytes
	s.MaxEntries = c.maxEntries
	s.MaxBytes = c.maxBytes
	return s
}

// Keys returns the cached keys in deterministic MRU-to-LRU order.
func (c *RenderCache) Keys() []RenderCacheKey {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) == 0 {
		return nil
	}
	out := make([]RenderCacheKey, 0, len(c.entries))
	for e := c.head; e != nil; e = e.next {
		out = append(out, e.key)
	}
	return out
}

func (c *RenderCache) pushFrontLocked(e *renderCacheEntry) {
	e.prev = nil
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	} else {
		c.tail = e
	}
	c.head = e
}

func (c *RenderCache) unlinkLocked(e *renderCacheEntry) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		c.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		c.tail = e.prev
	}
	e.prev = nil
	e.next = nil
}

func (c *RenderCache) moveToFrontLocked(e *renderCacheEntry) {
	if c.head == e {
		return
	}
	c.unlinkLocked(e)
	c.pushFrontLocked(e)
}

func (c *RenderCache) removeEntryLocked(e *renderCacheEntry) {
	c.unlinkLocked(e)
	delete(c.entries, e.key)
	c.bytes -= e.bytes
}

func (c *RenderCache) evictTailLocked() *renderCacheEntry {
	e := c.tail
	if e == nil {
		return nil
	}
	c.removeEntryLocked(e)
	c.stats.Evictions++
	return e
}

// ThemeHash computes a deterministic, allocation-free 64-bit fingerprint for th covering
// color profile, light/dark background, plain/16-color flags, and ASCII glyph mode.
func ThemeHash(th Theme) uint64 {
	h := renderCacheFNVOffset64
	var flags byte
	if th.plain {
		flags |= 1 << 0
	}
	if th.basic {
		flags |= 1 << 1
	}
	if th.ascii {
		flags |= 1 << 2
	}
	if th.r != nil {
		flags |= 1 << 3
	}
	h = fnvMixByte(h, flags)
	if th.r != nil {
		h = fnvMixUint64(h, uint64(th.r.ColorProfile()))
		var dark byte
		if th.r.HasDarkBackground() {
			dark = 1
		}
		h = fnvMixByte(h, dark)
	}
	return h
}

// RevisionHash computes a deterministic, allocation-free 64-bit FNV-1a digest over parts.
// Each part is length-delimited so different splits never collide (e.g. ["ab", "c"] != ["a", "bc"]).
func RevisionHash(parts ...string) uint64 {
	h := renderCacheFNVOffset64
	h = fnvMixUint64(h, uint64(len(parts)))
	for _, s := range parts {
		h = fnvMixUint64(h, uint64(len(s)))
		for i := 0; i < len(s); i++ {
			h = fnvMixByte(h, s[i])
		}
	}
	return h
}

// WidthsHash computes a deterministic, allocation-free 64-bit fingerprint of fitted column widths.
func WidthsHash(widths []int) uint64 {
	h := renderCacheFNVOffset64
	h = fnvMixUint64(h, uint64(len(widths)))
	for _, w := range widths {
		h = fnvMixUint64(h, uint64(w))
	}
	return h
}

// CombineRevision deterministically folds a layout or column-width salt into an item revision.
func CombineRevision(base, salt uint64) uint64 {
	h := renderCacheFNVOffset64
	h = fnvMixUint64(h, base)
	h = fnvMixUint64(h, salt)
	return h
}

func tableLayoutHash(tb table, widths []int) uint64 {
	h := renderCacheFNVOffset64
	h = fnvMixUint64(h, uint64(max(tb.gap, 0)))
	h = fnvMixUint64(h, uint64(len(widths)))
	for i, w := range widths {
		h = fnvMixUint64(h, uint64(w))
		var right byte
		if i < len(tb.cols) && tb.cols[i].right {
			right = 1
		}
		h = fnvMixByte(h, right)
	}
	return h
}

func fnvMixByte(h uint64, b byte) uint64 {
	h ^= uint64(b)
	return h * renderCacheFNVPrime64
}

func fnvMixUint64(h, v uint64) uint64 {
	for i := 0; i < 8; i++ {
		h = fnvMixByte(h, byte(v>>(8*i)))
	}
	return h
}

// drawCached fills dst[lo:hi] like lazyRows.draw, consulting cache for each visible row.
// idRev maps each row index to a stable item ID and content revision; rows returning an
// empty ID bypass caching so unkeyed items are never conflated. Fitted column widths,
// gap, and right-alignment flags are folded into the cache revision so width changes caused
// by off-screen rows invalidate stale lines automatically.
// If cache or idRev is nil, drawCached falls back directly to draw.
func (r lazyRows) drawCached(th Theme, iw int, dst []string, lo, hi int, cache *RenderCache, idRev func(row int) (id string, rev uint64)) {
	if cache == nil || idRev == nil {
		r.draw(th, iw, dst, lo, hi)
		return
	}
	lo, hi = max(lo, 0), min(hi, len(dst))
	if lo >= hi {
		return
	}
	widths := r.fit(max(iw-2, 1), len(dst))
	layoutSalt := tableLayoutHash(r.tb, widths)
	thHash := ThemeHash(th)
	for i := lo; i < hi; i++ {
		id, rev := idRev(i)
		selected := i == r.cursor
		if id == "" {
			if selected {
				dst[i] = th.Selected.Render(padTo(th.Trunc(th.GS("▸ ")+r.tb.rowT(th, widths, r.cells(i, true)), iw), iw))
			} else {
				dst[i] = "  " + r.tb.rowT(th, widths, r.cells(i, false))
			}
			continue
		}
		key := RenderCacheKey{
			ItemID:    id,
			Width:     iw,
			Revision:  CombineRevision(rev, layoutSalt),
			ThemeHash: thHash,
			Selected:  selected,
		}
		if line, ok := cache.Get(key); ok {
			dst[i] = line
			continue
		}
		var line string
		if selected {
			line = th.Selected.Render(padTo(th.Trunc(th.GS("▸ ")+r.tb.rowT(th, widths, r.cells(i, true)), iw), iw))
		} else {
			line = "  " + r.tb.rowT(th, widths, r.cells(i, false))
		}
		cache.Set(key, line)
		dst[i] = line
	}
}
