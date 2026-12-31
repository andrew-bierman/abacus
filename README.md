<div align="center">

<img src="docs/images/abacus-logo.png" alt="Abacus app icon: a rainbow abacus mascot" width="140">

# Abacus

**See every agent, every task, every repo. One window.**

[![CI](https://github.com/andrew-bierman/abacus/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/andrew-bierman/abacus/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/andrew-bierman/abacus)](https://github.com/andrew-bierman/abacus/releases/latest)
[![License: GPL-3.0-or-later](https://img.shields.io/badge/license-GPL--3.0--or--later-blue.svg)](LICENSE)

</div>

Abacus is a terminal and Mac cockpit for coding agents and the work they share. Built for developers running multiple coding agents across one or more repositories, it shows which [Beads](https://github.com/gastownhall/beads) tasks are ready, where work is blocked, and which agents are on it, then follows leases, queues and Board conversations from the same window.

[Website](https://andrew-bierman.github.io/abacus/) · [Install](#install) · [Connect a workspace](#connect-a-workspace) · [Read the docs](docs/README.md) · [Roadmap](docs/ROADMAP.md) · [See what changed](CHANGELOG.md)

## Why Abacus

- **One window, every repo.** Global mode finds the Beads trackers across your projects and brings them together. It creates nothing in your repos. Prefer one window per project? That works too.
- **Know who is on what.** Running agents, their rate limits, and who holds which task lease—live across local and multi-host Rex and Lambe peers.
- **Terminal or Mac.** The same data in a fast TUI, a plain-text CLI with `--json`, and a native app.
- **Plays well with Rex.** Lay the cockpit out as tabs and see blocked, working or idle in the tab header.

![Abacus Tasks tab in list view: a tree of epics and child tasks with status, priority and dependency columns, and the selected epic's detail on the right](docs/images/abacus-tasks.png)

## A quick tour

Every screen below is the built-in demo (`abacus tui --demo`): invented data, nothing from a real machine.

| | |
| --- | --- |
| ![Tasks Kanban view with Open, In progress, Blocked and Deferred columns](docs/images/abacus-kanban.png)<br>**Kanban**: tasks by status, priority or type. | ![Tasks Graph view: a task and the task it blocks, with the longest chain and a dependency cycle listed beside it](docs/images/abacus-graph.png)<br>**Graph**: what blocks what, and the longest chain. |
| ![Tasks Insights view: next picks, blockers to clear, bottlenecks and the longest chain](docs/images/abacus-insights.png)<br>**Insights**: what to pick up next and what is in the way. | ![Board tab: channels, recent threads and open tasks, with the selected thread shown in full](docs/images/abacus-board.png)<br>**Board**: the message board your agents talk on. |
| ![Leases tab: two held leases, one stale and one free, with the selected lease's holder and expiry](docs/images/abacus-leases.png)<br>**Leases**: who holds which task, and for how long. | ![Queues tab: runs by phase, the queue and the runs that need attention](docs/images/abacus-queues.png)<br>**Queues**: runs in flight and the ones that need you. |
| ![Agents tab: rate limits, six coding agents with their state and the selected agent's detail](docs/images/abacus-agents.png)<br>**Agents**: every running coding agent and its rate limits. | ![abacus monitor: host load, rate limits and a row per agent with context gauges and token sparklines](docs/images/abacus-monitor.png)<br>**Monitor**: `abacus monitor`, a full-screen live view. |
| ![Doctor, the health check in Settings, opened with D](docs/images/abacus-doctor.png)<br>**Doctor**: press `D` for the setup check (Settings > Doctor) (a header indicator shows it when something needs attention). | ![Output of abacus tasks list --demo: one line per task](docs/images/abacus-cli-tasks.png)<br>**CLI**: the same data as plain text or `--json`. |

![Output of abacus agents --demo: one line per agent, the rate limits and an orphaned port](docs/images/abacus-cli-agents.png)

## Install

**Terminal app** (macOS and Linux). Homebrew:

```sh
brew install andrew-bierman/tap/abacus
```

Or the installer, which verifies the release checksum and puts `abacus` in `~/.local/bin` ([read it first](scripts/install.sh) if you like):

```sh
curl -fsSL https://raw.githubusercontent.com/andrew-bierman/abacus/main/scripts/install.sh | bash
```

**Mac app** (Apple silicon and Intel): `brew install --cask andrew-bierman/tap/abacus-app`, or download the signed `.dmg` from [Releases](https://github.com/andrew-bierman/abacus/releases/latest). See [Mac app](#mac-app).

Try it on sample data:

```sh
abacus tui --demo
```

Press **Tab** to explore, **?** for shortcuts, and **q** to quit.

For `abacus update`, SLSA build provenance and SBOM verification, macOS archive quarantine notes, and Debian/RPM Linux packages, see [docs/install.md](docs/install.md).

<details>
<summary>Tasks preview as text</summary>

The Tasks tab shows data from fixture providers:

```
abacus   Board  [Tasks]  Leases  Queues  Agents  Factory         × 3 blocked · D
────────────────────────────────────────────────────────────────────────────────
[List] Kanban  Graph  Insights                                14 tasks · 3 ready
[open] / to filter                                   12 of 14 · sort: priority ↑
╭─ ▸ Tasks · fleet ────────────────────────────────────────────────────────────╮
│   id    title                                  done st P  dep  type  age who │
│   ac-01 ▾ Fleet workspace 1/5                  ▰▱▱▱ ○  P1      epic  30d mei │
│ ▸ ac-12 ├── wire the lease heartbeat                ◐  P0 →1   bug   9d  ada │
│   ac-15 ├── lease holder column                     ○  P1 →1   feat  6d  mei │
│   ac-09 ├── queue attention digest                  ○  P2 ⊘1   feat  12d -   │
│   ac-16 └── stale lease warning                     ○  P2 ⊘1   task  5d  -   │
│   ac-20   split graph source from export            ◐  P1 ⊘1→1 task  4d  ada │
│   ac-21   export reader                             ○  P2 ⊘1→1 task  4d  -   │
│   ac-25   doctor: stale export warning              ●  P2      bug   3d  ada │
│   ac-27   board thread digest                       ●  P3      feat  2d  -   │
│   ac-30   saved filters                             ○  P3      feat  2d  -   │
│   ac-33   help overlay per view                     ◐  P3      task  1d  mei │
│   ac-36   verify tool flags against help            ◇  P3      chore 40d mei │
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│ ▾ open ▹ folded                                                              │
│ ⊘N held by N · →N holds N · ⊘↑ held by parent                                │
│ ○ open ◐ active ● blocked ■ closed ◇ deferred                                │
╰──────────────────────────────────────────────────────────────────────────────╯
? help · q quit · enter details · tab/→ next tab · : command · / filter …
```

</details>

## Connect a workspace

The first time, Abacus has nothing to show until it has a workspace: a folder where your tasks live. The Mac app and the terminal lead you through the same steps, from the same setup report:

1. **Projects.** Abacus finds the Beads trackers that already live in your repositories (under `~/Code` and the other usual project folders, or the folders in `roots`) and shows all of them together; there is nothing to pick and it does not create one. Run it inside a project, or pass `--tracker DIR`, to narrow to that one; `--project NAME` (or the project picker) filters the combined list. If it finds nothing, point it at the folder that holds your projects (`abacus config set roots ~/Code`). Everything abacus keeps itself (settings, audit log, tools) goes in one folder, `~/.abacus` (`ABACUS_HOME` moves it), and `abacus where` lists every path it reads or writes; see [where abacus writes](docs/where-abacus-writes.md). Nothing is written without your confirmation.
2. **Your name.** Chosen for you from your user and machine names; `abacus config set actor NAME` changes it any time. `abacus config` shows all settings and how to change them ([docs/config.md](docs/config.md)).
3. **Board and queues (optional).** `abacus config set board_url <url>` points at a team board; queues are optional and start separately.
4. **Look around first, if you like.** `abacus tui --demo` shows invented data and reads nothing of yours. In the cockpit, `ctrl+d` (or `:demo`, `:live`) switches between demo data and yours; with no tracker found, a first-run screen offers the trackers it found, the exact commands and demo data.

```sh
abacus setup        # shows the steps; add --yes to apply them (it never creates a tracker)
abacus doctor       # explains anything still missing, with the next step
abacus tui          # the cockpit (--demo to look around first)
```

Run with no arguments, `abacus` prints this same short list first.

| View | What you can see or do |
| --- | --- |
| **Tasks** | Find ready work and blockers in the list, kanban, dependency graph, and insights. |
| **Agents** | See local coding sessions, their repositories and branches, and available activity and quota data. |
| **Leases** | Check which leases are held, stale, or free. |
| **Queues** | Follow Lambe runs and spot failures that need attention. |
| **Board** | Catch up on channels and threads, then preview and confirm posts or replies. |
| **Factory** | Watch live host lanes, Needs You / Blocked rail, and moving card events across local and `[[hub.hosts]]` peers (`--tab factory`). |

Doctor checks connections and finds setup steps. It lives in Settings, not in a tab: a health indicator at the right of the TUI's tab bar shows when something needs attention, and `D` (or `:doctor`) opens Settings > Doctor (in the Mac app: the Health item at the foot of the sidebar, or Help > Doctor, Shift-Command-D). `abacus doctor` is unchanged, and `--tab doctor` and `--section=doctor` work everywhere (`diagnostics` is still accepted as an alias). Until first-run setup is done (no tracker is connected yet) it shows "Finish setup" instead of a failure count, and the parts you have not set up yet are listed as `skip` with the next step. `abacus doctor` exits 1 only when a check really fails (a broken tool, an unreadable or invalid config file, a tool that cannot run); an unfinished setup alone exits 0.

The release is just the `abacus` binary.

## Trackers, through taskstore

Abacus reaches trackers through [taskstore](https://github.com/andrew-bierman/taskstore)
v0.4.0 — one Go interface over `bd`, `br`, `tk`, a protocol v1 executable, or the
dependency-free `files` adapter (one JSON file per task). Abacus invents no task
spec of its own; taskstore's is the spec. `files` is the default only where
nothing is configured or detected (no `.beads/`, no `.tickets/`, no
`ABACUS_TRACKER_ADAPTER`/`ABACUS_TRACKER_COMMAND`). `bd` keeps its own
`--readonly export` path where taskstore would lose data (bulk comments,
design/notes/acceptance — taskstore#16); everything else goes through taskstore,
read-only, with a scrubbed environment. `tk` (wedow/ticket, MIT) is an optional
add-on, pinned and checksum-verified. See [write your own tracker](docs/write-your-own-tracker.md)
and `abacus pack` for declarative packs. Beads, Lambe, beads-lease, the Vercel Board CLI and abtop are opt-in add-ons: `abacus addon install <name>` (pinned, sha256-verified), or put a copy on your `PATH`. See [add-ons](docs/built-in-tools.md) and [agent monitoring](docs/agents.md).

### All workspaces

Beads trackers are per project, and abacus shows all of them together by default: it scans `~/Code` (and the other usual project folders) with no setup, or the folders in `roots`. Running inside a project, or passing `--tracker DIR`, narrows to that one tracker.

```sh
abacus workspaces                     # every tracker found, with counts and whether it could be read
abacus tasks list                     # one list; ids read workspace:id
abacus tasks list --project NAME      # one project of them (or filter with workspace:NAME)
abacus config set roots ~/Code        # only to scan somewhere else; or --root DIR, or ABACUS_ROOTS
abacus status --all                   # --all is the explicit form of the default
```

The scan goes at most four folders deep, skips `node_modules`, `vendor`, build folders and hidden folders, never follows a link out of a folder you named and never reads outside them. It only reads: a task is changed in one workspace at a time, with `--tracker DIR`. A workspace that cannot be read is listed with the reason and does not stop the others. Settings also have a project level: `abacus config set --project actor ada` writes `.abacus/config.json` beside the tracker; see [the contract](docs/tool-contract.md).

If you use Rex, see [Rex integration](docs/rex.md) for `abacus rex layout`, tab status headers, and the Rex/Amber plugin.

## Use it from the CLI

```sh
abacus init               # detect installed tools and write version = 1 ~/.config/abacus/config.toml
abacus up                 # serve TTL-cached /quota, /tasks, /cards over HTTP with Tailscale/LAN QR pairing
abacus config validate    # validate declarative ~/.config/abacus/config.toml
abacus probe test ccswap  # run a configured probe or preset, apply gojq map, and validate abacus.*.v1
abacus tui --repo owner/repo --tab factory   # browse GitHub issues or jump straight to Factory
abacus tui --config ~/.config/abacus/config.toml
abacus tasks list --json
abacus agents --json
abacus monitor            # full-screen view of running coding agents (--once for a text frame)
abacus pace               # repository metrics, limits, and week-over-week alerts
abacus search release
```

Task changes and Board posts show a plan for confirmation. Add `--dry-run` to preview a write. The [tool contract](docs/tool-contract.md) describes the JSON reports (what stays stable and when releases ship: [stability policy](docs/stability-policy.md)), and the [stdio protocol](docs/serve-protocol.md) covers native clients.

### For agents

`abacus skill install` teaches Claude Code and other agents to use abacus (the skill is built in and always matches the version). Anything abacus does not wrap, an agent reaches with `abacus tool NAME ...`: it runs the tool as it is, with the right project and settings already set.

```sh
abacus tool list                          # the tools, which copy is in use, and what each is for
abacus tool bd --help                     # the tool's own help, never out of date
abacus tool bd --project myapp ready      # --project comes before the tool's own arguments
```

`abacus tool` skips abacus's confirmation and `--dry-run` (the tool itself decides what is allowed); use `tasks`, `leases`, `queues` and `board` where they exist. To use your own copy of a tool instead of the built-in one, set `bd_path` (or `lambe_path`, ...): [docs/config.md](docs/config.md). Design: [tool bridge](docs/design/2026-12-09-tool-bridge.md).

## Mac app

A native macOS app (SwiftUI, Apple silicon and Intel) lives in [apps/mac](apps/mac/README.md). The signed and notarized `.dmg` from [Releases](https://github.com/andrew-bierman/abacus/releases/latest) bundles the matching `abacus` engine inside, so there is nothing else to install. Install it with Homebrew or build from source with `make build && make mac-build` (needs Xcode):

```sh
brew install --cask andrew-bierman/tap/abacus-app
```

## Contribute

Run `scripts/e2e` on Linux or macOS with Python 3.9+ and the Go toolchain in `go.mod`, or run `make check` for the Go test suite. Start with the [development guide](docs/development.md) and [contribution guide](CONTRIBUTING.md). Abacus is licensed under [GPL-3.0-or-later](LICENSE).

## Credits

- [abtop](https://github.com/graykode/abtop) by graykode (MIT): the live agent monitor behind the Agents
  tab's richer detail, and the model for its panels. abacus runs it as a subprocess and imports none of
  its code.
- [gopsutil](https://github.com/shirou/gopsutil) (BSD-3-Clause): the process list.
- [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) (BSD-3-Clause): reads OpenCode's session database, linked in.
- [sigstore-go](https://github.com/sigstore/sigstore-go) (Apache-2.0): verifies the build attestation in `abacus update`, linked in.
- The other Go libraries linked into the binary (Bubble Tea, Bubbles, Lip Gloss and the Charm terminal
  packages, termenv and the rest) are listed with their license texts in
  [docs/built-in-tools.md](docs/built-in-tools.md) and by `abacus licenses`.
- [agent-deck](https://github.com/asheshgoplani/agent-deck) and [agentsview](https://github.com/wesm/agentsview)
  (MIT): read as references for telling what an agent is doing from its files; no code was used.
