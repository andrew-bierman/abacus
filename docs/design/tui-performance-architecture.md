---
title: TUI Performance Architecture — Viewport Virtualization, RenderCache, and abtop Rendering
type: architecture
date: 2026-12-29
status: active
---

# TUI Performance Architecture

Bubble Tea invokes `Model.View()` after every message — keystrokes, cursor navigation, window resizes, periodic health ticks, and background data refreshes. In large multi-workspace fleets (up to 20,000 tasks across 100+ projects, 5,000 board threads/tasks, and 3,000 agents; see [docs/scale.md](../scale.md)), an unvirtualized or uncached frame quickly degrades interactive responsiveness and creates GC pressure even while idle.

This document specifies Abacus's TUI frame rendering architecture, the bounded deterministic `RenderCache`, and the zero-allocation text rendering pipeline in `internal/abtop`.

## Core Invariants

1. **Frame cost scales with viewport height $O(H)$, not dataset size $O(N)$.** Only rows inside the visible scroll window `[lo, hi)` are styled, truncated, and padded.
2. **Column geometry is measured cheaply or memoized.** Column fitting never scans styled ANSI text when raw byte lengths suffice, and unchanged list snapshots reuse cached widths across cursor moves.
3. **Rendered output is strictly bounded in memory.** `RenderCache` enforces both entry count and payload byte ceilings with deterministic LRU eviction.
4. **No silent stale styling.** Width changes, theme profile/background/ASCII toggles, selection moves, and off-screen column-width expansions are encoded in the cache key so cached lines always match an uncached render byte-for-byte.
5. **Plain CLI/monitor reports flush once with minimal heap churn.** `internal/abtop` assembles reports in a pooled `[]byte` buffer and emits a single `io.Writer.Write`.

## Frame Rendering Pipeline

```mermaid
flowchart TD
    Msg["tea.Msg (Key, Resize, Tick, Snapshot)"] --> Update["Model.Update / Section.Update"]
    Update -->|"Resize"| RetainW["RenderCache.RetainWidth(iw)"]
    Update -->|"SetTheme"| RetainT["RenderCache.RetainTheme(ThemeHash)"]
    Update -->|"Snapshot / Mutation"| BumpRev["Bump Revision / InvalidateItem"]
    Update --> View["Model.View()"]
    View --> Header["headerLines(w) + Footer shortHelp(w)"]
    View --> Span["windowSpan(n, cursor, h, top) -> [lo, hi)"]
    Span --> Fit["table.fit / lazyRows.fit / tasksSection.layoutFor"]
    Fit --> Salt["tableLayoutHash(tb, widths)"]
    Salt --> Loop["For i in [lo, hi)"]
    Loop --> Key["RenderCacheKey{ItemID, Width, CombineRevision(rev, salt), ThemeHash, Selected}"]
    Key --> Lookup{"RenderCache.Get(key)"}
    Lookup -->|"Hit (0 alloc)"| Dst["dst[i] = cached line"]
    Lookup -->|"Miss"| Render["table.rowT + Theme.Selected / Trunc / padTo"]
    Render --> Store["RenderCache.Set(key, line) (bounded LRU)"]
    Store --> Dst
```

## Layer 1: Viewport Virtualization & Cheap Column Fitting

### Visible Window Clamping (`internal/tui/layout.go`)
- `windowSpan(n, cursor, h, top)` computes the half-open slice `[lo, hi)` that fits in panel height `h` (reserving one row for the `+N more` overflow marker when `n > h`).
- Sections never allocate styled strings for off-screen rows `[0, lo)` or `[hi, n)`.

### Early-Exit Lazy Row Fitting (`internal/tui/lazyrows.go`)
- Used by high-cardinality lists such as `boardSection.threadRows`, `boardSection.taskRows`, and `agentsSection.listLines`.
- `lazyRows.fit(w, n)` walks rows column-by-column with two fast paths:
  - **Ceiling early-exit**: stops scanning column `c` as soon as `widest >= most` (`max(cols[c].max, least)`).
  - **Byte-length lower-bound skip**: because display width in terminal cells is bounded above by UTF-8 byte length for ordinary text (and exact for ASCII), cells with `len(s)+extra <= widest` skip `lipgloss.Width(san(s))` entirely.
- Only rows in `[lo, hi)` invoke `r.cells(i, selected)` and `r.tb.rowT(th, widths, ...)`.

### Memoized List Layout (`internal/tui/tasks_list.go`)
- `tasksSection.layoutFor(iw)` caches the measured `widest` vector and optional `where` workspace column decision under `listLayoutKey`:
  - backing slice pointer (`&rows[0]`) and length (`len(rows)`)
  - tree mode flag, theme generation (`thGen`), outer width, inner width (`iw`), global scope flag, and workspace report pointer.
- Cursor movements (`j`/`k`), scroll wheel events, and idle ticks reuse `s.layout` in $O(1)$ without re-scanning 20,000 rows.
- `cellWidth(s)` (`internal/tui/columns.go`) scans printable ASCII bytes (`0x20..0x7E`) directly and falls back to `lipgloss.Width(s)` only when non-ASCII or ANSI escape sequences appear.

### Footer Short-Help Budgeting (`internal/tui/model.go`)
- `shortHelp` measures and drops hints without re-rendering rejected bindings on narrow terminals, verified by `TestShortHelpDoesNotRedrawForDroppedHints`.

## Layer 2: Bounded Deterministic `RenderCache` (`internal/tui/render_cache.go`)

While viewport virtualization prevents off-screen work, Bubble Tea still re-invokes `Model.View()` on every idle tick, focus shift, and single-row cursor step (where $H-2$ of the $H$ visible rows did not change at all). `RenderCache` eliminates redundant lipgloss styling, ANSI truncation, and padding across frames.

### Composite Cache Key
```go
type RenderCacheKey struct {
    ItemID    string // stable domain identifier (task ID, thread ID, agent ID)
    Width     int    // inner display width in terminal cells
    Revision  uint64 // monotonic revision or content/layout digest
    ThemeHash uint64 // deterministic ThemeHash(th)
    Selected  bool   // cursor selection state
}
```
- **Zero-allocation lookups**: Because `RenderCacheKey` is a comparable value struct, Go map lookups do not allocate or format string keys.
- **Deterministic theme fingerprinting (`ThemeHash`)**: Computes a 64-bit FNV-1a digest over `th.plain`, `th.basic`, `th.ascii`, renderer presence, `termenv.Profile` (`TrueColor`, `ANSI256`, `ANSI`, `Ascii`), and `HasDarkBackground()` with zero heap allocations.
- **Collision-free content & layout hashing**:
  - `RevisionHash(parts ...string)` length-delimits every field so `["ab", "c"]` and `["a", "bc"]` never collide.
  - `lazyRows.drawCached` folds fitted column widths, column right-alignment flags, and `table.gap` into `CombineRevision(rev, tableLayoutHash(r.tb, widths))`. If an off-screen row grows a column, every visible row automatically misses and re-renders at the new column geometry.
  - Rows with an empty `ItemID` bypass caching so unkeyed items can never alias one another.

### Data Structure & Memory Bounds
- **Intrusive doubly-linked list + hash map** guarded by `sync.Mutex` (no `container/list` boxing allocations).
- **Evicted-node recycling**: When `Set` evicts the LRU tail to admit a new key, the evicted `renderCacheEntry` struct is reused in place, yielding **0 struct allocations** during steady-state churn.
- **Dual bounds**:
  - `MaxEntries` (zero-value default: `DefaultRenderCacheCapacity = 2048`; explicit `<= 0` disables caching cleanly).
  - `MaxBytes` (zero-value default: `DefaultRenderCacheMaxBytes = 4 MiB`; counts `len(ItemID) + len(rendered)`). Entries individually larger than `MaxBytes` are counted under `Oversized`, never retained, and evict any prior value for the same key so stale data cannot linger.
- **Lock-free render callbacks**: `GetOrRender` executes `render()` outside `c.mu` so slow or re-entrant callbacks cannot deadlock or stall concurrent readers.
- **Deterministic traversal**: `Keys()` and predicate invalidations walk the intrusive MRU→LRU chain rather than Go's randomized map iteration order.

### Invalidation Playbook

| Event | Operation | Cost | Effect |
| --- | --- | --- | --- |
| Single item updated/toggled | `InvalidateItem(id)` | $O(E)$ list scan | Drops all widths/revisions/selection states for `id` |
| Terminal resize (`WindowSizeMsg`) | `RetainWidth(iw)` | $O(E)$ list scan | Immediately frees stale-width lines |
| Theme / `NO_COLOR` / ASCII change | `RetainTheme(ThemeHash(th))` | $O(E)$ list scan | Purges obsolete escape sequences / glyphs |
| Full snapshot generation bump | `InvalidateBeforeRevision(gen)` | $O(E)$ list scan | Evicts prior-generation rows while retaining current ones |
| Tab teardown / session reset | `Clear()` | $O(1)$ map clear | Drops all entries, preserves cumulative `Stats()` |

## Layer 3: `internal/abtop` Report & Text Pipeline

`internal/abtop` drives `abacus sessions` and standalone monitor output without importing Bubble Tea or Lip Gloss:

1. **Snapshot normalization & bucketing (`internal/abtop/sessions.go`)**:
   - Shallow-clones optional `AwayNote`, `Delta`, and `Health` structs prior to `snap.Normalize()` so caller-owned `*rex.TriageSnapshot` pointers are never mutated in place.
   - `partitionBuckets` pre-allocates each non-empty attention bucket (`NeedsYou`, `Working`, `Quiet`) using `snap.Counts` computed by `Normalize()`, avoiding power-of-2 growth reallocations while keeping empty buckets non-nil (`[]`, never JSON `null`).
   - Reuses `snap.Panes` directly after `Normalize()` (which already allocates a fresh slice) instead of duplicating the entire pane slice.
2. **Zero-allocation buffered text rendering (`internal/abtop/sessions_view.go`)**:
   - `RenderSessionsText` rents a `[]byte` buffer from `renderBufPool` (`sync.Pool`, capped at `64 KiB` on return so outlier reports do not pin heap memory).
   - Replaces per-line `fmt.Fprintf` / `fmt.Sprintf` / `strings.Join` calls with `strconv.AppendInt` and direct byte appends (`appendSessionsText`, `appendBucket`, `appendPaneHeadline`, `appendPaneDetail`, `appendDeltaLine`, `appendRepoTag`).
   - Emits the entire formatted report in a single `w.Write(buf)` call, eliminating per-line write syscalls on pipes and terminals.

## Performance Guardrails & Verification

### Allocation Ceilings (`internal/tui/view_perf_test.go`)
`TestLargeFramesDrawOnlyTheWindow` enforces stable allocation budgets (immune to noisy host CPU contention):

| Scenario | Dataset | Allocation Ceiling | Historical Unvirtualized Cost |
| --- | --- | --- | --- |
| `kanban20k` | 20,000 tasks | `20,000` allocs/frame | `449,000` allocs/frame |
| `board5k` | 5,000 threads + 5,000 tasks | `30,000` allocs/frame | `630,000` allocs/frame |
| `agents3k` | 3,000 agents | `60,000` allocs/frame | `351,000` allocs/frame |
| `graphWhole20k` | 20,000-node task graph | `10,000` allocs/frame | `17,700` allocs/frame |

### Running Targeted Benchmarks Locally
Always point `TMPDIR` at a disk-backed cache directory (never `/tmp`):

```sh
mkdir -p "$HOME/.cache/abacus/tmp"
TMPDIR="$HOME/.cache/abacus/tmp" nice -n 10 go test -p 3 -run='^$' \
  -bench='BenchmarkRenderCache|BenchmarkLazyRowsDrawCached|BenchmarkThemeHash' \
  -benchmem ./internal/tui

TMPDIR="$HOME/.cache/abacus/tmp" nice -n 10 go test -p 3 -run='^$' \
  -bench='BenchmarkRenderSessionsText|BenchmarkNewSessionsReport' \
  -benchmem ./internal/abtop
```

## Future Integration Notes

- Wiring `RenderCache` into `boardSection`, `agentsSection`, and `tasksSection` can proceed incrementally using `lazyRows.drawCached` (for `boardSection` and `agentsSection`) and keyed `GetOrRender` inside `tasksSection.listLines` once per-row content revision hashes are surfaced from `taskview.View`.
- `RenderCache.Stats()` can be exposed in `Settings > Diagnostics` alongside workspace cache telemetry to confirm >90% frame hit rates during idle ticks and cursor navigation.
