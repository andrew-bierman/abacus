---
title: Global view - every workspace in one place
type: plan
date: 2026-12-07
execution: none
status: open
---

# Global view (all workspaces)

Owner request: "we should support global version where we show all sub folder beads / lambe etc. i know beads is a lot of repo based stuff but our tools should expose some easy global that just cumulatives everything".

Words: users see **workspace** (one project folder that holds its own tracker). Code and the existing config keep saying **tracker** (`tracker_dir`, `--tracker`, `core.ValidateTrackerDir`). Tabs are unchanged: Board, Tasks, Leases, Queues, Agents.

Evidence tags: **[code]** read in this repo while writing this note; **[inferred]** a reasoned guess phase 2 must check; **[unverified]** not checked, no real tool or tracker was run.

## What exists today

- One tracker at a time. `core.ResolveTracker` picks it: `--tracker DIR` (validated by `core.ValidateTrackerDir`), `ABACUS_BD_DIR`, a tracker at or above the working directory, the `tracker_dir` setting, a managed workspace [code, `internal/core/tracker.go`]. `core.TrackerRef` shares the choice between modules.
- The recent-trackers list (`core.DefaultRecentTrackersPath`, `recent-trackers.json` in the state dir, at most 20) feeds the `P` switcher. It states "abacus never scans folders to fill this list" [code, `recenttrackers.go`]. Switching writes `tracker_dir` through the gated `core.Switcher` [code, `trackerswitch.go`].
- Tasks is one snapshot per tracker (`bd --readonly export`), with `TaskRow`, `TaskListReport`, `KanbanReport` in `internal/core/tasks_view.go`. Rows carry the bare id, so nothing today can tell two trackers' `abc-12` apart.
- A cheap per-tracker change check exists: `bd.Module.Fingerprint` hashes the embedded store's manifest, runs no process, and says `core.ErrNoFingerprint` when there is none [code, `internal/bd/live.go`]. This is the "change feed" for Tasks.
- No folder scan exists. No `workspace` field exists in any report. The Mac app's `Scope` (`AppModel.Scope`, the graph "Scope" picker) means "which ids changed" and "whole graph or neighbourhood"; it is unrelated and gets another name here [code, `apps/mac/Sources/AbacusUI`].
- Config keys are `actor, tracker_dir, lambe_config, board_url, search_history, agent_command` [code, `ConfigKeys`].

## What "global" means per domain

| Tab | Scope today | In global mode |
| --- | --- | --- |
| Tasks | Per workspace: one tracker's issues | Union of every discovered workspace. Each row gets a `workspace` (short name) and a qualified id `workspace:id`, because ids can collide across trackers. Filter by workspace; counts and ready/blocked are per workspace and summed. Dependencies are never followed across trackers (an id only resolves inside its own tracker). |
| Board | One board server (`board_url`, loopback) | Already machine-global as a view. Nothing to merge; shown unchanged. Whether a board covers several workspaces is the board's business. |
| Leases | Read from beads-lease and the Beads hub, with `BEADS_ACTOR` | **[inferred]** machine-global (one hub per user), so already cumulative. Phase 2 checks what `beads-lease --json list` returns and whether lease subjects name a workspace; if they do, add the column, otherwise show unchanged. |
| Queues | Lambe state directory (`lambe state-dir`, `lambe_config`) | **[inferred]** machine-global: one state directory lists every run. A run's working directory, if the state API reports it, becomes the `workspace` column by matching it to a discovered workspace; if not, nothing is added. Phase 2 reads `internal/lambe/dto.go` to settle it. |
| Agents | Process, terminal and transcript scan of this machine | Already machine-global [code, `internal/agents`]. In global mode an agent whose working directory is inside a discovered workspace gets that `workspace`; others show none. No new reads. |

So the real work is Tasks. Leases, Queues and Agents only gain an optional `workspace` column and filter where the data already names a directory.

## Two levels everywhere: project and global

Owner: "users can use abacus project level or global level. same with all our other tools we use as dependencies here." Every setting and every tool has a project level (a file or state tied to one repository) and a global level (user-level, one per account). Global mode (above) is a read across projects; this section is about where things are configured.

### Abacus's own config

Today there is one file, `config.json` at `$XDG_CONFIG_HOME/abacus/config.json` (`core.DefaultConfigPath`), read by `core.ConfigStore` **[code]**. There is no project file. Proposed, additive:

- Project file: `.abacus/config.json` inside the project folder (the folder that holds `.beads`; found like a tracker, at or above the working directory, never above the user's home). Same schema as the global file. It is read only; abacus writes it only through `abacus config set --project` (a gated, audited write like the global one) and never creates the `.abacus` folder during a read.
- Precedence, highest first: flag (`--tracker`, `--root`, `--lambe-config`) then environment (`ABACUS_BD_DIR`, `ABACUS_ROOTS`, `BOARD_URL`, `LAMBE_CONFIG`, `BEADS_ACTOR`) then project file then global file then built-in default. Per key, the first level that sets it wins; a list key (`roots`, `agent_command`) is replaced, not merged, so a project can narrow what the user set globally.
- Which keys are project-allowed: `tracker_dir` (pin), `lambe_config`, `board_url`, `actor`. **`roots`, `agent_command` and `search_history` are global only** (a repository you cloned must not be able to widen the scan to your home directory, run a command, or change history behavior); a project file that sets them is ignored and `config show` says so. The project file is also a trust boundary: its paths must be absolute or relative to the project folder, and `tracker_dir` and `lambe_config` from it go through the same validation as today (`ValidateTrackerDir`, `core.Sanitize`, owner and permission checks).
- CLI: `abacus config show|get|set` take `--global` and `--project`. `set` defaults to global (today's behavior, so existing scripts do not change); `--project` needs a project folder and fails with a plain message without one. `show` and `get` print the effective value plus its level (`source`: flag, env, project, global, default); `show --global` and `show --project` print only that file. `config path` prints both paths. JSON gains optional `source` and `project_path` (additive, `config-show.json`).
- Aggregate view labelling: in global mode, a workspace row's `source` says how it was found (`root`, `recent`) and, where a project file pinned a `lambe_config` or `board_url`, `abacus workspaces` shows it as `pinned` for that workspace. A workspace's own project file never changes what another workspace shows.

### What each tool supports (read from its own help, isolated HOME, nothing run against real data)

| Tool | Project level | Global level | Notes and what abacus does |
| --- | --- | --- | --- |
| bd (Beads 1.3.4) | `.beads/` in the repo (database, `metadata.json`, `config.yaml`; config is "stored per-project in the beads database" and `config.yaml`) | `--global` flag: "the global shared-server database (beads_global)"; `bd repo` (config `repos:` in `.beads/config.yaml`) hydrates several repositories into one database | **Supported by bd, not used by abacus today.** Abacus reads per-project trackers with `-C DIR` and builds its own union; it never passes `--global` and never calls `bd repo sync` (that writes). Whether `beads_global` holds issues of every project, and what `bd repo` hydration does to ids, is **[unverified]**; phase 2 must not depend on either and the doc records them as an alternative source to evaluate. A user-level bd config file was not shown in `--help`; not assumed. |
| Lambe 0.10.1 | `lambe init` writes a config, `WORKFLOW.md` and a starter formula "for the Beads tracker in the current directory" and may adopt another with `--tracker PATH` | `--config` defaults to "the user config path"; `LAMBE_CONFIG` (default for `--config`); state in one directory (`LAMBE_STATE_DIR`, `lambe state-dir`: default `$XDG_STATE_HOME/lambe`) | Config can be per project (a file next to the project) or the user one; state (runs, descriptors) is one directory per user. Abacus's `lambe_config` setting (either level) picks the config; the state directory is global, so Queues is already cumulative across projects **[code, help]**. Whether a run names its project directory is read from `internal/lambe/dto.go` in phase 2. |
| beads-lease 0.1.0 | none found | A coordination hub, one per machine: "Point beads-lease at your hub's coord wrapper with `BEADS_LEASE_COORD`"; actor from `BEADS_ACTOR` **[code, `internal/beadslease/module.go`]** | Global only. The tool is not on this machine, so its own `--help` was **not read** (**[unverified]**); the above is what abacus's code and fixtures already assume. Leases are therefore already cumulative; the `actor` setting can be pinned per project. |
| Board CLI (`@vercel/board` 0.54.0) | `board_url` can differ per project (abacus setting, project level allowed) | The CLI's own auth lives under the user's `HOME`/XDG dirs (abacus passes `HOME`, `XDG_*` through and never `BOARD_URL`, validating the URL itself); `BOARD_TOKEN`, `vercel login` are user level **[code, `internal/core/board.go`]** | The tool is not on this machine; its help was **not read** (**[unverified]**). Boards are per URL, not per folder, so global mode shows the one configured board and a project-pinned `board_url` is used only in the single-workspace view. |
| abtop 0.5.5 | none (it scans the machine) | the machine | Optional and global by nature; no config of its own is used by abacus. Not on this machine: **[unverified]**. |
| Rex | none for abacus; a Rex session is a user-level server | `init.lua` at `REX_CONFIG` or `$XDG_CONFIG_HOME/rex/init.lua` (`rex config --help`) | Abacus does not write Rex config; the optional plugin file is copied by the user. A Rex session is global to the account, so the layout command is unchanged. |

Summary of what was assumed versus supported: Beads and Lambe are the two tools with a real project level; both have a global component that abacus can already honour (Lambe state is global; bd offers `--global` and `repo` that abacus deliberately does not use); the other three are global by nature. Nothing in this table was run against a real tracker or hub.

## Discovery

- **Roots.** An explicit list of absolute folders. There is no implicit root: with none configured, global mode says so and offers one step. Sources, first wins per run: `--root DIR` (repeatable), `ABACUS_ROOTS` (path-list separated), the `roots` setting (a list, like `agent_command`). The recent-trackers list is also included as extra single workspaces, so a tracker the user opened outside any root is not lost; it is deduplicated by real path. **As built:** only when no `--root` was given (an explicit `--root` means exactly those folders).
- **A workspace** is a directory for which `core.HasOwnTracker` is true (`.beads/metadata.json` is a regular file). Validated with the same trust rules as `core.ValidateTrackerDir` (owner, not group or world writable) before any read; one that fails is listed as `unreadable` with the reason, not silently dropped.
- **Walk.** Breadth first, depth cap 4 below a root (a root that is itself a tracker is depth 0), at most 2,000 directories visited and 200 workspaces per run (the report says `truncated` when a cap hit). A found workspace is not descended into, so nested trackers inside one are not listed twice.
- **Skip list.** `node_modules`, `.git`, `vendor`, and every hidden directory except `.beads` (which is only tested at its parent, never entered by the walk). `target`, `dist`, `build`, `.venv`, `Pods` are added to the skip list as they only hold build output; the list is a constant, not a setting, in phase 2.
- **Symlinks and boundaries.** The walk uses `os.ReadDir` and `Lstat`: a symlink is never followed, so nothing outside a root is read. Each root is resolved once with `filepath.EvalSymlinks`; a root that is itself a symlink to somewhere else is allowed because the user named it. No file is read outside roots except the user's own recent trackers (already trusted by `ValidateTrackerDir`). Names are passed through `core.Sanitize` before they reach any screen.
- **Cost of the walk.** Cached for the process (TUI) or one run (CLI); a rescan is an explicit key (`R`) or a 60 s timer in the TUI. The walk does `ReadDir` only, no file reads except the one `stat` per candidate.

## Aggregation and performance

- One reader per workspace, reusing the existing task reader against that tracker's directory (the same `bd -C DIR --readonly export` path with its fixed argv); no new data path.
- **Bounded parallelism**: at most 4 workspaces read at once (a worker pool), each with the existing per-read timeout, plus an overall deadline. A failure is that workspace's `error` (and an `unknown` row in `abacus workspaces`); other workspaces still show. The result is never an all-or-nothing error unless every workspace failed.
- **Cache**: per workspace, keyed by its `Fingerprint`. Unchanged fingerprint means the cached snapshot is reused with no process run; `ErrNoFingerprint` means re-read at most every 30 s. Warm refresh of N idle workspaces costs N small file reads.
- **Incremental**: the TUI polls fingerprints (cheap, no process), re-reads only workspaces whose fingerprint changed, and re-merges. The CLI is one shot.
- **Size**: the merged list reuses the existing sort, filter and query code over `[]TaskRow`; memory is the sum of snapshots. Phase 2 measures with 20 generated workspaces of 1,000 tasks and records the number; no budget is promised before then **[unverified]**.
- Agents and Queues reads are unchanged (single reads); only the matching of directory to workspace is added.

## Safety

- **Read only.** Global mode reads. It never creates, edits, repairs or initialises a tracker, and never runs a setup step.
- **Writes need one explicit tracker.** Any edit from the global list (status, comment, close, bulk) acts on the single workspace of the selected row: the plan names it (`workspace:id`), carries `--tracker` equal to that workspace, and goes through the existing plan, confirm, single-use apply and audit gate unchanged. A bulk selection that spans workspaces is refused with a message; the user splits it. The plan digest includes the workspace directory so a plan cannot be replayed against another tracker.
- **No reads outside roots** and no symlink following (see Discovery). A workspace found by the walk is validated again at read time (a directory swapped for a symlink between scan and read is refused).
- **Demo.** `--demo` never touches disk: a fixed set of invented workspaces, no scan, no `--root`.
- **Privacy.** Paths shown are the workspace's folder name; the full path appears only in `abacus workspaces --json` and the detail line, and is sanitized.

## Config surface

- Setting `roots` (global level only, see above): absolute folders as a path list, set with `abacus config set roots /a:/b` (`:` on unix; empty clears; at most 16). Added to `ConfigKeys`, `config show|get|set`, `schemas/config-show.json` (additive).
- Flag `--root DIR` (repeatable) on `tasks list|summary|board`, `status`, `workspaces`; `--all` turns global mode on. `--root` alone does not turn it on (so a typo cannot widen a read); `--all` with no root anywhere fails with `roots are not set; pass --root DIR or run: abacus config set roots DIR`.
- Env `ABACUS_ROOTS`, path-list separated.
- `--all` cannot be combined with `--tracker` (one means a single tracker, the other every one) and is refused for every write command.
- Setup: a one-step offer "Use ~/Code as the folder of projects" (shown only when `~/Code` exists, and never chosen for the user). It is a gated config write of `roots` only, planned, confirmed, audited, like the tracker switcher. No folder is scanned before the user confirms; the offer counts trackers only after confirm.

## JSON contract (additive, `schema_version` stays 1)

- `TaskRow`, `KanbanCard`, `Lease`, `QueueRun`, `QueueItem` and `Agent` gain optional `workspace` (string, short name), omitted in single-workspace output, so existing output is byte-identical. **As built (phase 2):** in the global view a task's `id` is itself the qualified `workspace:id` (a separate `qualified_id` was dropped: tree, dependency and query code all need the unique id), and only tasks and cards carry `workspace` so far.
- `TaskListReport` gains `workspaces` (array of `{name, dir, total, matched, state, error?}`) and `scope: "all"`; `Header` is unchanged.
- New report `WorkspacesReport` for `abacus workspaces --json`: `{schema_version, roots, truncated, workspaces: [{name, dir, source (root|recent), tasks, open, ready, blocked, state (ready|unreadable|error), error?, read_at}]}`; schema `docs/schema/v1/workspaces.json`, a fixture and golden test, and the Mac fixture check (`make check-mac-fixtures`).
- `capabilities` in `abacus version --json` gains `"workspaces"`. `abacus serve` gains an additive `workspaces` method and an optional `scope: "all"` on `tasks/list` in phase 4 only.
- Name collisions: two workspaces with the same folder name get a short disambiguating parent suffix (`api (work)`); `qualified_id` always uses the disambiguated name.
- No existing key changes meaning. If a golden would change outside these additions, stop and report.

## UI wording

- Scope switcher on Board, Tasks, Leases, Queues and Agents: `This workspace / All workspaces`. TUI: one key (`W`, free today; phase 3 checks for a clash) toggles it, shown in the footer and help; the header names the scope. Mac: a segmented control in the toolbar, not called "Scope" in code (the name is taken); `ScopeChoice` or `WorkspaceScope`.
- A **Workspace** column and a workspace filter in Tasks list and Kanban (a `workspace:` token in the existing query language, plus a picker). Tabs and tab names do not change; no tool names in tab bodies.
- With no roots set, the switcher's second choice reads "All workspaces (choose a folder first)" and opens the one-step setup offer.
- A workspace that failed shows one dim line ("api: unreadable (permission denied)"), never a modal.

## Relation to recent trackers and `--tracker`

- `--tracker DIR` and `tracker_dir` remain the single-workspace choice and the target of every write. Global mode is a different read, not a replacement.
- The recent list stays: it feeds the `P` switcher as before and is merged into global discovery as extra workspaces (deduplicated by real path). Global mode never writes to it; opening a workspace from the global list (Enter on a row) switches through the existing gated `Switcher`, which records it.
- `roots` is a new setting next to `tracker_dir`; it does not replace it.

## Phases

1. This document (including the two-level config model).
2. Core and CLI: the project config level and `config --global|--project` (its own small PR, first, because discovery reads `roots` through it), then `internal/core` discovery and aggregation (bounded pool, per-workspace errors, fingerprint cache), `abacus tasks list|summary|board --all [--root DIR]`, `abacus status --all`, `abacus workspaces`, JSON via the typed contract, tests with throwaway trackers in temp dirs and invented demo workspaces.
3. TUI: scope switcher, workspace column and filter in Tasks and Kanban; Leases, Queues, Agents where the data names a directory.
4. Mac app: extend through the contract; setup step "pick a folder of projects".

README, `docs/tui.md`, CHANGELOG and this roadmap entry are updated in the phase that changes behavior.

## Open questions

- Whether `lambe` reports a working directory per run and whether `beads-lease list --json` names a workspace: checked in phase 2 by reading the DTOs and the checked-in fixtures, not by running the tools against real data **[unverified]**.
- Whether `bd -C DIR` reads in 4 parallel processes are safe against one embedded store each (they are separate stores, so expected yes) **[inferred]**.
- Windows: the walk uses `os.ReadDir`; the owner check in `ValidateTrackerDir` has the same non-unix limits as today.
