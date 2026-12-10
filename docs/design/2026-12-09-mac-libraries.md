---
title: Mac app, third-party libraries - Evaluation
type: research
date: 2026-12-09
execution: apps/mac (Package.swift, project.yml); no code change
status: decided
---

# Mac app, third-party libraries

Owner request: "bring in libraries, a lot of this could be improved with better libs." Each pain from the
week is matched below to a library and to the plain SwiftUI/Foundation answer. The default is to add nothing that
does not delete real code or fix a recurring bug. Maintenance figures are from the GitHub API on 2026-12-09
(last push, open issues); they are signals, not audits. Line counts are from `apps/mac/Sources` at `origin/main`.

## Verdict

**Adopt nothing now.** Every pain on the list was our usage of SwiftUI, a macOS 27 bug, or engine/test design, not a
missing library. No candidate deletes more than a few dozen lines, and the two that fit best (swift-collections,
swift-async-algorithms) fix nothing we have a bug for. Phase 2 (one-library PRs) does not start.

Current dependencies: Sparkle 2.10.1 only (`Package.resolved` pins the revision). Swift Testing is already the
test framework (30 test files `import Testing`, none use XCTest). The notices pipeline
(`THIRD_PARTY_NOTICES.md`, `third_party/` copied by `apps/mac/scripts/package-native.sh`) and the SwiftPM pin
(exact revision in `Package.resolved`, bundled by `verify-native.sh`) are per-dependency work; each new package adds
its license text, a notices entry and, for macro packages, a longer cold build.

## Ranked table

Rank = value minus cost. "Deletes" is what we could remove today.

| # | Candidate | License | Maintenance | Pain it would address | Deletes | Verdict |
|---|-----------|---------|-------------|-----------------------|---------|---------|
| 1 | SwiftUI `SortDescriptor` / `KeyPathComparator` / `Table(sortOrder:)` (platform) | n/a | Apple | Table sorting | 0 (sorts are being rebuilt in the in-flight PR) | Right answer; no library |
| 2 | `@SceneStorage` / `@AppStorage` / `.defaultAppStorage` (platform) | n/a | Apple | Window restore, settings persistence | Our `UserDefaults` code in `AbacusMacApp` (2 keys, about 10 lines) | Right answer; no library |
| 3 | `Commands`, `CommandGroup`, `.keyboardShortcut`, `ToolbarSpacer`/`ToolbarItemGroup`, `Settings {}`, `SMAppService`, `.textSelection` (platform) | n/a | Apple | Menus, shortcuts, toolbar grouping, launch at login, selectable text | n/a | Right answer; the bugs were usage |
| 4 | swift-async-algorithms (Apache-2.0) | OK | active, 101 issues | Debounce for search, flaky async tests | about 15 lines of hand-rolled polling/sleep | Reject for now; revisit when a debounce is added |
| 5 | swift-collections (Apache-2.0) | OK | active, 87 issues | Ordered/deque containers for 20k tasks | 0 measured | Reject; no measured hotspot |
| 6 | swift-algorithms (Apache-2.0) | OK | active | chunking, no demand | 0 | Reject |
| 7 | swift-custom-dump (MIT) | OK | active, 7 issues | Readable test diffs | 0, nicer failure text only | Reject; defer to test-only if failure output hurts |
| 8 | swift-snapshot-testing (MIT) | OK | 227 open issues, last push 2026-10-21 | Visual regressions | We already own goldens (`Tests/AbacusUITests/Goldens`, `DesignTokenTests`) | Reject; duplicates existing goldens |
| 9 | swift-dependencies, swift-sharing, swift-case-paths, identified-collections (MIT) | OK | active, but swift-dependencies needs tools-version 6.4 and pulls swift-syntax (macros) | Test seams, shared state, flaky tests | We already inject `any AbacusAPI` and transports; no `@Shared` need | Reject; cost (macro build, toolchain pin) exceeds gain |
| 10 | sindresorhus/Defaults (MIT) | OK | last push 2026-06-23 | Settings persistence | none beyond item 2 | Reject; `@AppStorage` covers it |
| 11 | sindresorhus/KeyboardShortcuts (MIT) | OK | active | User-recordable global shortcuts | none; our shortcuts are static menu items | Reject; only if users ask to rebind or add global hotkeys |
| 12 | LaunchAtLogin-Modern (MIT) | OK | last push 2024-01 | Launch at login | none; `SMAppService.mainApp` is the same call | Reject; stale, wraps one API |
| 13 | sindresorhus/Settings (MIT) | OK | last push 2025-11 | Settings window | none; `Settings {}` scene exists | Reject |
| 14 | swiftui-introspect (MIT) | OK | active, 0 issues | Reaching AppKit under SwiftUI | none | Reject; fragile on every macOS release, and macOS 27 is the problem OS |
| 15 | swift-markdown-ui (MIT) | OK | last push 2025-12, 62 issues, in maintenance mode | Task descriptions | We render plain text (`Safe`, `Sanitize`); descriptions are not markdown today | Reject; `AttributedString(markdown:)` is built in if needed. Apple's swift-markdown (Apache-2.0) is the parser if we need more |
| 16 | swift-log (Apache-2.0) | OK | active | Logging | none; we use no logger | Reject; `os.Logger` is the platform answer |
| 17 | swift-argument-parser (Apache-2.0) | OK | active | CLI parsing | `LaunchOptions` hand parsing, under 30 lines | Reject; Go engine owns the CLI |
| 18 | Splash / syntax highlighters, Pow/Inferno, Fuse (Apache-2.0, last push 2026-05) | OK | Splash 404 (gone); Fuse quiet | decoration, fuzzy search | none; search is engine-side (`in:` queries) | Reject |

Not flagged: nothing evaluated is LGPL, MPL or GPL. Everything above is MIT or Apache-2.0 and passes the notices
policy once an entry is added.

## Pain by pain

| Pain | What actually fixed or fixes it | Library? |
|------|--------------------------------|----------|
| Sidebar `List` selection / `.tag` bug on macOS 27 | OS bug and our tag types; a workaround in `RootView` (`List(selection:)`, 356 lines) | No. Introspect would hook the same broken view. |
| Toolbar spacing and grouping | `ToolbarItemGroup` and `ToolbarSpacer` (macOS 26+; we target 15, so gate with `#available`). 14 `ToolbarItem` uses across `TasksView`, `WorkViews`, `DomainViews`, `RootView` | No. |
| Table sorting | `Table(sortOrder:)` with `KeyPathComparator`; `grep` shows no `sortOrder` on main yet, the in-flight sorts PR adds it | No. |
| Multi-window restoration | `WindowGroup(for: WindowSeed.self)` plus `@SceneStorage`; in-flight PR | No. |
| Copyable error text, text selection | `.textSelection(.enabled)` (used in `Components.swift`, `WriteSheets.swift`, `Updates.swift`) and `ErrorReport.swift` (19 lines) | No. |
| Menus, shortcuts, commands | `AbacusCommands` in `RootView` (about 30 `Button` + `.keyboardShortcut` lines, 32 hits) is already the native API | No. KeyboardShortcuts is for user-rebindable global keys. |
| Settings persistence | 2 `UserDefaults` keys (`binaryPath`, `demo`) in `AbacusMacApp.swift`; engine-owned settings go through `ConfigEdit` | No. Defaults would add a dependency for two keys. |
| ~20k tasks, lazy loading | Engine paging and `LazyVStack`/`Table`; a data-model problem, see `2026-12-09-lazy-task-text.md` | No. swift-collections has no measured win. |
| Relaunch crash (main-actor isolation) | Fixed in `Relauncher.swift` by a `@Sendable` completion (41 lines); a Swift 6 isolation rule, not a library gap | No. |
| Flaky async tests | 18 `Task.sleep`/poll sites in `Tests`; replace with awaiting the event (continuations, a test clock we already could inject) | No. swift-clocks/swift-dependencies would add 6 packages for this. |
| Sparkle update UX | Sparkle is already the library; `SparkleUpdater.swift` plus `Updates.swift` (300 lines) is UX glue. Deltas are PR #271 | No companion library exists that we would use. |
| 215 MB helper | The bundled Go engine and tool archive, not Swift code | Not a Swift library problem; see `docs/design/2026-11-22-board-bundling-assessment.md`. |

## Go side

Not evaluated in depth. The engine has its own stack and `docs/dependency-policy.md` already says to prefer the standard
library; nothing in this week's pains touches it. No candidate (faster JSON, fuzzy matcher) is proposed without a profile
showing the cost.

## Revisit when

- A debounced search or throttled refresh is written: take swift-async-algorithms for `debounce` (Apache-2.0, one
  product, no macros).
- Users ask to rebind shortcuts or want a global hotkey: KeyboardShortcuts.
- Task descriptions become markdown: `AttributedString(markdown:)` first, swift-markdown second.
- Profiling (`PerfBench.swift`) shows container cost at 20k rows: swift-collections.

## Sequencing and risk

Nothing here touches `apps/mac`, so there is no conflict with #271 (deltas), the sorts, toolbar, or new-task/restore PRs.
Any future adoption goes after those merge, one library per PR, with the pin in `Package.swift` and `project.yml`,
a `Package.resolved` revision, a `THIRD_PARTY_NOTICES.md` entry and `third_party/` license text, and green
`make check-mac-fixtures`, `swift test` and mac CI.

## Unverified

- Binary-size and build-time numbers are not measured (no package was built). The swift-syntax cost for Point-Free
  macro packages is from their `Package.swift`, not a timed build.
- macOS 26/27 and Swift 6 strict-concurrency cleanliness of each candidate was not tested; maintenance dates only.
- `ToolbarSpacer` availability (macOS 26) and the macOS 27 `List` selection bug behavior come from the owner's reports
  and Apple docs knowledge, not from a fresh run; the Mac mini was not used.
- Whether the Mac notices file is generated by a script or maintained by hand was not traced.
