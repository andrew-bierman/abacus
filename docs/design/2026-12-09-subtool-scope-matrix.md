---
title: Sub-tool scope matrix - project level, global level, and what the all-workspaces view needs
type: plan
date: 2026-12-09
execution: none
status: done
---

# Sub-tool scope matrix

Owner request: "our subpackages may need to support similar - ie idk on beads-lease or the others". Abacus now has a project config (`.abacus/config.json`), a global config, the precedence flag > env > project > global > default, and an all-workspaces view (see [the global view plan](2026-12-07-plan-global-view.md)). This note audits the five bundled tools against that shape.

Evidence tags: **verified** = run in this session from the bundled darwin-arm64 binaries (the `internal/embedtools/blobs` pins: bd 1.3.4, lambe 0.10.1, beads-lease 0.1.0, board 0.54.0, abtop 0.5.5), in an isolated HOME/XDG with demo data only; **source** = read in the owner's repository at its current `main`/`master` (newer than the pinned binary); **assumed** = reasoned, not checked.

## Findings that change earlier notes

- The pinned **lambe 0.10.1 has no `state-dir` and no `global` command** (verified: both print the usage text). They exist on lambe `master` (0.14+, source). `internal/lambe` already calls `lambe state-dir -json`; against the pinned binary that call fails and abacus falls back to the documented default dir. Any lambe field added now reaches abacus only after a re-pin.
- The pinned **beads-lease 0.1.0 identifies itself as `beadle v0.1.0`** and reads `~/.config/beadle/config.json` (verified from `--help`). Current source reads `~/.config/beads-lease/config.json` and still falls back to the beadle path.
- **board has a project level after all**: with nothing set it says "this directory isn't in a Vercel project" (verified), so it resolves the board from the working directory's Vercel project link, and otherwise from `--url`, `--scope`, `BOARD_URL`. The global view plan called boards "per URL, not per folder"; it is per URL **or** per linked Vercel project.

## Matrix

| | bd 1.3.4 | lambe | beads-lease | board 0.54.0 | abtop 0.5.5 |
| --- | --- | --- | --- | --- | --- |
| **Project-level state** | `.beads/` (embedded Dolt, `metadata.json`, `config.yaml`) in the repo. verified | Config can sit anywhere; trackers it names are project folders. 0.10.1: none implicit. **master + PR: `.lambe/config.yaml`.** | None in 0.1.0. **PR: `.beads-lease/config.json`.** Leases themselves live on the hub, not in a project. verified/source | Board chosen from the cwd's Vercel project link. verified (error text) | None. It scans the machine. verified (`--once` reports sessions, no config) |
| **Global/user-level state** | `--global` "global shared-server database (beads_global)"; with no server, `bd --global list` fails "no beads database found". verified | User config `<UserConfigDir>/lambe/config.yaml`; state dir (`LAMBE_STATE_DIR`, default `~/.local/state/lambe`). verified (doctor path), source (state dir) | `~/.config/beads-lease/config.json` (0.1.0: `beadle/`); hub = one `coord` wrapper, default `~/Code/agent-coordination/bin/coord`. verified/source | User credentials under HOME/XDG (`vercel login`), `BOARD_TOKEN`. source (abacus `core/board.go`); not otherwise probed | `abtop --setup` edits Claude Code's `settings.json` StatusLine hook (from its own strings). assumed, not run |
| **Precedence** | flag > env (`BEADS_DIR`, `BD_*`, `BEADS_ACTOR`) > `.beads/config.yaml`. Its `--help` states "can also be set via environment variables (BD_* prefix) or overridden with command-line flags". verified (help text) | Flag `--config` > `LAMBE_CONFIG` > **project file (PR)** > user file. The chosen file is used whole, no merge. Env `LAMBE_*` and flags still override keys inside it. source | **PR:** defaults < user file < project file per key; env (`BEADS_LEASE_COORD`, `BEADS_ACTOR`) wins over both; `BEADS_LEASE_CONFIG` = one file alone. Exec keys (`coordPath`, `actorEnv`, `lowPriority*`) are user-level only. | Flag (`--url/--scope/--name/--as`) > env (`BOARD_URL BOARD_NAME BOARD_TOKEN BOARD_PROFILE BOARD_AVATAR`) > cwd's Vercel project. verified (help text) | n/a (flags only: `--theme`, `--setup`, `--once`) |
| **Point at a project dir** | `-C, --directory DIR` (like `git -C`). verified: from an unrelated cwd, `bd -C DIR --readonly list --json` read the demo tracker. `bd context` refused `BEADS_DIR` under `/private/tmp` as an "unsafe location". verified | `--config FILE`; `init --tracker PATH`; **PR: `init --project`**. No `-C`. | None needed: hub-wide. **PR: project file found from the cwd.** | `--url`, `--scope TEAM`, `BOARD_URL`; or run inside a linked Vercel project. verified | No |
| **Machine-readable list of items with their project dir** | `bd -C DIR list --json` / `export` per project; rows carry no project dir (the caller knows it). Cross-project: `bd --global`, `bd repo` hydration. verified (list shape), unverified (global/repo content) | `lambe global --json` (master): queues with `state_dir`, `instance`, `machine`, rows. **PR adds `config_path` and `project_dir` per queue.** Run DTO has `workspace` = the run's work directory, not the project. source | `--json list`: `{leases:[{resource,holder,state,expiresAt,task}], ...}`; no project per lease. `bd list --json` has no notes (verified on bd 1.3.4), so a project cannot be read back from a lease note. **PR adds envelope `hub` and `projectDir`.** | `board read --json` etc. return threads, not project dirs. source (help) | The TUI is the only output (`--once` prints a one-line summary). verified; no JSON seen |
| **"Everything on this machine" vs "this project"** | Machine: abacus walks roots, runs `-C` per project (what the global view does). Project: `-C` / cwd. verified | Machine: `lambe global` over a state dir (default: every daemon of this user). **PR: `lambe global --project`** = daemons that loaded this project's config. | Machine: `list` (the whole hub, shared by all projects). Project: none per lease (see proposal). | One board per URL or project; a machine has several. | Machine only |

## Verified 2026-12-07 (every row run, two throwaway projects)

Run with the bundled binaries (bd 1.3.4, board 0.54.0, abtop 0.5.5, beads-lease 0.1.0), lambe v0.13.0 from the PATH (newer than the pinned 0.10.1), an isolated HOME and XDG dirs, two projects `p1` and `p2` made with `bd init`, demo titles only. Where this section disagrees with the matrix above, this section is right.

| Tool | Project scope (seen) | Machine-wide listing (seen) | What abacus does |
| --- | --- | --- | --- |
| bd | `bd list --json` in `p1` shows only `p1-*`; `bd -C p2 list --json` from an unrelated folder shows only `p2-*`. `bd where --json` and `bd context --json` exist and print `path`, `database_path`, `prefix`, `beads_dir`, `repo_root` (the upstream ask for them is not needed). | `bd --global` is a **separate database** (`beads_global`): it needs shared-server mode, `bd dolt start` and `bd init --global`; after that it lists only issues created with `--global`, never the issues of `p1`, `p2` or a `--shared-server` project `p3` (all three seen). `bd repo add p2` plus `bd repo sync` in `p1` finished, but `p2`'s issues did not appear in `p1`'s `bd list --json`. There is no bd command that lists every project on a machine. | Walks the roots and runs `bd -C DIR` per workspace (already the all-workspaces view). Not delegated to `--global` or `repo`. |
| lambe (v0.13.0 on PATH; pinned 0.10.1) | A daemon is tied to its config; two daemons with `stateapi.enable: true` ran side by side, each with its own `config_path` in `lambe state-dir -json`. | `lambe state-dir -json` lists every live daemon of the user's state dir (both seen). **No `lambe global` command in 0.13.0** (`unknown command`; the pinned 0.10.1 prints usage). | **Changed:** with several live daemons and no `--lambe-config`, Queues used to fail with "several live daemons found". It now reads all of them and merges runs, queue, attention and history ("2 run daemons on this machine, merged"); `--lambe-config` still reads one. Seen against the two live daemons. |
| beads-lease | None: run from `p1` and from `p2` it lists the same hub. | `list` is hub-wide (a lease made from `p1` showed from `p2`). The hub is whichever tracker the coord wrapper points at; the lease is a task in that tracker. The 0.1.0 binary **ignores `BEADS_LEASE_COORD`** (it fell back to `~/Code/agent-coordination/bin/coord`); only `coordPath` in `~/.config/beadle/config.json` worked. | Leases was already hub-wide, so there is nothing to merge. The how-to-connect text now names `coordPath` as well as the variable. |
| board | `board serve --port N --dir DIR` makes a separate local board per project folder; `board --url URL channels list` showed the `p1` board's channel and an empty list for the `p2` board. `BOARD_URL` from another folder selected the `p1` board. Local boards live at `http://127.0.0.1:PORT/api/board` (the bare host answers 404). `board whoami --json` exists and prints the resolved `board` URL, the `principal` and a `source` ("vb serve" here); the ask for it is not needed. | None: one board per URL, and no command lists the boards a machine knows. | One board per abacus setting; boards are separate message stores, so Board does not merge them. Pin a different one per project with `board_url` in the project file, or choose with `--url`. |
| abtop | None: it takes no folder. | Machine only. `abtop --once --json` exists in 0.5.5 and prints `sessions`, `rate_limits`, `orphan_ports`, `mcp_servers` and an `aggregate` (empty in the isolated HOME, so the session fields were not seen). `abtop --help` without a terminal fails with `Os { code: 6 }`; `--once` works without one. | The Agents domain is abacus's own machine-wide scan, so it does not depend on abtop. |

### What the tools cannot do, and the workaround

- **bd has no machine-wide list of projects.** Workaround: abacus's roots (`abacus config set roots DIR`); `abacus tasks list --all`.
- **board and bd's `--global` are single stores**, not views over projects. Workaround: one `board_url` per project (project file), `bd -C` per project.
- **lambe has no `global` in the released 0.13.0.** Workaround: abacus merges the live daemons itself. Limit: ids are not qualified per daemon, so an id held by two daemons shows twice.
- **beads-lease leases carry no project.** Workaround: none on the tool side; Leases shows the hub as it is.
- **abtop gives no folder scoping.** Workaround: Agents attributes agents to workspaces by working directory.
- Upstream asks left in this note stay unfiled; two of them (bd `where --json`, board `whoami --json`) and abtop's `--json` turned out to exist.

Not verified: abtop `sessions` fields (no live coding agent in the isolated HOME), `bd repo` hydration beyond the one run above, `board whoami` against a team board (needs `vercel login`), and lambe `global` / beads-lease project files (owner's unreleased work).

## What abacus needs from each, and where it stands

- **Leases tab (all-workspaces):** a lease is a hub resource, so there is no honest per-lease workspace. Today the tab can show the hub-wide list unchanged. Needed to do better: a per-lease project tag (proposal below). The new envelope `hub` + `projectDir` lets abacus label *which hub* answered and whether the caller's project overrode config; it does not map leases to workspaces.
- **Queues tab:** `lambe global --json` with `project_dir` ties a queue to a workspace when the daemon was started from a project config (the PR makes that the natural setup via `lambe init --project`). A daemon on the user config has no `project_dir`; abacus should show it without a workspace column, not guess from tracker paths.
- **Tasks tab:** already per workspace through `bd -C`.
- **Board tab:** no merge possible; at most label the board URL used.
- **Agents tab:** abtop is optional and global; abacus's own agent scan already attributes agents to workspaces by working directory.

Abacus-side code for the new fields was **not written**: the pinned lambe (0.10.1) and beads-lease (0.1.0) do not emit them, so any consumer would be untestable against the bundled binaries. It becomes a small follow-up after the owner releases and re-pins both tools (`scripts/update-bundled-tools.sh`).

## Open work in the owner's repositories (PRs, not merged)

| Repo | PR | What |
| --- | --- | --- |
| andrew-bierman/beads-lease | https://github.com/andrew-bierman/beads-lease/pull/14 | `.beads-lease/config.json` project layer (per key, exec keys refused), `config path|show [--global|--project]`, `hub` + `projectDir` in `list|status --json`. Proposal in the PR: per-lease project tag as a bd label, and named hubs chosen by a project. |
| andrew-bierman/lambe | https://github.com/andrew-bierman/lambe/pull/160 | `.lambe/config.yaml` project layer (whole-file), `config path|show [--global|--project]`, `init --project|--global`, `global --project`, `config_path` + `project_dir` in `global --json`. Proposal in the PR: `tracker_dirs` on the state API daemon block so a user-level daemon can also be tied to folders. |

## Proposed upstream asks (external tools; **not filed**, owner approval required first)

These are wishes for the owner to decide on. Nothing has been opened on any external repository.

1. **bd (steveyegge/beads):** (a) `bd where --json` (and `bd context --json`) printing the resolved project dir, database path and prefix, so a tool can map any cwd to its tracker without parsing text; (b) a documented, read-only `bd --global list --json` row field naming the originating project when `beads_global` aggregates several, plus a statement of what `beads_global` actually holds; (c) a user-level config file location in `bd config --help`, since only per-project config is documented.
2. **board (vercel/board):** (a) `board whoami --json` returning the resolved board URL and *why* (flag, env, Vercel project link), so abacus can show which board a workspace maps to; (b) a documented way to list the boards a machine knows about.
3. **abtop (graykode/abtop):** (a) a `--json` one-shot (sessions with their working directory and pid) so abacus can attribute agents to workspaces without scraping; today `--once` prints one summary line. (b) `--help` that works without a TTY: with no terminal it exits with `Os { code: 6 ... "Device not configured" }` and prints no usage (verified).

## Not verified

- Contents of `beads_global` and what `bd repo` hydration does to ids (no shared server here).
- abtop's real config location (`--setup` only read from its embedded strings, never run, because it edits Claude Code's settings).
- board's user-level credential and config paths (only `whoami` without a board was run).
- lambe master behavior beyond the PR's tests (the pinned 0.10.1 binary is older than the source the PR changes).
