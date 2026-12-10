---
title: Client cache for the Mac app - a TanStack DB style layer? Measured gap, options, recommendation
type: research
date: 2026-12-09
execution: none
status: decided (no-go for now; smallest next step named)
---

# Client cache for the Mac app

Owner idea: "there is probably a Swift app or pattern for caching, TanStack DB style: normalized client collections, live queries, optimistic mutations, delta sync. Optional, like all our stuff, and config driven." This note says what we already have, measures the gap on 100 projects and 20,000 tasks, compares the options and recommends. Design only: no app or engine code changes. Library facts (license, last release, platform floor) are from the GitHub API and the libraries' `Package.swift` on 2026-12-09, and Context7 for GRDB.

## Verdict

**No-go on a client database or normalized store now.** The engine is already the cache: per-workspace snapshots in memory and on disk keyed by the tracker fingerprint, a `cached` first-paint read, `max_age_ms` reuse, `limit`/`offset` windows, `progress`, qualified ids and a change-notice stream. Measured, what a client store could still save is about 0.2 s on first paint and 0.04 to 0.12 s per view change, both far inside the budgets in `docs/scale.md` (1 s and 250 ms). The things that are slow (a cold read, a changed project, 20 s summaries, the 215 MB helper) are engine and bundle cost that no client layer touches. A local sort of all rows in Swift was not faster than asking the engine. Revisit on the triggers at the end; the first step then is an additive engine cursor, not a Swift database.

## 1. What we already have, and what a TanStack DB style layer adds

| TanStack DB idea | Where we stand today |
| --- | --- |
| Normalized collection keyed by id | The engine holds one snapshot per workspace (memory, and `state/workspace-cache/` on disk), all-projects ids are qualified `PROJECT:id`. The Mac app holds **pages of rows per window** (`TaskListReport`), not a normalized store. |
| Live queries / derived views | Query, sort, preset, tree, board and counts are computed **in the engine** on each request (20 to 70 ms of compute at 20k) and cached by `max_age_ms`. The client's "live query" is a request. One sort path exists, in Go. |
| Delta sync by cursor | `tasks.changed` notices carry `kind: "ids"` + `changed_ids`, and `tasks.since {fingerprint}` returns `delta` rows and `removed` ids, but both are **one tracker only** and the Mac app does not call `tasks.since`. In All workspaces a change makes the app refetch its page; the engine re-reads only the changed project. |
| Optimistic mutations with rollback | None, deliberately. Writes are plan then apply with an audit entry and an idempotency key; the app refreshes after a write. Derived state (blocked, ready, an epic's done count) is the engine's, so an optimistic row would need a second copy of that logic. |
| Stale-while-revalidate | Have it: `cached: true` then the real read, a failed refresh keeps the last good value (`Loader`), `same` stops a redraw when nothing changed. |
| Query dedupe | Have it: one read in flight per `Loader`, `refresh(joining:)` across windows, and the engine's `max_age_ms` reuse. |
| Offline / instant first paint from disk | Have it in the engine (disk snapshots, 0600 files in a 0700 folder, atomic, fingerprint and schema keyed). Window restoration is view state only (`Restoration`, no task text). |

So the layer would add exactly two things: **all rows resident in the client** (so sort, filter and search across projects need no round trip) and **client-side incremental updates and optimism**. Everything else is already there, one process away.

## 2. Measured baseline

Setup: this branch's engine built from `origin/main`, `abacus serve --stdio` driven by a small script over a synthetic tree of 100 real Beads trackers (200 tasks each = 20,000; about 1.3 KB of text per task: description, design, notes, acceptance, 0 to 2 comments; 3,000 of the 20,000 are closed so the default preset lists 17,700), isolated HOME, nothing read from any real tracker. Apple M2 Max, load average 65 to 75 on 12 cores while running (wall times pessimistic). `nice -n 10`. Single runs except where noted; the script, tree and outputs were scratch and are removed. Swift decode: a throwaway SwiftPM package that compiles `AbacusKit` alone (release) and decodes the engine's real replies.

| What | Result |
| --- | --- |
| Cold first read, 100 projects, first page of 500 | **29.3 s** (100 `bd export` runs under load; the same call again 0.06 s) |
| New engine process, disk snapshots kept: `cached` first page (500 rows) | **0.18 s**, 129 KB |
| Same, `cached` list of all 17,700 rows | 0.19 s, 4.6 MB |
| Same, real read (nothing changed): first page / all rows | 0.15 s / 0.12 s |
| Same process, view change with `max_age_ms`: page 1 / page 2 | 0.07 s / 0.05 s |
| All 13,700 `status:open` rows / all 17,700 rows / tree / board (`max_age_ms`) | 0.12 s / 0.13 s / 0.15 s (4.8 MB) / 0.10 s (3.2 MB) |
| One task changed in one project, then the first page | **0.57 s** (re-reads that project: `bd update` itself took 0.47 s); the next call 0.04 s |
| Engine start to `initialize` reply, warm | 0.01 s (0.75 s on the very first start) |
| Bytes | 260 B per row on the wire; 130 KB per page of 500 |
| Decode in Swift, release | **10 ms per 1,000 rows**: 5 ms for a page, 177 ms for 17,700 rows |
| Holding 17,700 decoded rows | about 31 MB resident |
| Sorting 17,700 rows by title in Swift with `localizedStandardCompare` | **141 ms idle-ish, 390 ms loaded** (release; the engine's natural-order sort of the same rows is part of its 20 to 70 ms) |
| Disk: the engine's snapshots for this tree | 27 MB in 100 files (folder 0700, files 0600) |

Not measured: the Mac app itself (the owner's rule is no GUI on the MacBook, and the Mac mini cannot click; `--perf-bench` is still unrun on a real window, so the 1 s and 250 ms budgets remain targets, not measurements), the engine's resident size, and a real fleet's text size.

**The honest gap.** Before the first rows of a reopened window the engine already answers from disk in 0.18 s, so a client disk copy could save at most that plus a few ms of decode, and it would hold task text in a second place. A view change costs 0.04 to 0.12 s of round trip; a client could make it a few ms only with precomputed sort keys, because the straightforward Swift sort measured 141 to 390 ms, slower than asking. The big numbers (29 s cold, 0.57 s for a changed project, 14 s `tasks.summary`) sit behind the tracker export.

## 3. Which pains it would fix

| Pain | Would a client store fix it? |
| --- | --- |
| 20k tasks in memory and on screen | Already addressed (slim snapshots, 500-row windows, native Table). A store that holds all rows would **raise** the Mac's memory (about 31 MB for the list rows, more for tree and board copies). |
| First paint | Gap about 0.2 s (see above). Not worth a second persistence layer. |
| Sort and filter instantly across projects | Only with all rows resident (4.6 MB, 177 ms to decode, once) **plus** a sort that matches the engine. The one sort path matters: the engine just gained natural text order and "missing type last" (#273); a Swift copy must reproduce it or table, kanban and search disagree. Parity tests against shared fixtures would be needed. |
| Paging | Already windowed by the engine; tiles because the order is deterministic. A store would replace "Show more" with scrolling over all rows; that is a UI choice, not a cache need. |
| Several windows on one store | The engine process, events and shared reports are already shared (`EngineStore`). A window holds its own page; a shared row store saves duplicate decode, about 5 ms per page. |
| Restoration | View state restores already; rows come back from the engine's disk copy in 0.18 s. |
| Not fixed by any client layer | Cold read cost (29 s), a changed project's re-read (0.57 s, the tracker export), `tasks.summary` (14 s), engine memory, the 215 MB helper (bundled Go tools, `2026-11-22-board-bundling-assessment.md`). |

## 4. Options

All libraries below are MIT or Apache-2.0, both compatible with GPL-3.0-or-later; each would need a `THIRD_PARTY_NOTICES.md` entry and `third_party/` license text, and a pinned revision in `Package.resolved` (see `2026-12-09-mac-libraries.md`).

| Option | License, maintenance, platform | Swift 6 and build impact | Code (our estimate) | Sorting and windows |
| --- | --- | --- | --- | --- |
| **A. Plain Swift: an actor owning `[QualifiedID: TaskRow]` plus an `@Observable` view, our own tiny query layer** | none; ours | no dependency, nothing in the build | +400 to 600 lines and tests; replaces the paging bookkeeping in `AppModel` (`taskPages`, `primed`, partial watch, about 100 lines) | A second sort implementation next to Go's: needs conformance fixtures. One path for table, kanban and search only if all three read the store. Windows share it via `EngineStore`. |
| B. GRDB (SQLite; ValueObservation; FTS5) | MIT, v7.12.1 (2026-11-30), pushed 2026-12-09, 13 open issues; macOS 10.15 floor; Swift tools 6.1 | Sendable-friendly `DatabasePool`; uses the system SQLite on Apple platforms (size and build time **not measured**) | +700 to 1,000 lines (schema, migrations, upsert, observation, tests) | SQL `ORDER BY` still differs from the engine's natural order (needs a custom collation, same parity problem); FTS5 gives real search, but search is an engine feature (`in:` queries) today. Two stores of truth (engine and DB). Task text on disk in the app's folder. |
| C. Point-Free SQLiteData (sharing-grdb) | MIT, 1.13.0 (2026-11-09), 37 open issues; macOS 13 floor; **Swift tools 6.4** | Macros: pulls swift-syntax, swift-sharing, swift-dependencies and more; needs a toolchain pin and a longer cold build; installed toolchain here is Swift 6.4.2 but our package says 6.0 and CI was not checked | +500 lines, plus the dependency tree | `@FetchAll` observation is neat; same sort parity and two-stores problem as B. Rejected earlier on cost (see the libraries note, item 9). |
| D. SwiftData or Core Data | Apple, no license issue; SwiftData macOS 14 floor (ours is 15) | `ModelContext` is not Sendable, bulk upsert of 20k rows and migrations are the known weak spots (not benchmarked here); stored in the app container | +600 lines | Predicates and sort descriptors cannot express our natural order without a transformable key; opaque store. Worst fit for a derived, rebuildable cache. |
| E. swift-sharing (`@Shared`) | MIT, 2.10.1 (2026-08-31); active | macro-free core but pulls swift-dependencies and friends | small | Shares state across windows, which `EngineStore` already does. No value. |
| F. swift-collections / IdentifiedArray | swift-collections Apache-2.0 1.7.7 (active); identified-collections MIT, last release 2025-01-30 | `OrderedDictionary` or a plain `[ID: Row]` plus `[ID]` does the same | about 0 | Container only. No measured hotspot (the libraries note, item 5). |
| **G. Engine side: a sync cursor, thin client** | ours (Go) | no Swift dependency; additive to the protocol | +200 to 300 lines Go, about 60 Swift; deletes nothing yet | The sort stays in Go: one path. `tasks.since` and the `changed_ids` notice already exist for one tracker; the new part is a cursor for `scope: "all"` that returns changed rows and removed qualified ids across projects, from the same per-workspace snapshots. |

Multi-window: every option except G needs the store to live in `EngineStore` to avoid N copies; G keeps windows thin by construction. Reproducibility and notarization: A and G add nothing to the bundle; B to E add a dependency (and for C macros) to the SwiftPM graph, one more thing for `check-reproducible` and notices to cover.

## 5. If it is ever built: optional and config driven

- **Setting.** A global setting `cache` with `off`, `memory` or `disk` (and `cache_max_mb`, default 256), engine-owned like the other settings (precedence flag > env > project > global > default, shown by `config show`, an environment override, a row in the generated table in `docs/config.md`). **Default `memory`**: the engine already keeps the disk tier (`ABACUS_SNAPSHOT_CACHE=0` turns it off), so a Mac-side disk tier would duplicate task text for a 0.2 s gain. `disk` would be a Mac-only opt-in; the default is chosen by the numbers above, not by symmetry with TanStack.
- **Zero cache degrades to today.** `off` means the app asks the engine for pages exactly as it does now; nothing depends on rows being resident. The protocol change is additive only (new optional params and a new method; a client that ignores them works as today, and an engine without them is detected from `initialize`'s `methods`).
- **Privacy.** A disk tier holds task text, so: one folder under the app's state folder (`~/.abacus/state/`), folder 0700 and files 0600, atomic writes, never in demo mode, no iCloud or Time Machine inclusion beyond what that folder already has. Add it to `docs/where-abacus-writes.md` (the all-workspaces cache section) and `docs/threat-model.md`. An `abacus doctor` row ("Task cache: mode, size, files") and a **Settings > Diagnostics** control ("Clear cached task data") that deletes the folder and shows the size. Note: today's engine cache has no doctor row and no clear control (only "delete the folder"); adding those is useful on its own.
- **Invalidation.** A file is valid only for the same `snapFileVersion`, the same tracker fingerprint and (for a client tier) the same engine build and the cursor it was written at; anything else is ignored and rewritten. A cursor the engine does not know means `full`, as `tasks.since` already says.
- **Corruption.** A file that does not parse, is too large, has the wrong version or key, or fails a checksum is deleted and treated as a miss; the app never shows an error for it, only reads again. The Doctor row counts discarded files.

## 6. Recommendation

- **Go / no-go: no-go** on options A to E now. The measured gap is small and the costs are real: a second sort implementation, a second copy of task text, and an app that can disagree with the engine.
- **Smallest useful first step (if the triggers below fire): G, an engine cursor for All workspaces.** One additive request, `tasks.since` accepting `scope: "all"` (token = the per-workspace fingerprints merged), returning changed rows and removed qualified ids. About 2 to 3 days in Go with tests and docs (`serve-protocol.md`, a schema), then about 1 day to make the Mac app apply it to its pages. Cheaper than any Swift store, and it keeps one sort path.
- **Before that, one measurement task (about half a day):** run `--perf-bench` on a real window on the Mac mini or a person's Mac with a 20k tree, and add a read-only `scripts/measure-serve.sh` so the numbers in section 2 are reproducible. It either confirms the budgets hold (then nothing else is needed) or names the real stall.
- **Revisit triggers.** (1) `--perf-bench` shows first rows over 1 s or a view change over 250 ms with engine data already in memory; (2) a feature that needs all rows client-side: cross-project instant search, offline browsing, or a view that must sort or filter more rows than a page; (3) a changed project's refresh (0.57 s here) becomes the main complaint, which G fixes first; (4) several windows each paying decode on large pages.
- **Risks.** Sort parity (A to E), data copies and a privacy surface (B to E, and any disk tier), toolchain and macro cost (C), churn on a part of `AppModel` that three PRs are touching.
- **Sequencing.** Nothing here changes code. Anything built later goes after the in-flight work: **#271** (Sparkle update deltas, not task deltas; it touches `apps/mac` packaging, so rebase after it), the sorts and toolbar work (#273 just landed the sort changes in `AppModel` and the engine; the toolbar work) and new-task/restore, whatever of these is still open. Land G first (engine only, no conflict), then any Mac change one PR at a time.

## Unverified

- The Mac app's own timings (no GUI was run), the engine's resident memory, binary size and build time of any candidate, GRDB's use of the system SQLite (from its documentation, not a build), and SwiftData's behavior at 20k rows.
- Single runs under a heavily loaded machine; the 29 s cold read in particular varies with load. Synthetic text sizes are an assumption about real fleets.
- Line counts are estimates, not prototypes.
