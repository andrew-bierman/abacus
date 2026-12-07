---
title: Polish pass 1 - backlog
type: findings
date: 2026-12-03
execution: none
status: open
---

# Polish pass 1: what was found and not fixed

Found by exercising v0.10.0 (`--demo`, tmux at 50x20, 80x24, 100x30, 140x40; empty HOME; `NO_COLOR`; `TERM=dumb`; every `--help`; error paths). Size: S under an hour, M a day, L several days.

| # | Severity | Finding | Repro | Suggested fix | Size | State |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | medium | No fallback for non-UTF-8 or dumb terminals: box drawing and the marks (`○ ◐ ● ◇ ▰ ↻ ⊘`) are always emitted | `LANG=C TERM=dumb abacus tui --demo` | An ASCII theme chosen from the locale and `TERM`: `+-|` borders, `o / @ * <>` marks, `#=` bars | L | fixed (v0.12.0, ASCII theme) |
| 2 | medium | In a dev build with no tracker, a Tasks tab says only "Tasks need a tracker." with no next step (release builds say "run abacus setup") | empty HOME, `abacus tui -tab tasks` | Name the dev-build step ("make build") or hide the line | S | fixed (dev-build sentence names `make build`) |
| 3 | medium | Footer on a 40-column form or confirm screen cuts `ctrl+c quit` (the screen's own keys fill it) | `abacus tui`, `n` on Tasks at 40 columns | Rank the quit hint above the second and later own keys, or drop `esc back` there | S | fixed |
| 4 | low | Board, Leases, Queues and Agents panels stop at their content, leaving empty rows at 100x30 and up; Tasks fills the body | any of those tabs at 100x30 | Stretch the panels the way Tasks does | M | fixed (panels fill the body) |
| 5 | low | Verb help is mixed: some commands print Go-flag text ("Usage of leases:", single-dash `-demo`, no description), others a custom `usage:` block | `abacus leases --help` | Give every command a `subHelp` entry with `--` flags and one description line | M | fixed |
| 6 | low | `tasks`, `leases`, etc. with a bad flag print the flag list but not the one-line purpose; `tui --help` lists `-json`, which the TUI ignores | `abacus tui --help` | Same as 5; drop the flag for `tui` | S | fixed |
| 7 | low | Plain output shows raw ids (`in_progress`) where search and the TUI say "in progress" | `abacus tasks list --demo`, `abacus search --demo lease` | Pick one wording for text output; keep ids in JSON | S | fixed |
| 8 | low | Three progress-bar styles for the same ratio: `▰▱▱▱` in the list, `██░░` in the detail, `▒█▓░·` in Insights (the last has no legend) | Tasks list, detail, Insights | One bar style; a legend line for the Insights strip | S | fixed (`▰▱` for ratios; the Insights counts line is the strip's legend) |
| 9 | low | The monitor footer uses `j/k move  r refresh` (two spaces), the TUI uses `key desc · key desc` | `abacus monitor --demo` | Share the footer renderer | S | fixed |
| 10 | low | At 50 columns Insights shows "+2" for "unblocks 2" with no label | Insights at 50x20 | Use "u2" with a legend entry, or keep the word and drop the column | S | fixed (`u2`, explained in the `?` notes) |
| 11 | low | `abacus` with no arguments prints usage on stderr and exits 2 (some tools exit 0 on stdout) | `abacus; echo $?` | Decide and document; keep 2 if scripts depend on it | S | fixed: usage on stdout, exit 0 for no arguments and help; unknown commands keep 2 |
| 12 | low | The 80-column Tasks footer drops `v view` (cut by the ellipsis) although views are a main feature | Tasks at 80x24 | Move `v view` before `s/S sort` | S | fixed |
| 13 | low | The mac fixture `apps/mac/Tests/AbacusKitTests/Fixtures/serve/demo-reads.golden` still says "1 cycles" (it is a recorded transcript outside the drift check) | `grep "1 cycles"` there | Re-record it with the serve golden tool | S | fixed (transcript says "1 cycle") |

Not checked: a release (embedded-tools) build's first-run screens, because this pass built the dev binary only; the header health indicator in screenshots (demo mode shows none, and showing one would change behavior).
