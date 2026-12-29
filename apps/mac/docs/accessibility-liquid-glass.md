# macOS 26 Liquid Glass & Accessibility Architecture Guide

- **Scope:** `apps/mac/Sources/AbacusUI/` (`A11y`, `AbacusCommands`, `Shortcuts`, `AppModel`, `EngineStore`, `WriteFlow`, `WriteSheet`, `GraphLayout`, `GraphCanvas`, `KanbanView`, `TasksTable`, `AgentsView`, `FactoryView`, `Design/*`) and `apps/mac/Sources/AbacusMac/AbacusMacApp.swift` (`MenuBarExtra` / `HealthMenu`).
- **Deployment baseline:** macOS 15.0+ (`apps/mac/project.yml:4`, `Package.swift:6`) with progressive macOS 26 Liquid Glass enhancement gated behind `#if compiler(>=6.2)` + `#available(macOS 26, *)` (matching the existing `ToolbarGap` pattern in `Sources/AbacusUI/Design/Toolbar.swift:7-15`).
- **Design invariants:** Every visual token lives in `Sources/AbacusUI/Design/Tokens.swift` (`Space`, `Radius`, `Stroke`, `Fade`, `IconSize`, `RowMetrics`, `Layout`, `GraphMetrics`) and passes `scripts/check-design-tokens.sh`. Untrusted engine text always passes through `Sanitize` and renders with `Text(verbatim:)`. Color is never the sole indicator (`Tone.swift:6`).

---

## 1. Current Baseline Audit (Strengths & Concrete Gaps)

Auditing `AbacusUI` and `AbacusMac` reveals a strong semantic foundation alongside specific accessibility and macOS 26 gaps that this architecture closes:

### What `AbacusUI` Already Does Well
- **Sanitized spoken descriptions (`Accessibility.swift:6-61`, `TasksView.swift:300-306`):** `A11y` centralizes plain spoken labels for `KanbanCard`, `GraphNode`, `GraphReport`, `LimitGauge`, `ContextBar`, `turnTokens` sparklines, `Agent`, `TaskRow`, and `TaskTreeRow`.
- **Non-color redundancy (`Tone.swift:6`, `StatusBadge.swift:4-21`):** Every status, health level, and check pairs a semantic `Tone` with an SF Symbol and text label.
- **Reduce Motion foundation (`Motion.swift:4-23`):** `.motion(_:value:)` reads `@Environment(\.accessibilityReduceMotion)` and sets the animation to `nil` when enabled.
- **Canvas accessibility bridge (`WorkViews.swift:204-211`):** `GraphCanvas` provides an `.accessibilityRepresentation` exposing a navigable `List` of `Button` rows for VoiceOver.
- **Collision-tested keyboard shortcuts (`RootView.swift:395-479`):** `Shortcuts` defines every shortcut once (`⌘1`–`⌘0`, `⇧⌘0`, `⌘N`, `⇧⌘N`, `⌥⌘N`, `⇧⌘F`, `⌘R`, `⌘Y`, `⇧⌘M`, `⇧⌘B`, `⌥⌘L`, `⌥⌘I`, `⇧⌘D`, `⇧⌘U`) and validates against `Shortcuts.reserved`.
- **Minute-bucketed expiry narration (`WriteSheets.swift:312-324`):** `ExpiryCountdown` announces remaining plan TTL rounded up to whole minutes rather than spamming VoiceOver every second.

### Concrete Gaps Found in Current Code
| Location | Current Behavior | Impact & Fix Target |
|---|---|---|
| `WorkViews.swift:65-67` (`KanbanView`) | `KanbanCardView` uses `.onTapGesture(count: 2)` / `.onTapGesture` and `.draggable(...)` only; no keyboard focus or VoiceOver status-move actions. | Keyboard-only and VoiceOver users cannot drag cards across status columns or focus individual cards with arrow keys (Section 4.1 & 5.2). |
| `WriteSheets.swift:175, 180-185` (`WriteSheet`) | `LazyVStack` sentinel triggers `flow.markReviewed()` on `.onAppear`; no automatic VoiceOver focus shift onto the review heading or announcement when Apply unlocks. | Screen-reader users must hunt for the Apply button and may not hear when scroll-to-end completes (Section 5.1). |
| `TasksTable.swift:208, 387-390` (`TasksTable` / `TaskCell`) | Fixed `rowHeight = 24` and static `NSFont.systemFontSize` cached in `TaskCell`. | Does not scale with macOS Dynamic Type / Preferred Content Size (Section 6.1). |
| `WorkViews.swift:198-211` (`GraphCanvas`) & `Tokens.swift:145` | Fixed `GraphMetrics.nodeSize` (`190×52`), pointer-only `.onTapGesture`, flat `List` in `.accessibilityRepresentation` with no rotors for cycles, critical chain, or bottlenecks. | Large graphs become tedious in VoiceOver and unnavigable via keyboard arrows (Section 4.2 & 6.1). |
| `DomainViews.swift:256-267` (`LimitGauge`, `ContextBar`) | Uses `.opacity(Fade.stale)` (`0.55`) on stale gauges and relies on gauge tint color for threshold zones (`<60%`, `60–84%`, `≥85%`). | Fails contrast under Increase Contrast / Differentiate Without Color unless paired with threshold glyphs and opaque borders (Section 6.2). |
| `Design/Panel.swift:19-60` & `Design/KeyValueRow.swift:41-61` | Uses `.quaternary` / `.bar` fills only; no `@Environment(\.accessibilityReduceTransparency)` or `@Environment(\.colorSchemeContrast)` adaptation for macOS 26 glass surfaces. | Needs unified token-level glass + fallback modifier before adopting macOS 26 Liquid Glass (Section 2 & 3). |

---

## 2. macOS 26 Liquid Glass Architecture

Apple's macOS 26 Liquid Glass design language separates **floating navigation and chrome controls** (translucent, refractive glass) from **content canvases and dense operational data** (solid, high-legibility surfaces). Abacus adopts Liquid Glass selectively to preserve engineering legibility.

### 2.1 Surface Placement Matrix (Where Glass Belongs — and Where It Must Not)

| Surface in `AbacusUI` / `AbacusMac` | Adopt Liquid Glass (macOS 26+)? | Rationale & Modifier Blueprint |
|---|---|---|
| **Window Toolbar (`TasksToolbar`, `screenToolbar`, `ToolbarGap`)** | **Yes (System-managed)** | Keep `ToolbarSpacer(.flexible)` (`Design/Toolbar.swift:10`), monochrome toolbar icons (tint only meaningful CTA state such as active marks), and remove any custom bar-darkening backgrounds so macOS 26's automatic scroll edge effect works cleanly. |
| **Sidebar Footer Chrome (`HealthFooter`, `UpdateIndicator` in `RootView.swift:115-120`)** | **Yes — Grouped in `GlassEffectContainer`** | Wrap `UpdateIndicator` and `HealthFooter` in a single `GlassEffectContainer(spacing: Space.xxs)` so adjacent glass capsules share one sampling region (*glass cannot sample other glass*). Use `.glassEffect(.regular.interactive(), in: .rect(cornerRadius: Radius.card))` with subtle tone tint only on `.attention` / `.blocked` (`Tone.warning.color.opacity(Fade.wash)`). |
| **Floating Reading Progress HUD (`DomainScreen` overlay in `Components.swift:83-96`)** | **Yes** | The `"Reading projects: N of M"` overlay floats directly over scrolling task rows — an ideal `.glassEffect(.regular, in: .capsule)` surface applied **after** padding/frame modifiers. |
| **Kanban Refusal Banner (`WorkViews.swift:14`) & Probe Feedback Pill (`ProbeCardView.swift:92`)** | **Yes** | Transient floating notices use `.glassEffect(.regular.tint(Tone.warning.color.opacity(Fade.wash)), in: .capsule)` (non-interactive, so **no** `.interactive()`). |
| **Factory Summary Filter Strip (`FactoryView.swift:127-147`)** | **Optional (Toolbar / Floating Pill only)** | Keep the `List` rows opaque; promote the `"Needs You"` toggle + host filter pills to a single `GlassEffectContainer(spacing: Space.sm)` when shown as a top filter strip. |
| **Write Review Sheet (`WriteSheet` in `WriteSheets.swift`)** | **Sheet Chrome Only; Content Opaque** | Let macOS 26 apply default Liquid Glass sheet presentation chrome (do **not** override `presentationBackground`). Keep `DangerNotice`, `codeBlock` (`PanelStyle.code`), plan lines, and diff/context items on solid, high-contrast surfaces so audited commands are unmistakable. |
| **`TasksTable`, `AgentsView` Table, `LeasesView` Table, `GraphCanvas`, `KanbanCardView`** | **NO — Strictly Opaque / Standard Material** | High-density data grids, untrusted sanitized text, and vector dependency graphs must never use `.glassEffect()`. Refraction behind dense monospace IDs (`ac-12`) degrades contrast and creates visual noise. |

### 2.2 Token-Level Glass Modifier & Sampling Rules

To comply with `scripts/check-design-tokens.sh` (no raw radii, opacities, or magic numbers in view bodies), add a single helper in `Sources/AbacusUI/Design/Panel.swift`:

```swift
/// Semantic glass emphasis mapped onto macOS 26 `Glass` values.
/// Note: `Glass` exposes `.regular`, `.clear`, and `.identity` (there is no `.prominent`).
public enum GlassEmphasis: Sendable {
    case regular
    case tinted(Tone)
    case interactive
    case interactiveTinted(Tone)
}

private struct AbacusGlassModifier<S: Shape>: ViewModifier {
    let emphasis: GlassEmphasis
    let shape: S
    let fallback: Material

    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.colorSchemeContrast) private var contrast

    func body(content: Content) -> some View {
        if reduceTransparency || contrast == .increased {
            content
                .background(opaqueFill, in: shape)
                .overlay(shape.stroke(borderColor, lineWidth: contrast == .increased ? Stroke.emphasis : Stroke.hairline))
        } else {
            #if compiler(>=6.2)
            if #available(macOS 26, iOS 26, *) {
                content.glassEffect(resolvedGlass, in: shape)
            } else {
                content.background(fallback, in: shape)
            }
            #else
            content.background(fallback, in: shape)
            #endif
        }
    }

    #if compiler(>=6.2)
    @available(macOS 26, iOS 26, *)
    private var resolvedGlass: Glass {
        switch emphasis {
        case .regular: .regular
        case .tinted(let tone): .regular.tint(tone.color.opacity(Fade.wash))
        case .interactive: .regular.interactive()
        case .interactiveTinted(let tone): .regular.tint(tone.color.opacity(Fade.wash)).interactive()
        }
    }
    #endif

    private var opaqueFill: AnyShapeStyle {
        switch emphasis {
        case .tinted(let tone), .interactiveTinted(let tone):
            AnyShapeStyle(Color(nsColor: .controlBackgroundColor).mix(with: tone.color, by: Fade.wash))
        case .regular, .interactive:
            AnyShapeStyle(Color(nsColor: .controlBackgroundColor))
        }
    }

    private var borderColor: Color {
        switch emphasis {
        case .tinted(let tone), .interactiveTinted(let tone): tone.color
        case .regular, .interactive: Color.secondary.opacity(contrast == .increased ? 1.0 : Fade.border)
        }
    }
}
```

### 2.3 Modifier Order, Containers & Morphing Rules

1. **Modifier order is mandatory:** Always apply `.font(...)` → `.foregroundStyle(...)` → `.padding(...)` → `.frame(...)` **before** `.abacusGlass(...)` / `.glassEffect(...)`.
2. **Shared sampling via `GlassEffectContainer`:** Adjacent glass controls (such as `UpdateIndicator` + `HealthFooter`, or Kanban toolbar pills) must live inside one `GlassEffectContainer(spacing:)` whose `spacing` matches the inner stack's spacing token (`Space.xxs`, `Space.sm`, or `Space.md`).
3. **Interactive restriction:** `.interactive()` is applied **only** to `Button`, `Toggle`, and focusable controls — never to static HUD badges (`DomainScreen` progress pill, `KanbanView` refusal banner).
4. **Morphing (`glassEffectID` & `glassEffectUnion`):**
   - When `UpdateIndicator` transitions between `.available`, `.deferred`, and `.relaunchNeeded`, attach `.glassEffectID("sidebar.update", in: footerNamespace)` only when `!reduceMotion`.
   - When `HealthFooter` and `UpdateIndicator` dock together in a narrow sidebar (`Layout.sidebar.min == 200`), optionally union their container edge via `.glassEffectUnion(id: "sidebar.footer", namespace: footerNamespace)` (available on macOS 26+).

---

## 3. Reduce Transparency, Reduce Motion & Increase Contrast Matrix

Every glass or translucent surface in Abacus must honor all four macOS system accessibility preferences simultaneously:

| System Preference | SwiftUI Environment Key | Required Behavior in `AbacusUI` |
|---|---|---|
| **Reduce Transparency** | `\.accessibilityReduceTransparency` | Bypass `.glassEffect()` and `.ultraThinMaterial`/`.bar` completely. Substitute opaque `.windowBackgroundColor` / `.controlBackgroundColor` with a `Stroke.hairline` separator. |
| **Increase Contrast** | `\.colorSchemeContrast` (`.increased`) | Bypass translucency; render `Stroke.emphasis` (`2 pt`) outlines on cards (`cardOutline`), panels, rate-limit gauges, and focused controls; increase secondary label opacity to full `.primary` on small `canvasDetail` / `rowDetail` badges. |
| **Reduce Motion** | `\.accessibilityReduceMotion` | Existing `Motion.swift` rule (`animation = nil`). Additionally: disable `glassEffectID` morphing (swap to instant state updates or `.opacity` cross-fade only), suppress `TimelineView` decorative pulsing, and keep `ExpiryCountdown` numeric text updates static without spring bounce. |
| **Differentiate Without Color** | `\.accessibilityDifferentiateWithoutColor` | Reinforce every `Tone`-colored indicator (`HealthLevel`, `LimitGauge`, `ContextBar`, `GraphCanvas` cycle/chain strokes) with distinct iconography, line dash patterns (`Stroke.dash` for implied edges, double-stroke/bold outline for cycles), and explicit text labels (`OK`, `WARN`, `CRIT`). |

---

## 4. VoiceOver Rotors Architecture

VoiceOver on macOS (`VO+U` / `VO+Command+Left/Right` rotor switching) must let blind and low-vision engineers jump straight to actionable anomalies without traversing hundreds of nominal items.

### 4.1 Task Kanban Rotor (`KanbanView`, `WorkViews.swift:7-122`)

Attach four custom rotors to the `KanbanView` container using `.accessibilityRotor(_:entries:)`:

| Rotor Label | Predicate over `KanbanReport` | Target Anchor & Spoken Entry Label |
|---|---|---|
| **`Columns`** | Every `KanbanColumn` in `r.columns` | Scrolls horizontally to column; speaks `"\(Sanitize.line(col.title)), \(col.count) tasks, \(col.blocked ?? 0) blocked"`. |
| **`Blocked Tasks`** | Cards where `card.blocked == true` | Jumps directly to card `id`; speaks `A11y.card(card)`. |
| **`Ready Tasks`** | Cards where `card.ready == true` | Jumps directly to card `id`; speaks `A11y.card(card)`. |
| **`Urgent (P0–P1)`** | Cards where `card.priority <= 1` | Jumps directly to card `id`; speaks `"P\(card.priority), \(Sanitize.line(card.title)), \(col.title)"`. |

**Non-drag VoiceOver & Keyboard Status Moves (Critical Gap Fix):**
When `report.group == "status"`, attach `.accessibilityAction(named:)` items to every `KanbanCardView` for each valid destination column computed through `KanbanMove.verdict(id: card.id, from: col.key, to: targetCol.key)`:
- Valid targets (`case .change(let change)`) expose actions such as `"Move to In progress (review first)"`, `"Close task (review first)"`, or `"Reopen task (review first)"` — invoking `Task { await model.write.start(change) }` so VoiceOver users get the exact same Plan-Confirm-Apply sheet as mouse drag-and-drop.
- Refused transitions (`case .refused`, e.g., closed → blocked) are omitted from the action list rather than failing after selection.
- Replace raw `.onTapGesture` on `KanbanCardView` (`WorkViews.swift:66-67`) with a focusable `Button` / `.focusable()` action wrapper so `Return` opens the task (`model.reveal(task: card.id)`), `Space` selects, and `VO+Shift+M` opens the card's Move / Change context menu.

### 4.2 Dependency Graph Rotor (`GraphView` / `GraphCanvas`, `GraphLayout.swift` & `WorkViews.swift:124-213`)

`GraphCanvas` already provides `.accessibilityRepresentation` (`WorkViews.swift:204-211`) as a flat `List(layout.nodes)`. Upgrade that representation into a structured graph navigator:

1. **Enriched per-node spoken summary (`A11y.node(_:)` + edge topology):**
   Extend `A11y` with `A11y.nodeWithEdges(_ node: GraphNode, edges: [GraphEdge], nodesByID: [String: GraphNode]) -> String` so VoiceOver announces:
   - `"Fix token refresh, ac-14, In progress, priority 1, on the critical chain, layer 2, waits for 1 task (ac-10), blocks 3 tasks"`
   - Include custom actions per node:
     - `"Open task in Tasks"` → `model.reveal(task: n.id)`
     - `"Focus graph around this task"` → sets `model.selectedTaskIDs = [n.id]; model.graphWhole = false`
     - `"Jump to blocker <id>"` / `"Jump to blocked task <id>"` → shifts `@AccessibilityFocusState` to the connected `GraphNode.id` in the representation list.
2. **Custom VoiceOver Rotors on `GraphCanvas`:**
   - **`Critical Chain`**: filters `layout.nodes.filter { $0.onChain == true }` ordered by `(layer, order)`.
   - **`Dependency Cycles`**: filters `layout.nodes.filter { $0.inCycle == true }`, reading cycle membership from `r.cycles`.
   - **`Bottlenecks`**: filters `layout.nodes.filter { $0.bottleneck == true }`.
   - **`Layers`**: groups jump points at the first node of each normalized `layer` (`Layer 1 of N`).
3. **Keyboard traversal on `GraphCanvas` (non-VoiceOver Full Keyboard Access):**
   Bind `@FocusState private var focusedNodeID: String?` with `.onKeyPress`:
   - `LeftArrow` / `RightArrow`: move between adjacent `GraphLayout` layers (preferring connected upstream/downstream neighbor along `edges`, falling back to nearest `midY` in `layer ± 1`).
   - `UpArrow` / `DownArrow`: move `order ± 1` within the same layer.
   - `Return`: invoke `model.reveal(task: id)`.

### 4.3 Agent Gauges & Fleet Rotor (`AgentsView`, `FactoryView`, `DomainViews.swift`)

1. **Custom Rotors on `AgentsView`:**
   - **`Rate Limits`**: iterates each `LimitGauge` across `r.rateLimits`, speaking `A11y.gauge(title, pct: pct, stale: stale)` plus reset time (`TimeText.resets`).
   - **`High Usage (≥85%)`**: jumps immediately to any `LimitGauge` or `Agent.contextPct` where `Tone.usage(pct) == .danger`.
   - **`Needs Attention`**: jumps to agents with `state == .waiting || state == .error`.
2. **Custom Rotors on `FactoryView`:**
   - **`Needs You / Blocked`**: iterates `FactorySnapshot.attention` ordered by `attentionPriority` (`needs-input`, `stalled`, `failed`, `blocked`, `quota`).
   - **`Host Lanes`**: jumps between `FactoryHostLane` headers (`lane.host`, active/blocked/stalled counts, quota summary).
3. **Audio Graphs (`AXChartDescriptorRepresentable`) for Swift Charts:**
   - `AgentInspector` (`DomainViews.swift:311-319`): implement `AXChartDescriptorRepresentable` on the `turnTokens` sparkline (`Chart`) so VoiceOver users can play the macOS Audio Graph sonification across turns (`X`: Turn index `1...N`, `Y`: Tokens `0...max`) in addition to the summary `A11y.sparkline(turns)`.
   - `InsightsView` (`WorkViews.swift:344-354`): add `AXChartDescriptorRepresentable` to `metricChart` (Critical path & Bottlenecks bar charts) with categorical X/Y axes naming each sanitized task ID and score.

---

## 5. Keyboard-Only Plan-Confirm-Apply Flow (`WriteFlow` + `WriteSheet` + `AbacusCommands`)

Every state-changing operation in Abacus passes through `WriteFlow` (`editing → planning → review(WritePlan) → applying(WritePlan) → finished(Result)`). The entire lifecycle MUST be operable with **zero pointer input** under macOS Full Keyboard Access and VoiceOver.

### 5.1 Keyboard State Machine & Focus Contract

```
[Trigger via AbacusCommands]
  ⇧⌘N (New Task) | ⌥⌘N (New Board Post) | ⇧⌘M (Mark) → ⇧⌘B (Bulk) | Task > Change Selected Task
        │
        ▼
┌─────────────────────────────────────────────────────────────────────────┐
│ Phase: .editing (`WriteSheet.editor`)                                   │
│ • Focus lands automatically on first editable field via @FocusState     │
│ • Tab / Shift-Tab cycles all fields (Project, Title, Priority, etc.)    │
│ • Validation errors (`flow.formProblem`) announce via                   │
│   AccessibilityNotification.Announcement and move focus to invalid row  │
│ • Return (`defaultAction`) → `flow.preview()` | Esc → `flow.dismiss()`  │
└─────────────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────────────┐
│ Phase: .planning                                                        │
│ • VoiceOver announces "Preparing the change. Nothing is written yet."   │
│ • Esc cancels and returns focus to invoking control in main window      │
└─────────────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────────────┐
│ Phase: .review(WritePlan) (`WriteSheet.review`)                         │
│ • @AccessibilityFocusState moves to "What will change" heading          │
│ • If `p.change.isDangerous`, `DangerNotice` precedes heading & speaks   │
│   first with `.accessibilityAddTraits(.isHeader)`                       │
│ • ScrollView is keyboard-focusable (`ScrollViewReader` + Space /        │
│   PageDown / DownArrow / End key handlers) so non-mouse users reach     │
│   the bottom sentinel cleanly even when Details is expanded             │
│ • When bottom sentinel fires `flow.markReviewed()`:                     │
│   - Post `AccessibilityNotification.Announcement("End of plan reached.  │
│     Apply is now enabled.")`                                            │
│ • ExpiryCountdown: announces at 60s remaining ("Plan expires in 1 min") │
│   and transitions automatically to `.finished(.replan)` at 0s           │
│ • `Return` (`defaultAction`) fires `flow.confirm()` ONLY when           │
│   `flow.canConfirm == true`; `Esc` (`cancelAction`) calls               │
│   `flow.dismiss()` (which sends `plan.cancel`)                          │
└─────────────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────────────┐
│ Phase: .applying(WritePlan)                                             │
│ • `.interactiveDismissDisabled(true)` blocks Esc / sheet swipe          │
│ • VoiceOver announces "Applying change. Do not close the app."          │
└─────────────────────────────────────────────────────────────────────────┘
        │
        ▼
┌─────────────────────────────────────────────────────────────────────────┐
│ Phase: .finished(Result) (`WriteSheet.finished`)                        │
│ • @AccessibilityFocusState moves to result headline ("Done",            │
│   "Nothing was changed", "Result unknown", etc.)                        │
│ • `.replan`: `Return` triggers `flow.replan()` ("Re-plan"), `Esc` Close │
│ • `.unknown` / `.mismatch`: ONLY "Refresh" (`Return`), never Retry      │
│ • On dismiss, keyboard focus restores to the triggering task row/button │
└─────────────────────────────────────────────────────────────────────────┘
```

### 5.2 Keyboard Navigation Enhancements in `AbacusCommands` & Views

- **Zero shortcut collisions:** All additions must be registered in `Shortcuts` (`RootView.swift:395-439`) and stay disjoint from `Shortcuts.reserved` (verified by `AbacusUITests`).
- **Scroll-to-end keyboard guarantee in `WriteSheet.review`:** Wrap the `ScrollView` in a `ScrollViewReader`, attach `.focusable()` + `.onKeyPress(keys: [.downArrow, .pageDown, .end, .space])` that advances the scroll target to an explicit `"plan.end"` anchor ID, ensuring keyboard users never stall on macOS when a `ScrollView` contains non-focusable `Text` views.
- **VoiceOver `Details` disclosure:** When the user expands `DisclosureGroup("Details")` (`WriteSheets.swift:158-174`) before reaching the bottom, keep the bottom sentinel **after** the `DisclosureGroup` so expanded commands are still reviewed before Apply unlocks; if already reviewed, expanding Details does not regress `reviewedAll`.
- **Single-key modal safety:** Never bind bare single-character shortcuts (`a`, `c`, `d`) inside `WriteSheet` where text fields or copyable code blocks are active; keep `Return` (`defaultAction`) and `Escape` (`cancelAction`) as the sole sheet-level triggers.

---

## 6. Dynamic Type & High-Contrast Token / Rate-Limit Gauges

### 6.1 Dynamic Type Scaling Audit

`Sources/AbacusUI/Design/Typography.swift` already bases every SwiftUI font token (`.hero`, `.metric`, `.cardTitle`, `.sectionTitle`, `.rowTitle`, `.rowDetail`, `.footer`, `.code`, `.codeCaption`, `.codeBlock`, `.codeFooter`, `.counter`, `.canvasTitle`, `.canvasDetail`) on Dynamic Type text styles — zero fixed point sizes. Three areas require explicit scaling work to complete full Dynamic Type compliance:

1. **AppKit `TasksTable` (`TasksTable.swift:208, 387-436`):**
   - Replace static `NSFont.systemFont(ofSize: NSFont.systemFontSize)` and `monospacedSystemFont` with `NSFont.preferredFont(forTextStyle: .body)` and `NSFont.monospacedSystemFont(ofSize: NSFont.preferredFont(forTextStyle: .callout).pointSize, weight: .regular)`.
   - Compute `rowHeight` dynamically from `ceil(bodyFont.boundingRectForFont.height) + 8` (minimum `24 pt`) and observe `NSApplication.didChangeScreenParametersNotification` / SwiftUI `@Environment(\.dynamicTypeSize)` in `TasksTable.updateNSView` to update `table.rowHeight` and invalidate visible cell frames.
2. **Scaled metrics for fixed UI containers (`Tokens.swift`):**
   - Use `@ScaledMetric(relativeTo: .body)` for `IconSize.slot` (`20 pt`), `IconSize.tableMark` (`24 pt`), `Layout.gaugeCard` (`190 pt` → scales up to `260 pt` at accessibility sizes), and `RowMetrics.sparkline` (`44 pt`).
   - In `GraphLayout` (`GraphLayout.swift:12-30`), pass a `scale: CGFloat` derived from `@ScaledMetric(relativeTo: .callout)` so `nodeSize` (`190×52`), `titleHeight`, and `subtitleHeight` expand proportionally without clipping task titles or IDs.
3. **Adaptive layout reflow at large text sizes (`@Environment(\.dynamicTypeSize)`):**
   - When `dynamicTypeSize.isAccessibilitySize`:
     - `HostStrip` (`DomainViews.swift:196-206`): switch from horizontal `HStack(spacing: Space.xl)` to a wrapping `LazyVGrid` / `VStack` so CPU, Memory, Load, and Token rate never truncate off-screen.
     - `InsightsView.counts` (`WorkViews.swift:318-323`): switch the 7-column `GridRow` to a 2- or 3-column `LazyVGrid`.
     - `StatusBar` (`RootView.swift:329-346`): allow `ViewThatFits` to prioritize `Demo data` + `engineNote` + `Reconnect` while abbreviating `"Refreshes every 30 seconds"` to `"30s poll"`.

### 6.2 High-Contrast Token & Rate-Limit Gauges (`LimitGauge`, `ContextBar`, `HostStrip`)

Rate-limit gauges (`5 hours`, `7 days`) and agent context bars (`ContextBar`) carry urgent operational signals (`Tone.usage(pct)`: `<60%` `.success`, `60–84%` `.warning`, `≥85%` `.danger`). Under macOS **Increase Contrast** and **Differentiate Without Color**, color-only capacity fills are insufficient:

| Usage Band | Semantic Tone | Required Non-Color Signal | Contrast Target |
|---|---|---|---|
| **Normal (`0–59%`)** | `.success` (`.green`) | Plain capacity bar + numeric `%` (`monospacedDigit`) | ≥ 3:1 bar track vs fill; ≥ 4.5:1 label text |
| **Elevated (`60–84%`)** | `.warning` (`.orange`) | Leading `exclamationmark.triangle.fill` icon beside `%` label + explicit `"elevated"` in `A11y.gauge` | ≥ 4.5:1 text (never orange text on translucent orange wash) |
| **Critical (`≥85%`)** | `.danger` (`.red`) | Leading `exclamationmark.octagon.fill` icon + `Stroke.emphasis` card outline + `"near limit"` in `A11y.gauge` | ≥ 4.5:1 text; 2 pt border under Increase Contrast |
| **Stale (`l.stale == true`)** | `.warning` | **Do NOT rely on `.opacity(Fade.stale)` alone under Increase Contrast.** When `contrast == .increased`, keep opacity at `1.0`, draw a dashed border (`Stroke.dash`) around the gauge card, and keep the high-contrast `Pill("out of date", tone: .warning)` visible. | ≥ 4.5:1 text on `"out of date"` pill (already uses `.foregroundStyle(.primary)` in `StatusBadge.swift:31`!) |

**Token throughput (`HostStrip` & `AgentInspector`):**
- Always render `tokenRate` (`"\(Int(r)) per minute"`), `contextTokens / contextWindow`, and `costUsd` with `.monospacedDigit()` so live refreshes do not jitter horizontally.
- Under `colorSchemeContrast == .increased`, give `Gauge` and `ProgressView` tracks an explicit `.overlay(Capsule().stroke(Color.primary.opacity(Fade.border), lineWidth: Stroke.hairline))` so empty vs filled portions remain crisp against both light and dark backgrounds.

---

## 7. Menu Bar Doctor Status Item Accessibility (`AbacusMacApp.swift:141-184`)

The macOS `MenuBarExtra` displays:
```swift
Label("\(store.staleLeaseCount.map(String.init) ?? "–") / \(store.attentionRunCount.map(String.init) ?? "–")",
      systemImage: store.menuHealth?.symbol ?? (store.isDemo ? "checkmark.circle.fill" : "questionmark.circle"))
    .labelStyle(.titleAndIcon)
    .accessibilityLabel(HealthMenu.summary(store))
```

### Accessibility & macOS 26 Refinements
1. **Spoken clarity (`HealthMenu.summary`):** Already avoids reading the bare en-dash `"– / –"` by substituting `"Abacus, Doctor <status>, stale leases <count|unavailable>, runs needing attention <count|unavailable>"`. Extend this with `accessibilityValue` separating the dynamic counts from the static label `"Abacus Doctor"` so VoiceOver menu bar extra scanning (`VO+M+M`) announces the app name first, then live state.
2. **High-contrast menu bar rendering:** Menu bar icons render as monochrome templates in macOS 26 Liquid Glass menu bar chrome. Because color is stripped by the system menu bar template renderer, **distinct SF Symbols** (`checkmark.circle.fill` for `.ok`, `exclamationmark.circle.fill` for `.attention`/`.blocked`, `ellipsis.circle` for `.preparing`/`.setup`, `questionmark.circle` for unavailable) carry the entire visual state — never rely on colored menu bar dots alone.
3. **Menu style vs Window popover style:**
   - Keep `.menuBarExtraStyle(.menu)` as the default for maximum VoiceOver reliability, zero focus theft, instant keyboard navigation (`DownArrow` / type-select), and macOS 26 automatic Liquid Glass menu rendering.
   - Add a **Refresh Health Now** (`⌘R`) item and a **Copy Doctor Report** item directly inside `HealthMenu` so `--menu-bar-only` users can refresh or file diagnostics without opening a main window.
4. **Notification discipline:** Never post `AccessibilityNotification.Announcement` on background 30-second Doctor polls (`EngineStore.healthEvery`). Only announce health transitions when the user explicitly triggers Refresh or opens the Doctor screen.

---

## 8. Verification & Accessibility Acceptance Checklist

### Automated Headless Checks (for `AbacusUITests`)
- [ ] `A11y` unit tests cover `card`, `node`, `nodeWithEdges`, `graph`, `gauge` (normal / ≥85% / stale / nil), `context`, `sparkline`, `agent`, `task`, `treeRow`, and `HealthMenu.summary` with hostile Unicode/bidi/control characters stripped via `Sanitize`.
- [ ] `Shortcuts` collision test verifies zero duplicate signatures across `Shortcuts.all` + `Shortcuts.reserved`.
- [ ] `DesignTokenTests` verifies `abacusGlass` uses only `Tokens.swift` constants (no raw numbers) and degrades cleanly to opaque fills when `reduceTransparency` or `contrast == .increased`.
- [ ] `WriteFlow` tests verify `confirm()` is blocked while `reviewedAll == false`, `dismiss()` discards held plans via `plan.cancel`, and `.unknown` exposes refresh-only behavior.

### Manual macOS 26 Acceptance Pass (Accessibility Inspector & VoiceOver)
- [ ] **VoiceOver (`⌘F5`):** Traverse Tasks table, Tree, Kanban (including `Columns` / `Blocked Tasks` / `Ready Tasks` rotors and custom Move actions), Dependency Graph (`Critical Chain` / `Cycles` / `Bottlenecks` rotors + edge jumps), Agents (`Rate Limits` / `High Usage` rotors + sparkline Audio Graph), and Menu Bar Doctor (`VO+M+M`).
- [ ] **Keyboard-only (Full Keyboard Access ON, mouse unplugged):** Create a task (`⇧⌘N`), edit fields, press `Return` to review, scroll to end with `Space`/`PageDown`, hear Apply unlock, apply, and verify focus returns cleanly; test `Esc` cancellation and expired `Re-plan`.
- [ ] **Display Accommodations:** Verify Light, Dark, **Reduce Transparency**, **Increase Contrast**, **Reduce Motion**, **Differentiate Without Color**, and **Larger Text** on `TasksTable`, `GraphCanvas`, `RateLimitStrip`, `WriteSheet`, and `HealthFooter`.
