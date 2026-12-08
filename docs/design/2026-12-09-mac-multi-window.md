---
title: Mac app, more than one window - Design
type: plan
date: 2026-12-09
execution: apps/mac (AbacusMacApp, AppModel, a new EngineStore, RootView, AbacusCommands)
status: design; implementation follows once the sidebar-click and lazy-loading PRs have merged
---

# Mac app, more than one window

Owner request: "abacus should support multiple windows". File > New Window opens another independent window, with its own
section, selection, filters and inspector, while there is still one engine process and one set of caches.

## Where it stands

- The scene is `WindowGroup`, but `AbacusMacApp` holds **one** `@State model: AppModel` and hands it to every window.
  A second window would show the same section and selection as the first (they mirror each other), and each window's
  `SceneStorage` writes into that one model, so the last one wins. Nothing offers New Window today: `CommandGroup(replacing: .newItem)`
  removes the system item, and Command-N is taken by New Task.
- `AppModel` mixes two kinds of state. **Per view:** `selection`, `searchText`, `globalQuery`, `preset`, `sort`, `tasksMode`,
  `projectFilter`, `allWorkspaces`, `kanbanGroup`, `graphDepth`, `selectedTaskIDs`, `marks`, `historyTaskID`, `inspectorShown`,
  `write` (the sheet), and the loaders that depend on them (`tasks`, `tree`, `detail`, `kanban`, `graph`, `history`, `search`).
  **Per app:** `settings`, `api`, `runEngine`, `mode`, `connection`, `engineNote`, `welcomeDismissed`, health (`doctor`,
  `lastHealthRead`), and the report loaders that take no query (`board`, `leases`, `queues`, `agents`, `setup`, `config`,
  `suggestions`, `projects`, `insights`).
- A settings change (binary path, demo) builds a whole new `AppModel` and stops the old one. Every window would lose its view state.
- `api.events` is a single-consumer `AsyncStream`. Two models cannot both read it.
- The menu commands already read `@FocusedValue(\.appModel)`, so they follow the focused window. The update indicator
  (`UpdateModel`) is already app-wide (one `SparkleUpdater`).

## Decision: one `EngineStore` per app, one `AppModel` per window

```
AbacusMacApp
  EngineStore            (one; @MainActor @Observable)   settings, api, runEngine, mode, connection, engineNote,
                                                         welcomeDismissed, shared loaders, health, generation, event fan-out
  UpdateModel            (one; already)
  WindowGroup(for: WindowSeed.self)
    RootView -> AppModel(store:)   (one per window)      selection, filters, selection ids, marks, inspector, write,
                                                         query-scoped loaders, its own live-change coalescing
```

- **`EngineStore`** is the old app-wide half of `AppModel`, moved, not rewritten. It is the only reader of `api.events`.
  It republishes each event to its windows through `subscribe() -> AsyncStream<ServeEvent>` (one continuation per window,
  removed when the window's stream ends). It runs the 30 second poll in the fallback mode and the health read once, not once per window.
  Shared loaders keep the one-read-in-flight rule, so two windows asking for the Board share one read.
- **`AppModel`** keeps its name, its view state and the query-scoped loaders, and gains `init(store:)`. Its `handle`, debounce and
  `apply(live:)` stay per window, because "what is visible" is a window's question: a window on Kanban refetches the board, a window on
  Leases refetches leases. Shared topics (`workspace.changed`, `agents.changed`) refresh the shared loader once in the store;
  windows only read the loader. `AppModel.api` is the store's `api`, so a write from any window goes to the same engine.
- **One request, not N.** Identical task reads from different windows share a single-flight keyed by the `TaskQuery`
  (the engine's own `max_age_ms` reuse already makes a repeat cheap; the store only avoids sending it twice at the same instant).
  A window holds the rows of its own page and nothing else: memory grows by the window's loaders, never by an engine, a fleet read
  or a copy of the shared reports.
- **Settings and demo changes** call `store.replaceEngine(settings)`: build the new `api`, shut the old one down, reset the shared
  loaders, increment `generation`. Windows are not recreated. Each `RootView` has `.task(id: store.generation)` that refetches what it shows,
  so view state survives and every window moves to the new engine at once.
- **Closing windows.** The app keeps today's behaviour: closing the last window leaves the app running (no
  `applicationShouldTerminateAfterLastWindowClosed` change), the engine stays up, and the Dock icon opens a fresh window. The engine
  shuts down on quit, as now. A window closing cancels its tasks and drops its `subscribe` stream; nothing else is torn down.

### Window identity and restoration

- `WindowGroup(AppBrand.name, id: "main", for: WindowSeed.self)`. `WindowSeed` is `Codable, Hashable`: `id: UUID` (so two windows with the
  same content are still two windows, and `openWindow(value:)` never just fronts an existing one), plus optional `section`, `project`,
  `taskID`. A new window with no seed is File > New Window; a seeded one is "Open in New Window". The seed only sets the starting view;
  after that the window's state is its own.
- Per-window state restoration stays `SceneStorage`, which SwiftUI keys per scene, so each restored window gets its own JSON. Today's
  saved string is exactly one window's state, so it restores as the first window and nothing needs migrating.
- `Restoration` gains `version` (2), `projectFilter`, `allWorkspaces` and `inspectorShown`, all `decodeIfPresent` with the current defaults:
  an old string decodes, a newer string with unknown keys decodes (unknown keys are ignored), and it is still only "where it was", no task
  text, no marks. A seed wins over restoration for a window that was just opened with one.
- Launch options (`--section`, `--all-workspaces`, `--window-size`, `--demo`) apply to the first window only.
- Window frames are restored by AppKit per scene, as for any `WindowGroup`.

### Titles, tabs, commands

- Title: the section ("Tasks"); in All workspaces with a project filter, "Tasks" with the project as the subtitle
  (`navigationSubtitle`). Tabbing is the system's: Window > Merge All Windows, and "Show Tab Bar", need no code; every tab is its own scene.
- Commands keep `focusedSceneValue(\.appModel, model)`, so they act on the focused window. `AbacusCommands` also gets `@FocusedValue` of
  the store for the few app-wide items; with no window focused those items are disabled (as now).
- **Shortcuts (owner decision).** Command-N is New Task today. File > New Window is Command-N everywhere on macOS, and the request names
  it, so New Window takes Command-N and **New Task moves to Shift-Command-N**; New Board Post stays Option-Command-N. The `Shortcuts`
  table, its test against the system's reserved keys, the docs and the menu change in one commit. If the owner prefers to keep New Task on
  Command-N, New Window falls back to Shift-Command-N.
- **Open in New Window:** a context-menu item on a task row, a sidebar row and a project in the project filter
  (`openWindow(value:)` with a seed). Option-click on a sidebar row is not offered: SwiftUI's `List(selection:)` gives no modifier
  to the click; the context menu is the one path. Drag is left out for the same reason (no drop target that earns it).
- Strings and spacing: every new string is localized (`LocalizationTests`), and any new spacing, size or color is a design token, not a literal.

## Alternatives considered

1. **One `AppModel` with view state in a per-window struct** (`WindowState`) kept in a dictionary keyed by window id. Fewer types, but
   every view still reaches through `model`, the query-scoped loaders would need to be keyed too, and live handling would be one switch over
   "all visible things of all windows". It moves the complexity into `AppModel` instead of separating it. Rejected.
2. **A full `AppModel` (and `AbacusClient`/`ServeClient`) per window.** Simplest to write and wrong on the stated goal: N `abacus serve`
   helpers, N fleet reads at first paint, and N times the memory. Rejected.
3. **Scene-scoped state with `@SceneStorage` only** (no model split; each window re-reads from the engine on its own). It cannot share the
   events stream or the caches. Rejected.
4. **Keep a plain `WindowGroup` (no seed type).** "Open in New Window" then needs a hidden hand-off to the next window to appear. A value-based
   `WindowGroup` carries the seed in the supported way. Chosen over this.

## Steps (each a small commit with tests)

0. This note. Landing blocked by: the sidebar-click fix (RootView `List`) and the lazy-loading work (AppModel/Loader/engine progress).
1. `EngineStore` extracted from `AppModel`, one window, behaviour unchanged (existing tests pass unchanged).
2. Event fan-out and the shared/per-window loader split; settings and demo changes through `replaceEngine`.
3. `WindowSeed`, value-based `WindowGroup`, `Restoration` v2, New Window, Shortcuts change, titles.
4. Open in New Window (rows, sidebar, projects); docs, shortcuts table, localization, changelog.

## Tests

- Store/window split: two `AppModel`s on one store with `ReplayTransport` see one `initialize`, one `subscribe`, and the same event;
  a selection in one does not change the other; both refetch after `replaceEngine`; a closed window's subscription is removed; a burst of
  notices causes one shared report read, not one per window.
- Restoration: an old string (no `version`) decodes to today's values; a v2 string round-trips; a string with unknown keys decodes; a
  seed overrides restoration; a bad task id is dropped.
- Commands: with two models, the command closure acts on the focused one (the `@FocusedValue` model, not the last created); New Window
  and New Task have different keys and the table has no duplicates.

## What cannot be verified here

The Mac mini cannot click. Two windows can be opened with `open -n` and `--section` seeds and photographed, and the launch path of
`WindowSeed` can be driven that way; File > New Window, Open in New Window, tabbing, focus-following menu commands and frame restoration
after a quit need a person or the throwaway-instance driver, and are reported as unverified where they were not.
Whether `WindowGroup(for:)` makes a fresh `WindowSeed` for each File > New Window (a default value evaluated once would reuse one id) is
checked first in step 3; if it does, the id is made in `onAppear` instead.
