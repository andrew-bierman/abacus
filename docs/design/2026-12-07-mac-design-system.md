---
title: Mac app design system (tokens, components, migration) - Design
type: plan
date: 2026-12-07
execution: apps/mac/Sources/AbacusUI/Design, scripts/check-design-tokens.sh
status: built (token layer, components, every screen migrated, check in CI)
---

# Mac app design system

Owner feedback: the UI is fine, but spacing and similar details feel off. Cause: every view picked its own numbers. This plan
puts every number and color behind a small token layer and checks it in CI.

## Audit (before)

Counts are occurrences in `Sources/AbacusUI` (screens only; previews excluded).

| Area | What was found | Effect |
| --- | --- | --- |
| Spacing | `spacing:` 0, 2, 4, 6, 8, 10, 12, 16 and 20 all used for the same job (title over detail is 2 in six places, 4 in five) | Rows in different tabs have different rhythm |
| Padding | 4, 6, 8, 10, 12, 32; plus 17 implicit `.padding()` / `.padding(.horizontal)` (system 16) next to explicit 12 | Banners and tables inset differently; footer 12x6, status bar 12x4, count line 6 |
| Inset hack | `.padding(.horizontal, -16)` in Settings undoes the setup card's own padding | Fragile, misaligned with the cards below |
| Radii | 6, 8 (seven times) and 10 | Column (10) and its cards (8) are not concentric |
| Strokes | 1, 1.2, 2, 2.5 | Selected card 2, selected graph node 2.5 |
| Opacities | 0.08, 0.12, 0.14, 0.15, 0.25, 0.3, 0.5, 0.55 for washes and borders | Same idea at five strengths (graph node 0.14, notice 0.12, drop target 0.15) |
| Fonts | 80 text-style uses, plus two fixed `.system(size:)` on the graph (do not follow text size); `.subheadline.weight(.medium)` repeated as a row title, `.headline` for both section and row titles | Dynamic Type breaks on the graph; titles inconsistent |
| Colors | `.orange` 19, `.red` 14, `.green` 10, `.purple` 3 written inline; status-to-color switches in five places (task status, check status, health, onboarding, setup step) | Same state could get two colors; none were checked for contrast |
| Widths | Inspector 280/340/600 (tasks) vs 260/320/480 (agents); window minimum 960 although the agents table plus sidebar plus inspector needs about 970 | Clipping and horizontal scroll at the minimum window size |
| Fixed sizes | Icon slot 20, mark column 24, gauge 90, cards 190 and 120, field 180 written inline | Cannot be changed in one place |
| Animation | Kanban refusal uses a transition with no animation value; nothing checks Reduce Motion | |
| Repeated surfaces | Notice, error banner, danger notice, onboarding problem, code block, kanban card and column each hand-built `padding + background(RoundedRectangle)` | Eight copies of one idea, three radii |
| Empty/loading/error | `ContentUnavailableView` titles built per screen; loading is a spinner in three different forms | Different wording and layout per tab |

## Token layer

`Sources/AbacusUI/Design`:

- `Tokens.swift`: `Space` (4 pt grid, xxs to xxl), `Radius` (sm, card, panel), `Stroke`, `Fade` (opacities), `IconSize`, `RowMetrics`,
  `Layout` (window, sidebar, inspector, field and sheet widths), `GraphMetrics`.
- `Typography.swift`: semantic `Font` roles (`hero`, `metric`, `cardTitle`, `sectionTitle`, `rowTitle`, `rowDetail`, `footer`, `code...`)
  built on Dynamic Type text styles, never on point sizes.
- `Tone.swift`: `Tone` (neutral, accent, success, warning, danger, demo) mapped once to system semantic colors, which adapt to light,
  dark and Increase Contrast. The mapping from task status, check status, health level and onboarding status to a tone is here too.
  A tone always travels with a symbol or a word.
- `Motion.swift`: `Motion` durations and `.motion(_:value:)`, which is `.animation` that honors Reduce Motion.
- Components: `Panel` (`.panel(.neutral | .danger | .code | .card | .column)`, `.cardOutline`), `SectionHeader`, `StatusBadge`, `Pill`,
  `EmptyState`, `LoadingState`, `KeyValueRow`, `RowContainer`, and the modifiers `.footerBar()`, `.screenInset()`, `.filterField()`,
  `.rowDetail()`.

Native first: `Form`, `LabeledContent`, `Table`, `List`, `GroupBox`, `ContentUnavailableView`, `Gauge`, materials (`.bar`) and system
controls stay. The components only remove repeated hand-built surfaces.

## Enforcement

`scripts/check-design-tokens.sh` (in `make check` and `make mac-test`, so in CI) fails on a raw `.padding(<n>)`, implicit `.padding()`,
`spacing: <n>`, fixed `.frame` sizes, `cornerRadius`, `lineWidth`, `.opacity(<n>)`, `.font(.system(...))`, hex or named colors, and bare
`.animation` or `withAnimation`, in `AbacusUI` outside the token files. A line may carry `// design-token-ok: <reason>`.
While screens migrated, a baseline file listed the files not yet done; it is gone now that every screen passes.

## Migration

1. Token layer, components, script, this document (no screen changes).
2. Shell: sidebar, footers, toolbar, shared frame (`DomainScreen`, notices), Welcome, Settings.
3. Tasks (list, tree, inspector), Kanban, Graph, Insights, History, Search.
4. Board, Leases, Queues, Agents, Doctor, change sheets; the baseline file is deleted.

Owner-visible fixes along the way: one panel padding for notices, banners and code blocks; one screen inset; the sidebar footer
and the status bar share a height; count lines are footer bars; one inspector width; agent state shows its tone; the graph
uses Dynamic Type fonts and the same radii and strokes as the cards; drop targets and the kanban refusal animate with Reduce
Motion honored; window minimum 1080 x 600.

Verification: `swift test` (token and layout tests), previews of every component, screenshots on the Mac mini before and after.
