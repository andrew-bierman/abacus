---
title: TUI Performance Architecture — Frame Pipeline, RenderCache, and abtop Rendering
type: architecture
date: 2026-12-31
status: active
---

# TUI Performance Architecture

Bubble Tea invokes `Model.View()` after every message — keystrokes, cursor
navigation, window resizes, periodic health ticks, and background data
refreshes. Frame cost must stay proportional to the visible viewport, not to
the dataset, and a frame that changes one row must not re-style every other row.

## Core invariants

1. **Frame cost scales with viewport height, not dataset size.** Only rows in
   the visible scroll window `[lo, hi)` are styled, truncated, and padded.
2. **Column geometry is measured cheaply.** `lazyRows.fit` stops scanning a
   column once it reaches its maximum width, and skips `lipgloss.Width` for
   cells whose byte length cannot beat the widest cell seen so far.
3. **Rendered output is strictly bounded in memory.** `RenderCache` enforces
   an entry cap and an optional byte budget with deterministic LRU eviction.
4. **No silent stale styling.** Width, data revision, and theme are all in
   the cache key, so a cached line always matches an uncached render at the
   same width, revision, and theme. The cursor row is never cached: its
   selected styling differs from the unselected form.
5. **Plain CLI/monitor reports flush once with minimal heap churn.**
   `internal/abtop` assembles reports in a pooled `[]byte` buffer and emits a
   single `io.Writer.Write`.

## Frame rendering pipeline

`Model.View` (`internal/tui/model.go`) renders the header, dispatches to the
active section, and fits the result to the terminal. Sections that draw lists
build a `lazyRows` (`internal/tui/lazyrows.go`) and call `draw(th, iw, dst,
lo, hi)` with the window from `windowSpan`. `draw` first calls `fit` to
measure column widths from raw cell text, then builds only the rows in
`[lo, hi)`. When the `lazyRows` carries a `RenderCache`, `cacheKey`, and
`revision`, unselected rows are looked up in the cache before `cells` is
called; misses are rendered and stored. The theme hash is computed once per
`draw` call, not once per row.

## Layer 1: viewport virtualization and cheap fitting

- `windowSpan(n, cursor, h, top)` (`internal/tui/layout.go`) computes the
  half-open slice `[lo, hi)` that fits in panel height `h`. Sections never
  allocate styled strings for off-screen rows.
- `lazyRows.fit` walks rows column-by-column with two fast paths: a ceiling
  early-exit once `widest >= most` (the column's maximum), and a byte-length
  lower-bound skip — display width is at most the UTF-8 byte length, so a
  cell with `len(s)+extra <= widest` cannot widen the column and never needs
  `lipgloss.Width(san(s))`.
- `cellWidth` (`internal/tui/columns.go`) scans printable ASCII bytes
  directly and falls back to `lipgloss.Width` only for non-ASCII or ANSI text.
- `shortHelp` (`internal/tui/model.go`) measures and drops hints without
  re-rendering rejected bindings on narrow terminals.

## Layer 2: bounded `RenderCache` (`internal/tui/render_cache.go`)

`RenderCache` memoizes rendered row text keyed by:

```go
type renderCacheKey struct {
    id       string // stable domain id, e.g. "t:<thread-id>" or "k:<task-id>"
    width    int   // inner display width in terminal cells
    revision  uint64 // bumped whenever a row's content can change
    theme     uint64 // ThemeHash(th)
    count     int   // rows the line was fitted against (fit measures every row)
}
```

- **Lookup.** A `map[renderCacheKey]*list.Element` plus a `container/list`
  MRU→LRU chain, guarded by a `sync.Mutex`. The map lookup is O(1) given the
  key; the key's theme hash is the one non-trivial part, so `draw` computes
  `ThemeHash` once per frame and uses the `getWithHash`/`setWithHash`
  variants. `Get`/`Set` compute the hash themselves for one-off callers.
- **Theme fingerprinting.** `ThemeHash` is a 64-bit FNV-1a digest over
  `plain`, `basic`, `ascii`, the renderer's color profile, and the rendered
  form of each exported style. Two themes with the same hash render
  identically; a style change hashes differently.
- **Bounds.** `NewRenderCache(maxEntries, maxBytes)`; the zero value lazily
  initializes with `defaultMaxRenderCacheEntries` (256) and no byte budget.
  `Set` evicts least recently used entries until both caps hold. A value
  larger than the byte budget on its own is not stored, and if it replaces an
  existing entry that entry is dropped rather than kept stale.
- **Invalidation.** `InvalidateItem(id)` drops every entry for an id at any
  width, revision, or theme; `InvalidateRevisionBefore(revision)` drops
  entries rendered at an older revision; `Clear` drops everything. Counters
  (`Stats`: hits, misses, evictions, entries, bytes) are cumulative and are
  not reset by `Clear`.
- **Wiring.** `boardSection` owns a `rowCache` and a `rev` counter bumped on
  every `boardMsg` (report arrival), on every `refilter` (a filter change
  replaces the visible row set, and `fit` measures every row in it, so a line
  fitted against the old set is wrong for the new one), and by `markSeen`
  when it actually changes a seen mark. `taskRows` passes the cache to
  `lazyRows` with stable `k:` keys. `threadRows` does not use the cache: its
  age cell is `ageText(activityAt(t))`, which depends on the wall clock, so
  a cached line would freeze the age between reports. Sections whose row text
  depends on wall-clock age (e.g. agents) likewise do not use the cache.

## Layer 3: `internal/abtop` report and text pipeline

- `NewSessionsReport` (`internal/abtop/sessions.go`) copies only the
  pointer-sized fields of the snapshot (`AwayNote`, `Delta`, `Health`) and
  pre-sizes the pane slices instead of copying the whole snapshot.
- `RenderSessionsText` (`internal/abtop/sessions_view.go`) appends into a
  pooled `[]byte` buffer sized by `sessionsTextCap` (an upper bound, so a
  large report does not regrow the buffer repeatedly), then writes once.
  No per-line `fmt.Fprintf` or intermediate strings.

## Benchmark regression guardrails

- `BenchmarkRenderCacheGetHit`, `BenchmarkRenderCacheSet`,
  `BenchmarkThemeHash` (`internal/tui/render_cache_test.go`) — a hit must
  stay close to a miss minus the render; if `ThemeHash` regresses, both
  grow together, which is why `draw` hashes once per frame.
- `BenchmarkFrame` (`internal/tui/view_perf_test.go`) and the
  `*_perf_test.go` files guard whole-frame cost. Run targeted benchmarks
  with `go test -run '^$' -bench . -benchtime 100x ./internal/tui/`; do not
  gate on absolute numbers across machines, only on relative regressions.
