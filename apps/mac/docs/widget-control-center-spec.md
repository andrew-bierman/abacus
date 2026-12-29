# macOS 26 WidgetKit, Control Center, Spotlight & App Intents Specification

- **Scope:** Native macOS 26 system integrations for Abacus for Mac (`apps/mac/`), grounded directly in `AbacusKit` (`Models.swift`, `ModelsViews.swift`, `ModelsServe.swift`, `FactorySnapshot.swift`, `TaskChange.swift`, `ServeBackend.swift`, `Sanitize.swift`), `AbacusUI` (`EngineStore.swift`, `AppModel.swift`, `Sections.swift`, `WriteFlow.swift`), and `docs/serve-protocol.md` (protocol version `1`, `schema_version: 1`).
- **Core Safety Invariant:** Every widget, Control Center control, Spotlight item, and Shortcut read is **strictly read-only** over sanitized snapshots or read RPCs. Every write-capable App Intent is **plan-only** (`plan.*` → `WritePlan` preview + handoff to `WriteSheet.review`) and **never** calls `apply` silently or bypasses human confirmation.

---

## 1. Shared Snapshot Architecture (Bridging `abacus serve --stdio` to Extensions)

### 1.1 Why Extensions Never Spawn `abacus serve --stdio`

WidgetKit extensions (`AbacusWidgetsExtension`) and Control Center providers run inside strictly sandboxed macOS extension processes with ~30 MB resident memory limits and short wall-clock refresh budgets. They **cannot** host a long-lived `abacus serve --stdio` child process (`ProcessTransport`) or run multi-project tracker scans directly.

Instead, the host Mac app's `EngineStore` (`Sources/AbacusUI/EngineStore.swift`) acts as the **single producer** of an atomic, pre-sanitized snapshot stored inside a shared App Group container:

```
┌────────────────────────────────────────────────────────────────────────────┐
│ Abacus Host App (`EngineStore` on MainActor)                               │
│  • Developer ID: `AdaptiveBackend` → `ServeBackend` (`abacus serve --stdio`)│
│    subscribing to `tasks.changed`, `agents.changed`, `workspace.changed`   │
│  • Sandboxed MAS (`-DAPP_STORE`): `AppStoreBackend` / remote HTTPS / Demo  │
│                                                                            │
│  SnapshotPublisher (debounced 1.5s, max 1 write / 5s, atomic rename)       │
└───────────────────────────────┬────────────────────────────────────────────┘
                                │ writes sanitized JSON (< 256 KB)
                                ▼
┌────────────────────────────────────────────────────────────────────────────┐
│ App Group Container (`<TEAMID>.group.com.andrewbierman.abacus`)            │
│  • `Snapshots/fleet-snapshot-v1.json` (read-only snapshot, zero secrets)   │
│  • Shared `UserDefaults(suiteName:)` (`menuBarOnlyMode`, `lastRefreshAt`)  │
└───────────┬──────────────────────────┬────────────────────────┬────────────┘
            │                          │                        │
            ▼                          ▼                        ▼
┌──────────────────────┐   ┌──────────────────────┐  ┌──────────────────────┐
│ WidgetKit Extension  │   │ Control Center       │  │ App Intents / Siri   │
│ • Fleet Doctor       │   │ • Refresh Fleet      │  │ • Read-only queries  │
│ • Agents & Tokens    │   │ • Menu Bar Only      │  │ • Plan-only previews │
│ • Ready Tasks List   │   │ • Open Doctor        │  │   (opens WriteSheet) │
└──────────────────────┘   └──────────────────────┘  └──────────────────────┘
```

### 1.2 Shared Snapshot Schema (`WidgetSnapshotV1`)

All untrusted engine text is passed through `Sanitize.line` **before** writing to disk. No bearer tokens, GitHub PATs, environment variables, raw file paths outside abbreviated display labels, or full task descriptions are written to the snapshot.

```swift
public struct WidgetSnapshotV1: Codable, Sendable, Equatable {
    public static let schemaVersion = 1

    public var schemaVersion: Int
    public var generatedAt: Date
    public var isDemo: Bool
    public var engineMode: String              // "serve" | "spawn" | "sandbox" | "demo"
    public var connectionState: String         // "ready" | "restarting" | "failed" | "stopped"
    public var doctor: DoctorSnapshot
    public var agents: AgentsSnapshot
    public var readyTasks: ReadyTasksSnapshot
    public var workspaces: [WorkspaceSummary]
}

public struct DoctorSnapshot: Codable, Sendable, Equatable {
    public var healthLevel: String             // "ok" | "attention" | "blocked" | "preparing" | "setup" | "unavailable"
    public var headline: String                // Report.overview.headline (sanitized)
    public var staleLeaseCount: Int?           // EngineStore.staleLeaseCount
    public var attentionRunCount: Int?         // EngineStore.attentionRunCount
    public var topAttention: [String]          // Up to 5 sanitized Overview.attention items
    public var checkedAt: Date?                // EngineStore.lastHealthRead
}

public struct AgentsSnapshot: Codable, Sendable, Equatable {
    public var domainState: String             // AgentsReport.state.raw
    public var runningCount: Int               // agents.filter { $0.state == .running }.count
    public var waitingCount: Int               // agents.filter { $0.state == .waiting }.count
    public var errorCount: Int                 // agents.filter { $0.state == .error }.count
    public var idleCount: Int                  // agents.filter { $0.state == .idle }.count
    public var tokenRatePerMin: Double?        // AgentsReport.tokenRate
    public var cpuPercent: Double?             // HostVitals.cpuPercent
    public var memUsedBytes: Int64?            // HostVitals.memUsed
    public var memTotalBytes: Int64?           // HostVitals.memTotal
    public var rateLimits: [RateLimitSnapshot] // Up to 6 harness entries (5h + 7d pct, resetsAt, stale)
    public var topAgents: [AgentBrief]         // Up to 8 active/attention agents (id, harness, state, repo, task, contextPct)
}

public struct ReadyTasksSnapshot: Codable, Sendable, Equatable {
    public var domainState: String             // TaskListReport.state.raw
    public var scope: String                   // "this" | "all"
    public var counts: TasksCounts             // total, open, inProgress, blocked, deferred, closed, ready
    public var items: [ReadyTaskBrief]         // Up to 25 rows from `tasks.list` (preset: "ready", sort: "priority")
}
```

### 1.3 Refresh & Staleness Contract

- **Event-driven updates:** `EngineStore.absorb(_:)` already receives `tasks.changed`, `agents.changed`, `workspace.changed`, and reconnect transitions (`EngineStore.swift:165-190`). After coalescing (1.5 s debounce, rate-limited to at most once every 5 seconds), `SnapshotPublisher` writes `fleet-snapshot-v1.json` atomically and invokes `WidgetCenter.shared.reloadTimelines(ofKind:)` only for affected kinds:
  - `tasks.changed` → `abacus.widget.ready-tasks` + `abacus.widget.doctor`
  - `agents.changed` → `abacus.widget.agents` + `abacus.widget.doctor` + `ControlCenter.shared.reloadControls(ofKind: "abacus.control.open-doctor")`
  - `doctor` / `leases` / `queues` refresh → `abacus.widget.doctor` + `abacus.control.open-doctor`
- **Staleness display:** If `Date().timeIntervalSince(snapshot.generatedAt) > 300` (5 minutes, e.g., host app was quit), widgets keep rendering the last snapshot with a subtle `"Updated \(generatedAt, style: .relative)"` caption and `"Stale"` pill rather than blanking out.
- **Demo Mode transparency:** When `snapshot.isDemo == true`, every widget renders a compact `"Demo"` badge (`Tone.demo.color`) so simulated data is never mistaken for live fleet state.

---

## 2. macOS 26 WidgetKit Specifications

All three widgets adopt macOS 26 `.containerBackground(for: .widget)`, support `.widgetRenderingMode` (`.fullColor`, `.accented`, and `.vibrant` desktop monochrome tinting), and route taps through validated `abacus://` deep links.

### 2.1 Widget 1: Fleet Doctor Health (`abacus.widget.doctor`)

- **Supported families:** `.systemSmall`, `.systemMedium`
- **Backed by:** `EngineStore.doctor` (`doctor` RPC), `EngineStore.leases` (`leases` RPC), `EngineStore.queues` (`queues` RPC) via `WidgetSnapshotV1.doctor`
- **Layout:**
  - **`.systemSmall`**:
    - Top row: `HealthLevel` SF Symbol (`checkmark.circle.fill` / `exclamationmark.circle.fill` / `ellipsis.circle`) + `"Doctor"` title + compact interactive `Button(intent: RefreshFleetIntent())` refresh icon (`arrow.clockwise`).
    - Center hero: Status word (`"Healthy"`, `"Needs attention"`, `"Blocked"`, `"Preparing"`, `"Finish setup"`) with `Tone` color + non-color symbol.
    - Bottom metrics strip: Two `monospacedDigit` counters mirroring `MenuBarExtra` (`AbacusMacApp.swift:144-147`):
      - `Stale leases: N` (`–` if unavailable)
      - `Attention runs: N` (`–` if unavailable)
    - Widget tap target (`widgetURL`): `abacus://section/doctor`
  - **`.systemMedium`**:
    - Left column: Small-widget Doctor summary + relative `checkedAt` timestamp.
    - Right column: Up to 3 `doctor.topAttention` lines (or `"All domains connected"` when healthy), plus deep-link `Link` chips to `abacus://section/leases` and `abacus://section/queues`.
- **Accessibility:** Combined card summary matching `HealthMenu.summary` (`"Abacus Doctor: Healthy, 0 stale leases, 1 run needing attention"`), with distinct buttons for Refresh and section links.

### 2.2 Widget 2: Active Agents & Token Throughput Gauge (`abacus.widget.agents`)

- **Supported families:** `.systemSmall`, `.systemMedium`, `.systemLarge`
- **Backed by:** `agents` RPC (`AgentsReport`: `agents`, `tokenRate`, `rateLimits`, `host`) via `WidgetSnapshotV1.agents`
- **Layout:**
  - **`.systemSmall`**:
    - Circular capacity `Gauge` (`.accessoryCircularCapacity`) showing the highest-utilized non-stale `RateLimit` 5h/7d percentage (or active agent count when no rate limits exist), tinted via `Tone.usage(_:)` (`<60%` green, `60–84%` orange, `≥85%` red) with explicit numeric `%` inside the ring.
    - Bottom row: Running agent count (`"\(runningCount) active"`) + `tokenRatePerMin` (`"\(Int(rate)) tok/m"` in `.monospacedDigit()`).
  - **`.systemMedium`**:
    - Left: Active / Waiting / Error agent counts + token throughput (`tok/min`) + compact host vitals (`CPU %`, `Mem GB`).
    - Right: Up to 2 harness `RateLimit` cards (5-hour & 7-day `.accessoryLinearCapacity` gauges + reset time + `"out of date"` indicator when `stale == true`).
  - **`.systemLarge`**:
    - Top: Medium header + up to 3 harness rate-limit strips.
    - Bottom: List of up to 5 active/waiting/error agents (`harness`, `state` symbol, sanitized `repo`, truncated `task`, and `ContextBar` `%`), each row linking to `abacus://agent/<id>`.
- **Desktop Tinting / Monochrome Compatibility:** Because macOS 26 tinted desktop widgets collapse colors to a single accent channel, threshold badges (`!` at `60–84%`, octagon at `≥85%`) and numeric percentages stay permanently legible in `.accented` and `.vibrant` modes.

### 2.3 Widget 3: Ready Tasks List (`abacus.widget.ready-tasks`)

- **Supported families:** `.systemMedium`, `.systemLarge`
- **Configuration (`AppIntentConfiguration`):** `ReadyTasksWidgetIntent`:
  - `scope`: `WorkspaceScopeAppEnum` (`.thisWorkspace`, `.allWorkspaces`)
  - `project`: optional `WorkspaceAppEntity` (when `.allWorkspaces`)
  - `maxPriority`: `Int` (`0...4`, default `4` — show P0 through P4)
- **Backed by:** `tasks.list` RPC (`preset: "ready"`, `sort: "priority"`, `limit: 25`, `max_age_ms: 10000`) via `WidgetSnapshotV1.readyTasks`
- **Layout:**
  - Header: `"Ready Tasks"` (or selected project name) + count badge (`"\(counts.ready) ready"`) + interactive `Button(intent: RefreshFleetIntent())`.
  - Rows (up to 4 in `.systemMedium`, up to 9 in `.systemLarge`):
    - Priority pill (`P0`–`P4`), status SF Symbol, sanitized single-line title, monospaced `displayID`, and workspace chip (in All Workspaces).
    - Each row is a `Link(destination: URL(string: "abacus://task/\(encodedID)")!)`.
  - Footer: `"\(counts.open) open · \(counts.inProgress) active · \(counts.blocked) blocked"`.
- **Write Safety Rule:** No one-tap "Complete / Close" checkbox is placed in the widget. Completing a task requires reviewing core's plan in `WriteSheet`; an optional secondary link/button opens a **plan-only preview** in Abacus (`abacus://plan-close/<id>`).

---

## 3. macOS 26 Control Center Controls (`ControlWidget`)

Three native `ControlWidget` items (`#available(macOS 26, *)`) ship in `AbacusWidgetsExtension` so engineers can check health or trigger safe fleet actions directly from macOS 26 Control Center or the menu bar:

### 3.1 Control 1: Refresh Fleet (`abacus.control.refresh-fleet`)

- **Control kind:** `ControlWidgetButton` (stateless action with brief confirmation feedback)
- **Intent:** `RefreshFleetIntent` (`openAppWhenRun = false`)
- **Behavior:**
  1. Posts a Darwin / Distributed notification (`com.andrewbierman.abacus.refreshRequested`) picked up by the running `EngineStore` (which calls `refreshHealth(now:)` bypassing the 30 s cooldown, plus `leases.refresh()`, `queues.refresh()`, `agents.refresh()`, and active window `refreshCurrent()`).
  2. When the host app is not running, marks `pendingRefresh = true` in App Group defaults and surfaces `"Open Abacus to connect"` if no fresh snapshot exists.
  3. Reloads all widget timelines (`WidgetCenter.shared.reloadAllTimelines()`) and Doctor control state (`ControlCenter.shared.reloadControls(ofKind: "abacus.control.open-doctor")`).
- **Display:** Symbol `"arrow.clockwise.circle"`, title `"Refresh Fleet"`, value label `"Updated 1m ago"` (from `WidgetSnapshotV1.generatedAt`).

### 3.2 Control 2: Toggle Menu Bar Only (`abacus.control.menu-bar-only`)

- **Control kind:** `ControlWidgetToggle` backed by `ControlValueProvider`
- **Intent:** `ToggleMenuBarOnlyIntent` (`SetValueIntent`, `openAppWhenRun = false`)
- **State Backing:** App Group `UserDefaults(suiteName:)` boolean key `abacus.menuBarOnly` (reconciled with `--menu-bar-only` in `AbacusMacApp.swift:7, 138`).
- **Behavior:**
  - **Turning ON (`true`):** Persists `abacus.menuBarOnly = true`, signals the running app to close or hide open `WindowGroup(id: "main")` windows while keeping `MenuBarExtra` (`HealthMenu`) active and subscribed to `abacus serve --stdio` events (`EngineStore.startMenuBar()`).
  - **Turning OFF (`false`):** Persists `abacus.menuBarOnly = false`, signals the app to reopen/activate a main window (`openWindow(id: "main")`).
- **Display:** Symbol `"menubar.rectangle"` (on) / `"macwindow"` (off), title `"Menu Bar Only"`, value label `"Menu Bar"` / `"Windowed"`.

### 3.3 Control 3: Open Doctor (`abacus.control.open-doctor`)

- **Control kind:** `ControlWidgetButton` backed by `ControlValueProvider` (live health status indicator!)
- **Intent:** `OpenDoctorIntent` (`openAppWhenRun = true`)
- **Behavior:** Activates Abacus and opens/focuses Settings > Doctor via `WindowSeed(section: "doctor")` (`model.showDiagnostics()`).
- **Dynamic Display (from `WidgetSnapshotV1.doctor`):**
  - Symbol: `HealthLevel.symbol` (`checkmark.circle.fill` when `.ok`, `exclamationmark.circle.fill` when `.attention`/`.blocked`, `stethoscope` when unavailable)
  - Title: `"Abacus Doctor"`
  - Value label: `"Healthy"` | `"N to fix"` | `"N to set up"` | `"Demo"` (reusing `HealthLevel.footerText`, `Sections.swift:109-118`)
  - Tint: `HealthLevel.tone.color`

---

## 4. CoreSpotlight Indexing (`CSSearchableIndex`) of Tasks & Board Threads

CoreSpotlight lets engineers find Abacus tasks and team board threads directly from macOS Spotlight (`⌘Space`) without opening Abacus first.

### 4.1 Indexed Domains & Identifier Scheme

| Entity | Domain Identifier | Unique Item Identifier | Indexed Attributes (`CSSearchableItemAttributeSet`) |
|---|---|---|---|
| **Task** | `com.abacus.tasks.<scope>` | `abacus:task:<id>` (bare or `PROJECT:id`) | `title`: `Sanitize.line(row.title)`; `displayName`: `"\(displayID) — \(title)"`; `contentDescription`: `"\(status.label) · P\(priority) · \(assignee ?? "unassigned") · \(labels.joined(separator: ", "))"`; `keywords`: `[id, status.label, "P\(priority)", workspace, labels...]`; `contentType`: `.content` |
| **Board Thread** | `com.abacus.board.threads` | `abacus:thread:<root.id>` | `title`: `"#\(channel) — \(Sanitize.line(root.author ?? "Board"))"`; `contentDescription`: first 240 chars of `Sanitize.line(root.text)` + `" (\(replies) replies)"`; `keywords`: `[channel, root.author, "board", "thread"]`; `contentModificationDate`: parsed `last?.at ?? root.at` |

### 4.2 Incremental Sync via `tasks.since` (`docs/serve-protocol.md`)

To keep indexing fast and CPU-gentle even on large workspaces:

1. **Tasks delta sync:** Use `abacus serve --stdio`'s **`tasks.since {fingerprint?}`** RPC (`docs/serve-protocol.md` "Methods: reads"):
   - On `kind: "delta"`: call `indexSearchableItems` ONLY for `rows` (added/changed) and `deleteSearchableItems(withIdentifiers:)` for `removed`. Store the opaque `fingerprint` token in memory (never parsed).
   - On `kind: "full"`: reconcile `com.abacus.tasks.<scope>` by replacing items up to **5,000 tasks** (matching core's `tasks.since` / watcher bound in `docs/serve-protocol.md`), prioritizing open/in-progress/blocked tasks over old closed tasks if total > 5,000.
2. **Board sync:** Re-index up to the 200 most recent threads (`BoardReport.threads`) on `board.refresh()` using a hash of `(root.id, replies, last?.id)` to skip unchanged writes.
3. **Privacy, Sanitization & Demo Guardrails:**
   - **NEVER index Demo Mode:** When `store.isDemo == true`, immediately call `deleteSearchableItems(withDomainIdentifiers: ["com.abacus.tasks.this", "com.abacus.tasks.all", "com.abacus.board.threads"])` and suspend indexing until Demo Mode is exited.
   - **Sanitized metadata only:** Every string passes through `Sanitize.line`. Full task descriptions, comments, file paths containing credentials, and `agent_command` strings are **never** placed in Spotlight attributes.
   - **Opt-out toggle:** Expose `Settings > General > Index tasks and board threads in Spotlight` (default ON on non-demo live workspaces; turning OFF purges all Abacus Spotlight domains immediately).
4. **Handoff (`onContinueUserActivity(CSSearchableItemActionType)`):**
   - Extract `CSSearchableItemActivityIdentifier`.
   - `abacus:task:<id>` → validate with `TaskChange.validID(id)` → `model.reveal(task: id)`.
   - `abacus:thread:<id>` → `model.selection = .board` and focus thread `<id>`.

---

## 5. App Intents & Shortcuts (`AppIntents` Framework)

### 5.1 App Entities

| Entity Type | Conformance | Exposed Properties (`@Property`) | Query Backing |
|---|---|---|---|
| `TaskAppEntity` | `AppEntity`, `IndexedEntity` | `id`, `title`, `status`, `priority`, `assignee`, `workspace`, `isBlocked`, `isReady` | `tasks.list` (`max_age_ms: 10000`) / `WidgetSnapshotV1.readyTasks` |
| `AgentAppEntity` | `AppEntity` | `id`, `harness`, `state`, `repo`, `branch`, `task`, `contextPct`, `tokens` | `agents` RPC / `WidgetSnapshotV1.agents` |
| `DoctorSummaryEntity` | `TransientAppEntity` | `healthLevel`, `headline`, `staleLeaseCount`, `attentionRunCount`, `attentionItems` | `doctor` + `leases` + `queues` |
| `WritePlanPreviewEntity` | `TransientAppEntity` | `planID`, `planDigestPrefix`, `summaryLines`, `warnings`, `displayCommand`, `expiresAt`, `isDemo` | `plan.*` RPC (`ServePlan`) |

### 5.2 Read-Only Intents (Background & Automation Safe)

All read-only intents execute without modifying tracker, board, or config state and return structured entities + spoken `IntentDialog`:

| Intent | Parameters | Engine / Data Backing | Returns |
|---|---|---|---|
| **`GetFleetDoctorSummaryIntent`** | *(none)* | `doctor`, `leases`, `queues` (or cached `WidgetSnapshotV1.doctor` if < 30 s old) | `DoctorSummaryEntity` + dialog (e.g., `"Abacus Doctor is healthy. 0 stale leases, 0 runs need attention."`) |
| **`ListReadyTasksIntent`** | `scope` (`this`/`all`), `project?`, `query?`, `limit` (`1...25`, default `10`) | `tasks.list` (`preset: "ready"`, `sort: "priority"`, `max_age_ms: 10000`) | `[TaskAppEntity]` + count dialog |
| **`GetActiveAgentsIntent`** | `harness?`, `state?`, `repo?` | `agents` RPC (`harness`, `state`, `repo`) | `[AgentAppEntity]` + token rate / highest quota % summary |
| **`SearchAbacusIntent`** | `query` (required), `domains?` (`tasks`, `board`, `leases`, `queues`, `agents`), `limit` (`1...20`) | `search` RPC (`docs/serve-protocol.md`) | `[SearchHitAppEntity]` |
| **`RefreshFleetIntent`** | *(none)* | Coalesced `EngineStore` refresh + `WidgetCenter` / `ControlCenter` reload | Dialog confirming refresh timestamp |
| **`OpenDoctorIntent`** | *(none)* (`openAppWhenRun = true`) | Opens `WindowSeed(section: "doctor")` | Opens Settings > Doctor |
| **`OpenTaskIntent`** | `task: TaskAppEntity` (`openAppWhenRun = true`) | Opens `WindowSeed(taskID: task.id)` | Opens Tasks with inspector focused |
| **`ToggleMenuBarOnlyIntent`** | `value: Bool` | Shared App Group `abacus.menuBarOnly` | Toggles window visibility & MenuBarExtra mode |

### 5.3 Safe Plan-Only Write Preview Intents (Strict Write-Gate Compliance)

> **Non-Negotiable Safety Rule (`docs/serve-protocol.md` & `WriteFlow.swift`):**
> Shortcuts, Siri, Spotlight, and App Intents **MUST NEVER call `apply`**. Every write in Abacus requires a human to read the full plan and exact command in `WriteSheet.review(WritePlan)` and explicitly click Apply before the 10-minute TTL expires.

Accordingly, write-oriented intents only invoke **`plan.*`**, return a **`WritePlanPreviewEntity`**, and optionally hand off to Abacus's `WriteSheet` for review:

| Intent | Parameters | Serve RPC Called | Handoff & Lifecycle |
|---|---|---|---|
| **`PlanTaskCreateIntent`** | `title` (required), `description?`, `priority` (`0...4`), `type?`, `project?`, `openReviewInApp` (`Bool`, default `true`) | `plan.task.create` (`TaskChange.create`) | Returns `WritePlanPreviewEntity` (`lines`, `warnings`, `displayCommand`, `expiresAt`). If `openReviewInApp == true`, opens Abacus (`openAppWhenRun`) directly into `WriteSheet.review(plan)` with `reviewedAll = false` so the user still scrolls to the end and confirms. If `openReviewInApp == false`, calls `plan.cancel` immediately after returning the dry-run preview text so no orphaned plan sits in memory. |
| **`PlanTaskStatusIntent`** | `task: TaskAppEntity`, `status` (`open`, `in_progress`, `blocked`, `deferred`, `closed`) | `plan.task.update` / `plan.task.close` / `plan.task.reopen` | Same plan-only preview + optional `WriteSheet.review` handoff. |
| **`PlanTaskCommentIntent`** | `task: TaskAppEntity`, `text` (required) | `plan.task.comment` | Same plan-only preview + optional `WriteSheet.review` handoff. |
| **`PlanBoardPostIntent`** | `channel` (required), `text` (required) | `plan.board.post` | Same plan-only preview + optional `WriteSheet.review` handoff (respects 10-minute duplicate-post guard). |

#### Intentionally Excluded Intents (Never Exposed to Shortcuts / Siri)
- **Silent `apply`** (violates human-in-the-loop review gate and scroll-to-end confirmation).
- **`plan.config.set` for `agent_command`** (marked dangerous in `TaskChange.dangerousConfigKeys` because it configures an executable run as the user).
- **`plan.tasks.bulk`** (batch mutations up to 25 tasks require visual multi-item inspection in `WriteSheet`).
- **Any operation excluded from `docs/serve-protocol.md`** (`tasks delete`, `rex layout`, terminal focus/split).

### 5.4 `AppShortcutsProvider` Phrases

```swift
struct AbacusShortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(
            intent: GetFleetDoctorSummaryIntent(),
            phrases: [
                "Check \(.applicationName) Doctor",
                "How healthy is my \(.applicationName) fleet"
            ],
            shortTitle: "Fleet Doctor Health",
            systemImageName: "stethoscope"
        )
        AppShortcut(
            intent: ListReadyTasksIntent(),
            phrases: [
                "Show ready tasks in \(.applicationName)",
                "What can I work on next in \(.applicationName)"
            ],
            shortTitle: "Ready Tasks",
            systemImageName: "checklist"
        )
        AppShortcut(
            intent: GetActiveAgentsIntent(),
            phrases: [
                "Show active agents in \(.applicationName)",
                "Check agent token usage in \(.applicationName)"
            ],
            shortTitle: "Active Agents",
            systemImageName: "terminal"
        )
        AppShortcut(
            intent: PlanTaskCreateIntent(),
            phrases: [
                "Plan a new task in \(.applicationName)",
                "Draft a task in \(.applicationName)"
            ],
            shortTitle: "Plan New Task",
            systemImageName: "plus.circle"
        )
    }
}
```

---

## 6. Deep-Link URL Scheme (`abacus://`) & Validation Rules

All widgets, Control Center buttons, and Spotlight items route back into the host app via a strictly validated `abacus://` URL scheme registered in `Info.plist` / `Info-AppStore.plist`:

| URL Pattern | Validation Rule | `AppModel` / `WindowSeed` Action |
|---|---|---|
| `abacus://section/<name>` | Must match `AppSection.destination(name)` (including legacy `"doctor"` / `"diagnostics"`) | Activates window or opens `WindowSeed(section: name)` |
| `abacus://task/<id>` | Percent-decoded `<id>` MUST pass `TaskChange.validID(id)` (`TaskChange.swift:62`) | `model.reveal(task: id)` (or `WindowSeed(taskID: id)`) |
| `abacus://agent/<id>` | Sanitized non-empty ID, ≤ 128 chars, no control chars | `model.selection = .agents; model.selectedAgentID = id` |
| `abacus://board/thread/<id>` | Sanitized non-empty ID, ≤ 128 chars | `model.selection = .board` and scrolls/focuses thread `<id>` |
| `abacus://plan-close/<id>` | `<id>` passes `TaskChange.validID(id)` | Opens `WriteSheet` via `await model.write.start(.close(id: id, reason: nil))` (plan-only, never applies) |

Any malformed URL, unknown host, or invalid task ID is silently dropped and logged without mutating state or executing any command.

---

## 7. Build Flavor Compatibility, Packaging & Rollout Plan

| Integration | Developer ID (`AbacusMacApp`) | Sandboxed MAS (`AbacusMacAppStore`) | Entitlements & Privacy Notes |
|---|---|---|---|
| **WidgetKit Extension (`AbacusWidgetsExtension`)** | Supported (signed with Developer ID + App Group) | Supported (signed with Apple Distribution + App Group) | Extension is always sandboxed (`com.apple.security.app-sandbox = true`) + `com.apple.security.application-groups`. Add `NSPrivacyAccessedAPICategoryUserDefaults` with reasons `CA92.1` + `1C8F.1` to both app and extension `PrivacyInfo.xcprivacy`. |
| **Control Center Controls** | Supported on macOS 26+ (`#available(macOS 26, *)`) | Supported on macOS 26+ (`#available(macOS 26, *)`) | Lives inside `AbacusWidgetsExtension` (`WidgetBundle`); zero extra entitlements beyond App Group. |
| **CoreSpotlight Indexing** | Supported (reads `tasks.since` + `board` from live engine; disabled in Demo Mode) | Supported for connected remote/bookmarked sources (disabled in Demo Mode) | No extra entitlement required. |
| **App Intents & Shortcuts** | Full read-only + plan-only preview over `ServeBackend` | Read-only over `AppStoreBackend`/remote/Demo; plan-only previews report Demo/unsupported honestly | Compile intents in `AbacusKit` / `AbacusMac` with `#if !APP_STORE` routing to `ServeBackend` vs `AppStoreBackend`. |

### Phased Rollout Milestones
1. **Phase A (Snapshot Bridge + Deep Links):** Add `WidgetSnapshotV1` & `SnapshotPublisher` in `AbacusKit`/`AbacusUI`, register `abacus://` URL handling in `AbacusMacApp`, and add unit tests verifying sanitization, size caps (< 256 KB), and Demo Mode isolation.
2. **Phase B (WidgetKit & Control Center Extension):** Add `AbacusWidgetsExtension` target to `apps/mac/project.yml` with the 3 widgets (`Fleet Doctor`, `Active Agents & Tokens`, `Ready Tasks`) and 3 macOS 26 Control Center controls (`Refresh Fleet`, `Menu Bar Only`, `Open Doctor`).
3. **Phase C (CoreSpotlight + App Intents):** Add `SpotlightIndexer` wired to `tasks.since` deltas (strictly skipped in Demo Mode) and register the read-only + plan-only `AppIntents` and `AppShortcutsProvider`.
