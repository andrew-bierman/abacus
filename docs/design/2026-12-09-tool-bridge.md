---
title: Tool bridge - reach every bundled tool through abacus
type: plan
date: 2026-12-09
execution: none
status: done
---

# Tool bridge

Owner request: "abacus cli / skill should provide wrapper so that agents can use underlying tools but not a ton of maintenance from our end. our tools have their own CLIs. abacus is the bridge." Abacus wraps a curated subset (tasks create/update, leases, queues, board post). Everything else of a bundled tool's CLI had no supported way in. The bridge is a thin pass-through, not a re-implementation, so it never goes stale: the tool's own `--help` is the reference.

## Commands

| Command | What it does |
| --- | --- |
| `abacus tool list [--json]` | Each tool: name, built-in or external, version, state, which copy is in use (built-in or the path) and what it is for. |
| `abacus tool NAME [--project NAME \| --tracker DIR] [--] ARGS...` | Runs the tool with ARGS exactly as given. |
| `abacus skill show \| path \| install` | The agent skill (below). |

NAME is `bd`, `beads-lease`, `lambe`, `board`, `abtop` or `rex` (Rex is external: abacus does not carry it).

**No short aliases** (`abacus bd ...`). `board` and `rex` already mean abacus's curated commands, so aliases would be inconsistent; one verb is also easier for an agent to find. Revisit only if people ask.

## Pass-through rules

- stdin, stdout, stderr and the exit code pass through unchanged. When abacus's own streams are a terminal or a pipe the tool gets them directly (colors, prompts, `abtop`'s full screen still work). A tool ended by a signal exits 128+n. Abacus's own refusals exit 1 or 2 as everywhere else.
- Arguments are not parsed. The only exception is the abacus flags `--project` and `--tracker` **before** the tool's first argument (`--` ends them); after that they belong to the tool. `--help` is the tool's own help (`tool NAME --help` is never intercepted).
- Abacus adds only what it already computes for that tool, reusing each module's own resolution (`core.Bridger`, one small method per module; no second copy of the rules):

| Tool | Added |
| --- | --- |
| bd | `-C DIR` for the chosen project, else the tracker abacus resolves (setting, then the working directory); inherited `BEADS_*`/`BD_*` dropped; `BEADS_ACTOR` default |
| beads-lease | `BEADS_ACTOR` default (the hub is shared; no project) |
| lambe | `LAMBE_CONFIG` (the Queues config abacus uses, or the project's `.lambe/config.yaml`), `LAMBE_STATE_DIR` |
| board | `--url` of the board abacus uses; the same allowlisted environment as every Board read (a token only reaches an https or local board) |
| abtop, rex | nothing (rex gets its usual trimmed environment) |

`--project`/`--tracker` on a tool with no per-project state is refused with the reason, never ignored. The bundled tools stay first on `PATH` and telemetry stays off, as for every abacus-run tool.

## Safety policy

- The bridge is the explicit escape hatch for agents. It **bypasses abacus's confirm and `--dry-run` guards**: it asks nothing, plans nothing, and refuses nothing the tool itself allows. The curated commands keep their guards; the skill says to use them first.
- Never ambiguous when global: with no `--project`, no `--tracker`, no tracker in the working directory and no `tracker_dir`, `tool bd` with several projects found fails with `which project? use --project NAME (one of: ...)`; with one project found it uses it; with none it says so. A help or version request needs no tracker and always works, as do tools with no tracker scope (`lambe --help`).
- Abacus never prints secrets: it prints no environment and adds none; the tool's own output is the tool's.
- Demo mode refuses `tool NAME ...` (nothing real may run); `tool list` and `skill` are unaffected.
- Windows: native Windows is not supported (see `docs/platforms.md`); under WSL2 the Linux build behaves as above.

## Your own copy of a tool

Order for every tool: `ABACUS_*_BIN` environment variable, then the global setting `bd_path`, `beads_lease_path`, `lambe_path`, `board_path`, `abtop_path`, `rex_path`, then the built-in copy. Settings are global-level only, so a cloned repository cannot choose a program for you. Abacus's own reads, the TUI, `serve` and the bridge all take the binary from the same place (`app.toolBin`), so they cannot disagree.

A different version is never refused. If the copy in use is not the same major.minor as the built-in (tested) version, `tool list` and Doctor's tool line carry one calm line, `untested version: abacus may misread task data`; it is information, not a failing check. Development builds have no built-in version, so they print no note.

## Agent skill

`skills/abacus/SKILL.md` is short and durable: what abacus is, run `status/tasks/leases/queues --json`, use the curated commands first, reach everything else with `abacus tool NAME --help`. Nothing from the tools' help is copied into it. It is embedded in the binary (`skills.Abacus`, `go:embed`) so it always matches the version. `abacus skill show` prints it, `path` prints where `install` writes (`~/.claude/skills/abacus/SKILL.md` and `~/.agents/skills/abacus/SKILL.md`), and `install` writes both only after confirmation (`--yes`, `--dry-run`), never over a link or a SKILL.md that is not abacus's. A test fails when the skill names a command that `abacus` help does not list.

## Not done

- Aliases (above). Per-lease or per-queue project scoping (tool limits, see the scope matrix). A deny-list of dangerous subcommands: the owner wants the escape hatch whole.
