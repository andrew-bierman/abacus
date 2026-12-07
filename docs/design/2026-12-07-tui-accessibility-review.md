---
title: TUI accessibility review
type: findings
date: 2026-12-07
execution: none
status: done
---

# TUI accessibility review

Roadmap item T3. Checked on the code at 0.15.0 plus the contrast fix below. Everything was run with `abacus tui --demo` (invented data) in tmux at 80x24 and 120x36, with `NO_COLOR=1 ABACUS_ASCII=1`, and by test.

## What was checked

| Area | How | Result |
|---|---|---|
| `NO_COLOR` | Rendered every tab, the Kanban and Graph views and the help overlay with `NO_COLOR=1`; existing tests (`TestNoColorProfileEmitsNoEscapes`, `TestEnvNoColorWinsOverForcedColor`) | No escape sequences. State never depends on color: badges become `(held)`, `(stalled)`, the active tab and the active Tasks view are `[bracketed]`, the cursor row starts with a marker. |
| ASCII fallback | `ABACUS_ASCII=1` (and `TERM=dumb`, `LANG=C` by the existing tests) | Borders, status marks, bars, cursor and the spinner are ASCII. Columns still line up (`TestAsciiKeepsAlignment`). |
| Focus without color | Looked for the focused panel and the selected row on all five tabs and the Tasks views | The focused panel's title carries `▸` (`>` in ASCII) next to a brighter border; the selected row carries the same marker on every list. No view was found that shows focus by color alone. |
| Width-bounded layout | 80x24 and 120x36 captures: no line is wider than the terminal, none wraps; `TestEveryTabRendersWithinEverySize` renders every tab at every size | Pass. Below the minimum size the body is replaced by a "terminal too small" note and the header and footer stay. |
| Contrast | WCAG 2.x contrast ratio of every text color against white (light) and `#0d1117` (dark), in truecolor and in the 256-color palette (against white and black) | Truecolor passes 4.5:1 everywhere (lowest: warn on light 4.87, teal on light 4.93). Three 256-color light entries fell short; fixed, see below. |
| Muted text | Muted on light 6.39:1, on dark 6.15:1. On a 16-color terminal muted text is drawn faint in the default color instead of ANSI 8, which can equal the background there. | Pass. |
| Selected row | The fill is not text and is marked with `▸` and bold; the row is drawn from plain cells so text on it is the default foreground (7.2:1 dark, 8.5:1 light, truecolor). | Pass. |
| Reduced motion | Read the code: the only animation is the loading spinner (a frame every 100 ms, a `\|/-` bar in ASCII), shown only while a read is in flight; the screen is otherwise static between refreshes | No setting turns it off. Not fixed: see "Not changed". |
| Linear alternative | `abacus tasks list`, `leases`, `queues`, `agents`, `board`, `status` and `doctor` print plain one-line-per-item text; every one takes `--json` (typed, versioned) | Present. This is the recommended path for a screen reader or a braille display; the full-screen cockpit is a second choice. |
| Screen readers | Not tried. No screen reader (VoiceOver with a terminal, NVDA or Orca) was run for this review, and none can be driven from the automation used here. | Open: see below. |

## Fixed

256-color light-background entries below 4.5:1 on white (they are the colors used by terminals that report 256 colors and a light background):

| Role | Was | Now | Ratio |
|---|---|---|---|
| warn (also the badge fill) | 136 (3.34) | 130 | 4.71 |
| teal tint | 30 (4.36) | 23 | 7.49 |
| magenta tint | 169 (3.42) | 162 | 4.95 |

`TestTextColorsMeetContrastAA` now fails if any role in `internal/tui/theme.go` drops under 4.5:1 on white or near-black in truecolor or the 256-color palette. The 16-color entries are not tested: the terminal chooses their actual colors.

## Not changed

- **Screen readers.** A full-screen TUI redraws the whole screen, so a screen reader announces changes unpredictably or not at all; this is a property of the interface, not a bug to fix here. The linear CLI commands above are the supported accessible path. A real trial on at least two screen readers is still to do, by a person who uses one.
- **Reduced motion.** The spinner is the only motion and it is brief. A `ABACUS_REDUCE_MOTION` switch (static `...` instead of the spinner) would be a small change if someone needs it; none was added without a request.
- **`--plain` / `ABACUS_PLAIN`.** Not added: `NO_COLOR` plus `ABACUS_ASCII=1` already give a color-free ASCII screen, and the CLI is the linear form.
- **Mouse.** The mouse is optional and never the only way to do anything (see docs/tui.md).
