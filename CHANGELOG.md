# Changelog

All notable changes to abacus are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). abacus is pre-1.0: minor versions
may change behavior, and patch versions are fixes and small additions.

## [Unreleased]

### Changed

- `abacus tui` opens on a new home screen: what needs you and the key that acts on it, what is being worked on now, and every pull request merged today. Titles are the issue, pull request and session titles. `m` merges an approved pull request and `s` hands a task that is too big back to the factory, both after a confirm screen; `x` dismisses a row. The tabs are behind `v`, and `0` comes back. `--tab NAME` opens a tab as before. See [the TUI guide](docs/tui.md#home).
- The first-run screen opens only when nothing is set up and no tab was asked for, leaves out extra git worktrees, and names the command that adds a missing tool.
- Tools are opt-in add-ons, not built in. `abacus addon list|install|remove <name>` installs a pinned, sha256-verified release (pins in `internal/core/pins.go`); resolution is config/env override, then installed add-on, then `PATH`. `make build` is a plain `go build` and the release archives contain only `abacus`, `LICENSE` and `THIRD_PARTY_NOTICES.md` (the license texts of the linked Go code). With no tool installed, `doctor` exits 0 and says how to add one; the Board CLI is an add-on too (no upstream release binary: put it on `PATH` or set `board_path`). A copy an older abacus extracted under `~/.abacus/tools` is reused when its hash still matches. Any program meeting the [tool contract](docs/tool-contract.md) plugs in by config alone; see `examples/tools/hello-tool.sh`.

### Added

- Agents: `name` is the session's title, and a Claude Code session lists the background agents it is running now in `background`, with `started` and `last_activity`. Queues: runs and attention items have `title` and `repo`, and one that is too big has `parts`.
- Factory: Omnigent sessions on all your machines are shown beside Lambe's work, in `abacus factory` and the Factory tab, with no setting: when `omnigent` is installed and has a server it is read, never written to. A session shows its title, agent, machine and state; `g` opens its page, and `--json` has the `url`. A failed one asks for attention for 24 hours, one with a prompt waiting until it is answered.
- Probes: opt-in `abacus.card.v1` presets `rex-fleet`, `rex-ledger`, `rex-status`, and `rex-worktree-ops` (see [Rex tool presets](docs/rex-probes.md#rex-tool-presets)).
- Agents: an agent running in a Rex block now shows it as its terminal (`term.kind` `rex session`) with a `rex focus` command to get there, preferred over tmux. tmux detection is unchanged (#538).
- Add, retry and stop one issue through Lambe, with a preview, an idempotency key and an audit entry: `abacus queues add|retry|stop ID`, `plan.queue.*` in `abacus serve`, and `n`, `t` and `s` on the Factory tab. The format is `abacus.action.v1` (`docs/schema/v1/action.json`). It needs a Lambe with `lambe act`.
- Factory and Queues include the other machines in Lambe's `hosts:` list, and `enter` on a Factory run opens its whole detail.
- GitHub task source: REST reads are revalidated with `ETag`, repeated pagination links and cursors stop instead of looping, issues that shift between pages are listed once, and secondary rate limits report `Retry-After`.
- Local tasks: `TASKS.md` and `TODO.md` with frontmatter now list their checklist items instead of one ticket.
- Library only, not yet in any screen or command: a Swift GitHub Issues/Projects client in AbacusKit and a Go Markdown checklist writer (#491).
- Library only: AbacusKit can read local `.tickets/`, `tasks.json`, `tasks.jsonl` and Markdown task folders without any external tool (#402).
- `abacus tasks bulk --query Q` changes the tasks `abacus tasks list --query Q` shows, instead of listing them with `--ids`. More than 25 matches are refused with the count; `--limit 25 [--offset N]` takes one part.

### Fixed

- The Omnigent server set in `~/.omnigent/config.yaml` is read before the one of the newest host daemon. A second server started for a test took the place of the real one.
- A Claude Code session at a permission prompt or a question is under "Needs you" on the home screen, with the command that gets to its terminal. Abacus reads Claude Code's own status for it; an agent that gives none, and has a tool call without an answer, says "may be waiting" and no longer "running a tool".
- One machine is one lane. Lambe's and Omnigent's names for the machine abacus runs on were lanes of their own beside `local`; `abacus factory --host` still takes those names. An agent that Omnigent started is counted once, as its Omnigent session, and no longer as a local agent too. The agent at work on a factory task is listed on the home screen as that run.
- A factory that could not be read no longer looks like one with nothing to do. When Lambe does not answer, or a store, daemon, queue or host of it cannot be read, the home screen and `abacus factory` say so first, and `factory ok` is shown only when it is. With no daemon running, every store of a Lambe config that has several is read, and `abacus adapter lambe` answers a failed read with an error and exit 1.
- Agents: a search Claude Code runs with its built-in `ugrep`, `rg` or `bfs` is no longer listed as a session.
- Factory: with more than one Lambe daemon on a machine, or other hosts in Lambe's `hosts:`, every one is read again, not only the first.
- Factory: a `factory_adapter` that has no `queue` or `history` was ignored without a word; its lanes and attention are now shown, and lambe stays beside it.
- Factory: an adapter that cannot read its supervisor is the first attention item and fails `abacus doctor`, instead of looking like nothing is running.
- `abacus setup` now reuses the Queues `gates` doctor check and lists a missing completion gate as a remaining `blocked` step with a `[gate]` formula example instead of reporting nothing left to set up (#613).
- Mac app: the window can be made 700 wide instead of 1240 at the least. Below 960 the detail panel closes by itself and opening it (the new toolbar button, or Show or Hide Inspector) puts the sidebar away; your choice comes back when the window is wide again. The Agents table drops Last activity first when space runs out.
- `abacus init` no longer makes an existing `~/.abacus` stop being read. Writing `~/.config/abacus/config.toml` made the next run treat that folder as an earlier install and take settings and state from the XDG folders. `abacus where` now also lists a `~/.abacus` that XDG folders shadow.
- The commands and `probes.d` scripts that `abacus up`, `abacus probe test` and `abacus probe render` run no longer get the variables that hold Abacus's own bearer tokens (`[hub] token_env`, `--token-env`, every `bearer_token_env`, `ABACUS_HOST_TOKEN`), nor `DYLD_*`, `LD_*`, `BASH_ENV` and `ENV`. The rest of your environment is unchanged.
- Demo mode: `abacus init --dry-run --demo` prints a sample `config.toml` and `abacus probe list --demo` lists the built-in presets, both without reading this machine. They were refused.
- Ctrl-C (or SIGTERM) that arrives just as unpacking a built-in tool finishes is no longer swallowed: abacus stops as it would have without the cleanup, instead of carrying on.
- The terminal cockpit's once-a-day update check is saved by replacing the file, so another abacus starting at the same moment never reads it half written and asks GitHub again.
- A task with a `waits-for` gate is no longer offered as ready while the task it waits on has unclosed children, matching `bd ready`.
- A long Gemini CLI session no longer makes the whole Agents feed fail.
- A resumed Claude Code session stays with the process that resumed it, not a newer one in the same folder.
- `abacus serve`: `tasks.since` answers one edit in a tracker of 5,000 to 50,000 tasks with the rows that changed, not the whole list again.
- With Rex's change feed connected, other hosts are still re-read on the short interval; the feed only covers the local server.
- A Board post that never started is no longer reported as possibly posted.
- Saving the tree layout follows a symlinked state file instead of replacing the link.
- `abacus serve`'s cached first paint leaves out workspaces that were since excluded or removed.
- With Rex's change feed connected, a failed or partial session read is retried on the short interval instead of being shown for up to a minute.
- Agents: each Claude Code session file is read once per refresh, so busy folders no longer use up the limits and hide other agents' sessions.
- Agents: a cancelled refresh no longer leaves a folder's uncommitted-file counts unknown for the next 15 seconds.
- Agents: several feeds that hang are waited for once, not one after another, and the note names each one.
- A Hermes session's cost is shown when its database has only the actual cost.
- Packaging a release no longer fails when a folder above the source holds a broken `.git`.
- `abacus agents --harness/--state/--repo` now says how many agents it shows and how many the filter hid, instead of the count of the whole fleet above fewer (or no) rows.
- The all-workspaces read reports progress in order, so a progress bar never ends on 199 of 200.
- `abacus tasks list` and `board` take `--project` as one exact name, so a project folder with a space or a comma in its name shows its own tasks.
- The all-projects Tasks summary shows each recent task's real priority instead of P0, and its JSON has the type, assignee and update time.
- The query that lists, boards and searches report back (`query` in their JSON) keeps the quotes a value needs, such as one with a comma or a leading `<`, so running it again finds the same items.
- Insights: a task whose tracker record has no priority counts as P2, the tracker's default, instead of P0.
- Agents: a Claude Code turn the user interrupted is shown as finished, not as still running.
- A second unreadable saved-filters file is set aside beside the first instead of replacing it.
- Tasks: `is:stale` filters the list, as it already did in search, instead of matching nothing.
- Tasks: when the read after a change fails, the list is read again at once instead of showing the old state until the next check.
- Tasks: in the dependency outline, the cursor walks past a task listed on both sides of a cycle instead of jumping back to it.
- `:ctx NAME` says so when two trackers have that name, instead of offering the first one found.
- The `:` prompt's first shift+tab picks the last suggestion, not the one before it.
- Insights: a pinned task no longer holds others or counts as blocked, matching `bd ready` and the task list.
- Insights: a stale export no longer hides the analyzer's own note about what it left out.
- Insights: an issue list with anything after its closing bracket is refused as unreadable instead of being read in part.
- Agents: uncommitted files are counted in repositories that use Git LFS or another required filter.
- The audit log no longer cuts a long setting value in the middle of a character.

### Changed

- The built-in Lambe is 0.25.2 (was 0.21.0), the first bundled Lambe with `lambe act`: `abacus queues add|retry|stop` and `n`, `t`, `s` on the Factory tab now work with the built-in tool instead of answering `incompatible`.
- All workspaces: the copy of each tracker kept on disk is a compact, checksummed binary file instead of JSON, and copies are read side by side, so a warm `abacus workspaces` and the first list `abacus serve` paints spend far less time decoding. The first run after the upgrade reads every tracker once more.
- Ready and blocked follow `bd ready` more closely: a direct child of a deferred parent is not ready, a pinned task neither blocks nor is blocked, a hold is inherited from every parent, and `bd`'s bookkeeping types (gates, molecules and the like) are never ready.
- `abacus tasks update` (and the serve and TUI equivalents) is refused as changed when the title or priority it would replace is no longer the one the plan was made against, instead of overwriting someone else's edit.
- A tracker with a `.beads/redirect` is read whole to see whether it changed. Its own files never showed a change made in the tracker it points to.
- `abacus tasks close` and `abacus tasks reopen` refuse `--title`, `--description`, and `--priority` instead of silently ignoring them. `--project ""` is refused instead of falling back to the default tracker, and a description of only `-` is refused.
- In `abacus serve`, an unknown method sent before `initialize` returns `"not initialized"` instead of `"unknown method"`.
- The command shown by `--dry-run`, a confirm screen or a plan in demo mode is the one `bd` really receives (`bd update ac-12 --json --add-label=ui`, not `bd label-add ac-12 --label=ui`), with its type, reason and guards. Plan digests of demo plans change with it.
- `abacus tasks update ID --description ""` (and `"description": ""` in the serve protocol) clears the description. An empty `--priority`, `--title` or `--status` is a usage error. All of them were silently ignored before.
- Two or more healthy run daemons no longer show Queues as degraded; the summary says how many were merged.
- Large trackers and many projects cost less: `tasks.since` on an unchanged tracker over 5,000 tasks answers an empty delta without a read, requests waiting together share one tracker read, a changed tracker is noticed without decoding its saved copy, insights on large blocked epics take a fraction of a second instead of many, and reading, merging and sorting tasks allocates much less.
- `abacus serve` counts `max_age_ms` from when a read began, keeps no read longer than 60 seconds, and limits the bytes it queues for a client that stops reading.
- `abacus serve` with one tracker selected no longer exports it again to open a task, refresh a list or answer the refetch after a change notice when nothing was written since the last read. Embedded Beads trackers can prove that; other sources are read as before.
- `abacus serve` search reuses that same read, and what it indexed from it, so searching again while typing no longer exports and indexes the tracker each time. It also shares the agents scan of the last 2 seconds instead of running its own.
- Finding projects walks all roots together, shallow folders first, so one very large root no longer hides the others.
- `abacus --help` lists `init`, `up`, `probe` and `where`, and the help of `init`, `up` and `probe` names the program. `abacus completion bash|zsh|fish` now also completes every command's verbs and flags, config keys, and the values of `--format`, `--preset`, `--group`, `--op` and `--theme`; see [Shell completion](docs/install.md#shell-completion). In demo mode `probe presets` is allowed; `init`, `up`, `probe test` and `probe list` are still refused, because they read or change this machine.

### Fixed

- All workspaces: a project that failed briefly comes back by itself, a recovered server-mode tracker no longer repeats an old error, and a check that was cut short no longer looks like a change.
- Finding projects: overlapping roots are scanned once, a folder with thousands of files no longer hides the projects beside them, and git worktrees with relative links are listed once.
- `abacus serve` keeps the first task read of a session for `max_age_ms`, and an older read that ends last no longer replaces a newer one.
- `abacus serve` no longer leaves a `bd` running when it ends while a live-update check is reading.
- An export over 64 MiB is stopped there and reported as too large, instead of running on until it timed out.
- A cancelled insights read is not a Doctor warning.
- `abacus serve` live updates: a project that cannot be read is not announced as deleted tasks when its tracker has no cheap fingerprint, one failed check no longer leaves the all-projects watcher reading everything for the rest of the session, one-time notices are sent later instead of lost when the output queue is full, and a read from before a change or a sleep is not served to `max_age_ms` requests. `tasks.since` reports a task freed when its closed parent's deferral ends.
- `abacus serve` writes: a client that stalls and then dies no longer crashes the server during a write, and a request that ends before its write is sent writes nothing and answers `timeout`.
- A task change `bd` saved before a later step failed is "result unknown", never "not applied". Switching trackers while `bd` runs no longer checks or labels its answer against the other tracker. `bd`'s multi-line warnings no longer hide why it failed, and a missing database is not called a missing task.
- Two workspaces with the same folder name are no longer mixed up in the saved snapshot shown first, a half-written audit line no longer spoils the entry after it, and a huge `limit` in `tasks.list` no longer fails.
- `abacus serve` incremental sync (`tasks.since`, watchers, and snapshot stores): subscribing while tools are still being unpacked or checked now watches the topic as soon as tools are ready; `tasks.since` handles deferral endings, keeps rows for temporarily unreadable projects instead of reporting them as `removed`, includes derived-state changes in `changed_ids`, tracks crossings over 5000 tasks and cheap fingerprints, and avoids serving timed-out or pre-change reads to `max_age_ms` requests.
- `abacus serve` requests and writes: typed member errors with a known request id now reply under that id, `expected_digest: null` no longer skips digest verification, audit-blocked batches report `audit_failed`, setup writes record `via`, slow detections no longer block unrelated subscribe/unsubscribe calls, stuck settings locks time out after 10 seconds, and plan expiry and write-stall checks use monotonic clocks across machine sleep.
- `bd`, `beadslease`, and `lambe` error handling: `bd` permission warnings no longer hide the underlying failure reason, version-commit failures after saving a `bd` change and partial `lambe init` runs report an unknown outcome rather than `"not applied"`, and retry budgets respect outer detection deadlines.
- One hung tool no longer fails every `serve` request: requests share one detection, and after 10 seconds they get the tools that have answered, with the others as "preparing" (a request about the slow tool itself still waits for it) and an `engine.degraded` notification (topic `engine`) when they are in. Commands about one domain (`abacus tasks`, `board post`, ...) check only that domain's tools.
- A bug (panic) in one provider is that provider's error instead of the end of the process.
- A write whose tool finished but whose answer was lost is "result unknown", never "not applied". A workspace or Queues config that was created but could not be remembered, and a repair that got half way, say what was done.
- A saved `tracker_dir` whose tracker is gone is reported even when a parent folder holds another tracker; it is no longer read, or written to, in its place. `config set tracker_dir` with a folder inside a tracker saves the tracker's own folder.
- Closing the terminal during a confirmed CLI write records its outcome, as Ctrl-C and SIGTERM already did (under `nohup` it stays ignored). `setup --json` reports a step that was only partly done as `applied_mismatch`.
- A tracker that `bd status` cannot read shows the reason `bd` gave instead of "no tracker found", and a failed `bd list` keeps the task counts.
- Queues says when a run daemon could not be read, keeps the runs when only the queue fails, refuses a state API version it does not know, and offers its setup step again after one failed check.
- `abacus status` reads the Board once instead of twice.
- `board_url` is a global setting only. A project file `.abacus/config.json` that sets it (a repository you cloned could ship one) is ignored with a note, so it can no longer choose the server the Board CLI is started against with your board credentials. `abacus config set --project board_url` is refused; set it with `abacus config set board_url <url>` or `ABACUS_BOARD_URL`.
- A host or probe polled over HTTP can no longer have its answer kept for longer than an hour: a very large `max-age` or `ttl_seconds` could show an old quota or spend reading until abacus was restarted.

## [0.101.6] - 2026-12-30

### Fixed

- Mac app: opening Factory no longer crashes the app. Factory added a second toolbar search field, which macOS does not allow; it now has its own filter field.

## [0.22.4] - 2026-12-20

The Mac app's Tasks list is a native table that responds faster with many projects, the Agents screen shares one machine scan between requests, and `abacus --version` works.

### Added

- `abacus --version` and `-V` print the version (the same first line as `abacus version`).

### Changed

- The Mac app's Tasks list is a native table with fixed-height rows and reused cells, in place of SwiftUI's `Table`, which measured every row again on each change. On a Mac mini with 100 projects and 4,330 tasks (500 shown) a preset change went from 183 to 62 ms, a reversed sort from 88 to 49 ms, a typed filter from 74 to 19 ms, and a switch to Board from 175 to 96 ms. All the columns stay (Priority included at the minimum window width), with the same sorting from the header, selection, keyboard navigation, type-to-select, row menu, accessibility labels and light and dark. Switching back to Tasks is still about 335 ms, mostly the screen's toolbar (docs/scale.md).
- Every place that names the health check now says Doctor (the CLI, the terminal UI and its search and help), matching the Mac app and docs.
- `--snapshot=PATH.png` (with `--appearance=light|dark`) draws the first window into a PNG after the tasks are on screen and quits, for pictures on a Mac where the window sits behind others.
- Opening a task or its graph in All workspaces no longer reads that project's tracker again when it has not changed: the engine answers from the copy it already keeps on disk (measured with 100 projects of 200 tasks: 0.5 to 1.8 s before, a few milliseconds after).
- `--perf-bench` now times a screen change the way the window does it (`refreshCurrent`, which reads every project again for Tasks) and adds a step for opening Agents while the first read of every project is still running.

### Fixed

- In `--demo` mode the CLI and terminal UI label their output as demo instead of "connected (live)".
- An unknown command or flag now prints one short error line instead of the full usage text.
- A command run by the Mac app's spawn-per-call runner (the fallback for engines without `serve`) could come back with its output empty or cut short when the machine was busy: the exit was reported while the last read of the pipe was still in flight. Each pipe is now read to its end, and the answer is given only when the process has exited and both pipes have ended. This was the flaky `environmentIsScrubbedToTheAllowlist` test (it lost output in 5 of 6 loaded runs of a 400-command stress test, and in none of 20 after the fix).
- The Agents screen no longer waits for one full scan of the machine per request. A scan (processes, session files, git) took 0.5 to 1 s on a machine with many agents, and the watcher, each window and each live refetch asked for their own, served one after another: three requests at once took 0.5, 1.1 and 1.6 s, now they share one scan (a request that arrives during a scan waits for it; one within 2 s of the last gets its answer). Measured against `abacus serve` on a machine with real agents.

## [0.22.3] - 2026-12-16

The Mac app runs one engine instead of starting extra ones when Settings is opened, shows rows and progress while many projects are still being read, and health checks no longer re-read trackers that have not changed. Running `abacus` with no arguments now prints a short quick-start.

### Changed

- Running `abacus` with no arguments prints a short quick-start that begins with `abacus tui --demo`; `abacus --help` still lists every command. The "new here" lines in the help no longer say `abacus setup` creates your workspace (it never creates a tracker).
- `doctor`, setup and the Mac app say what Leases and Queues need in plainer words: a shared lease server (was "coordination hub") and a supervisor config (was "starter setup").
- The engine no longer runs one `bd status` per tracker for every health check when nothing changed. The Mac app asks about every 30 seconds while agents are active; with 100 trackers each ask was 100 processes and about 13 CPU-seconds, and is now none until a tracker changes (trackers in server mode are still asked every time).
- The Mac app no longer waits for change watching to be set up before its first read. `abacus serve` answers `subscribe` without reading any tracker, reads of one tracker at the same moment share one export, and with every project shown together the watcher checks each tracker's change fingerprint and reads nothing (unless a tracker is in server mode).
- The first launch with many projects showed nothing until every project had been read: the app's "what have you read so far" request waited behind the read it was asking about. It is now answered at once, so rows and "Reading projects: N of M" appear while the read runs.

### Fixed

- The Mac app could run several engines at once (four `abacus serve` helpers on one machine, each reading the tracker). Opening the Settings window wrote the unchanged settings back three times and each write started a new engine; an engine replaced while it was still starting, which is slow on a busy Mac, was never ended. Unchanged settings now do nothing, a replaced engine is ended however far it had got, and the app makes its engine and updater once.

## [0.22.2] - 2026-12-16

Mac app Tasks and Agents tables now fit the window instead of scrolling sideways (minimum width 1240), the Mac menu bar can show Doctor and attention counts, the terminal UI saves Kanban and Board filters, and there is an optional Rex plugin, a task export command and Linux packages.

### Added

- Optional Rex plugin installable with Amber (`{ "andrew-bierman/abacus" }`; module in `rex/lua/abacus`). It has the four existing actions plus `abacus_ready` (pick a ready task) and `abacus_status`, and options for the abacus path, tracker, row limit and timeout. It reads `abacus ... --json`, writes nothing and is off unless you add it to your Rex `init.lua`; the copy-a-file plugin in `integrations/rex` still works. Rex has no status-line API, so there is no status widget. Design: `docs/design/2026-12-16-rex-plugin.md`.
- Mac: a menu bar item shows Doctor health, stale leases and runs needing attention, and opens the matching window; `--menu-bar-only` starts with no window. It updates on engine notifications and adds no polling timer.
- Terminal UI: `?` lists the active view's keys before the global ones. Kanban and Board have saved filters like the Tasks list (`ctrl+s` save, `ctrl+o` pick, `p` pin, `d` delete). Board filters persist across navigation and keep unread markers on hidden messages.
- In the Tasks Kanban and Board saved-filter pickers, `P` sets or clears an independent startup
  filter. The cockpit restores it when you first visit that view in a new session.
- GitHub releases include Debian and RPM packages for Linux amd64 and arm64.
- `abacus tasks export --format json|csv|markdown` writes a task list, including closed tasks,
  from one tracker or the built-in demo to standard output.

### Fixed

- Mac: with a task open in All workspaces at the smallest window, the Tasks table keeps Title and Status, always shows the Priority column that carries the sort arrow, and drops ID, Project, Age and Assignee in a fixed order as the table narrows instead of scrolling sideways; long titles end in an ellipsis. The Agents table keeps Agent, State, Task and Last activity the same way. The window's smallest width is now 1240 so Refresh and Change stay in the toolbar with the detail panel open (the Show menu is icon only).
- Mac: Settings > Diagnostics showed the Summary's first line as the first check of every area (the Queues error under Leases) and clipped its "Run checks again" row under the toolbar; both are fixed, and the Summary no longer repeats the headline.
- Queues setup in All workspaces now says to choose the project in Settings (Tracker folder) instead of "run `abacus` inside that project, or pass --tracker DIR".

## [0.22.1] - 2026-12-14

Mac app layout and wording fixes: nothing is cut off at the smallest window width with the detail panel open, every toolbar has one order, the sidebar footer says what to set up or fix, and Graph, Queues and the pickers read clearly. `abacus doctor` also reports platform safeguards that are unavailable.

### Added

- `abacus doctor` (text and `--json`) reports any platform safeguard the system lacks, with a reason and a next step. Operations that need a missing safeguard (configuration and tracker state writes, embedded-tool cache coordination, live tracker reads, process launches) are refused instead of running without it. macOS and Linux provide all of them, so nothing changes there.

### Changed

- Mac app: the sidebar footer says what needs a look and what to do ("Set up Queues", "Fix Tasks", with "+1" for more; the tooltip lists them all) instead of a bare "1 needs attention", which read like the project line in Tasks. That line now says "N projects can't be read", and the Setup card says "Finish setting up". Status pills use normal text on their tinted fill, because coloured text on the same colour was hard to read.

### Fixed

- Mac app: with the detail panel open at the smallest window width, nothing is cut off any more. The Tasks table shows ID, Title, Status, Priority and Age (the Project column in All workspaces) and leaves Assignee, and Priority in All workspaces, to the panel when it is narrow; ids in All workspaces read `ac-12` beside the Project column instead of `fleet:a...`; the Agents table drops Repo, then Branch, then Context the same way, and Last activity is always there.
- Mac app: every toolbar now ends with Refresh, then the search field, instead of Refresh jumping in front of the filter. In Tasks the Change menu (selected task and marked tasks together) sits beside New Task, so nothing falls into the overflow chevron at 1080 wide; it used to be a second Change item that overflowed once a task was selected.
- Mac app: the detail panel of Tasks and Agents runs to the bottom of the window beside the status bar. In light mode a strip of another colour showed under it.
- Mac app: History's task id and Show button are in the toolbar (a second row under it is gone), and History says what to do when no task is chosen instead of showing Loading forever. Graph's depth is in the Scope menu and its counts are at the foot of the screen; Settings' General and Diagnostics switch sits in the toolbar; the Agents token rate is a line beside CPU and memory instead of a half-empty card, and CPU, memory and load no longer wrap; Kanban columns are narrower so four fit at 1080 wide.
- Mac app: Queues lists an issue that needs attention once, with its run line beneath it, instead of again under Runs. In Graph, dashed cycle edges route around task cards and never cross a label. In Tasks the Title column keeps its width and Priority, Age and Assignee drop out as the window narrows (sorting still works). Pickers name what they do ("Group by Status", "Show Open", "Sort by Priority"). The New/Change sheet heading is a plain header, the Engine row on the "could not start" screen no longer repeats the banner, and Settings puts the long Interface list after the settings people come for.

## [0.22.0] - 2026-12-10

Mac app updates from 0.21.4 and later now download a few MB instead of about 200 MB, and the Mac app gets sortable Tasks headers, tidier toolbars and sidebar, a project picker for New Task in All workspaces, and a selection that survives a restore.

### Fixed

- Release publishing now requires the tag to match the requested version, so manually published archives carry the release-tag identity that `abacus update` verifies. The README documents the attested assets, how a failed verification preserves the installed executable, and how to opt in to checksum-only updates for legacy releases.
- Mac app: the Kanban "Group by" and the Graph "Scope" menus showed an empty box (the chosen value had no label); they now show it with an icon, like the Tasks "Show" menu. In the Tasks toolbar the New Task button sits apart from the list controls (a flexible gap on macOS 26 and later), and the Tasks table's columns can shrink to fit beside the inspector at the minimum window width (the Assignee and Age columns were pushed off to a horizontal scroll).
- Mac app: the Tasks table's column headers sort now. Click Title, Status, Priority or Age to sort by it and click again to reverse; the header arrow shows the active sort and direction, and the Sort menu and the header are one setting (a selected task stays selected). Before, the headers did nothing and the only way to sort was the toolbar menu. A saved sort the engine does not know is dropped when a window is restored instead of failing the list.
- Sorting by title or type orders numbers inside the text as numbers ("task 2" before "task 10"), ids that tie are ordered the same way (`ac-9` before `ac-10`), and a task with no type sorts last in both directions (it sorted first). This is the order of `abacus tasks list --sort`, the Mac app and the terminal UI.
- Mac app: File > New Task in All workspaces now asks which project the task goes to (a picker of the projects that can be read, starting with the selected task's project) and creates it in that project's tracker. It used to fail with "no beads database found" because the task was sent to the working folder. The review says "create a task in PROJECT"; the serve `plan.task.create` takes an optional `project`.
- Mac app: after a relaunch in All workspaces the selected task, the history task and the marks come back with the section. Restoring the scope cleared the selection a moment after it was restored.
- Mac app: the Board row's two-bubble symbol was wider than the sidebar's icon column and nearly touched its title (a 3 pt gap against 5 to 9 pt on the other rows); it now uses a single bubble, so every row keeps at least 5 pt between symbol and title.

### Changed

- Mac app: updates download a few MB instead of about 200 MB. Each release now also publishes small update files (deltas) from the three releases before it; the updater uses the one that matches the version you have and falls back to the full download if it cannot (more than three releases behind downloads the full dmg). Nothing changes for you: if you are on 0.21.4 or later, the update to 0.22.0 is already small.

## [0.21.6] - 2026-12-10

Right-click on an error in the Mac app copies the whole error: message, detail and versions.

### Fixed

- Mac app: right-click on an error message now offers "Copy error" and copies the message with its detail and versions. 0.21.5 added the menu, but the selectable text showed the system menu on top of it, whose Copy copies only the selected words; error messages are no longer selectable (the Copy error button and the menu copy all of it).

## [0.21.5] - 2026-12-10

The Mac app's "need attention" line follows an Exclude at once, and an error can be copied with its details from the right-click menu.

### Fixed

- Mac app: after you Exclude a project (or press Refresh) the "N projects need attention" line follows the new project list; it used to keep the old one until the next launch. Right-click on an error message offers "Copy error", which copies the message with its detail and versions (the system menu copied only the selected text).

## [0.21.4] - 2026-12-09

Manage > Exclude works in the Mac app, and projects that are only not set up on this machine stop counting as unreadable everywhere.

### Fixed

- A project with no database on this machine (a clone, a git worktree) is no longer counted as "could not be read" by `abacus doctor`, `status`, the task lists or the overview: all of them sort a failed read in one place. These projects are counted apart: `not_set_up` (additive, in the Tasks report and the overview JSON), a "Projects not set up on this machine" list under `doctor --verbose`, and their own heading in `abacus workspaces --unreadable`. The Mac app's Diagnostics line shows "N not set up on this Mac" on its own.
- A project that really failed no longer shows the vague "no tracker found here" for the whole read: the cheap count read that doctor makes keeps its failure memo apart from the full read's.
- Mac app: Manage... > Exclude... works. The review of a change to the `exclude` (and `include`) setting was refused with "Nothing was changed. That change is not valid." because the app's list of settings it may change lacked them; a test now checks every setting the app edits against the engine's `config list`. The review shows the one setting that changes and nothing in the project is touched.
- Mac app: the Copy error of a change sheet said "Abacus , engine unknown"; the versions now reach every sheet.
- Mac app: a project that really failed shows the engine's reason (not the vague "no tracker found here") with a next step and a Copy details control. 
- Mac app: counts read correctly in the singular ("1 project needs attention", "1 reply", "1 closed task hidden"); the footers "Tasks: N of M" and "Showing N of M" no longer say "1 of 1 tasks".
- Mac app test: two windows joining one shared read no longer race.
- Mac app: Settings > Diagnostics shows "N not set up on this Mac" on its own line, apart from the projects that need attention.

## [0.21.3] - 2026-12-09

The Mac app opens every task of All workspaces, says calmly which projects need attention, and lets you copy any error.

### Added

- Mac app: errors and notices can be copied. Their text is selectable, each has a small Copy control and a right-click Copy that puts the message, the technical detail line (the request and the field that failed, never a value) and the app and engine versions on the clipboard. This covers the banners above lists, Doctor and Diagnostics problems, the status bar note, the welcome screen problem and the results of a change sheet.

- Mac app: projects that cannot be read are no longer something you have to guess at. When some project of the All workspaces list really failed, one quiet line above Tasks says "N projects need attention" with Manage... and a dismiss button. Manage (also in Settings > Diagnostics) lists each project with the plain reason, the one command that would help as text you can select or copy (Abacus never runs it), and Exclude..., which only adds the project to the `exclude` setting after the usual review. Clones and git worktrees that merely have no database yet are listed under "Not set up on this Mac" and never raise the line.

### Fixed

- The Mac app opens every task of the All workspaces list. Details, History, the graph, the inspector and every change (close, reopen, comment, priority, assign, label, edit, dependency, and a marked batch) used to be refused for a task from another project, because its id is `project:id`; the app now sends that id and the engine reads and writes that project's own tracker. A change goes only to the project named in the id (a plan shows `Project: NAME`), a dependency or a batch across two projects is refused with a plain message, and a project that cannot be opened says why (for example "its database was never created on this machine") with the one command to run. Additive in the engine: `tasks.show`, `tasks.graph`, `tasks.history` and every `plan.task.*` / `plan.tasks.bulk` accept `PROJECT:id`; bare ids work as before. `abacus tasks history PROJECT:ID` works too, and a project name that holds a colon is understood (the last colon ends the name).
- A project whose tracker files are here but whose database was never created on this machine (a clone, a linked git worktree) is no longer counted as "could not be read" in the tasks warnings and the doctor's Tasks line: nothing is wrong with it. `abacus workspaces --unreadable` still lists each one with the command that sets it up.

## [0.21.2] - 2026-12-09

Fixes "The answer could not be read" for tasks picked in All workspaces, makes real unreadable answers say what to do, and evens out spacing in the Mac app.

### Fixed

- Mac app spacing: the Agents screen no longer has a 52 pt empty band under the toolbar (the inspector now wraps the whole screen, as on Tasks, so the host and rate-limit strips sit right under it and the table header is not blurred). Cards and panels (Insights, setup steps, Welcome, rate limits) share one inset instead of text almost touching the card's edge, and their titles are real headings. History's task field no longer touches the toolbar, and the sidebar's Health row and the status bar stand off the window's bottom edge together.
- The Mac app no longer shows "The answer could not be read" for History, the graph and the task details after you pick a task in All workspaces. A task there has an id of the form "project:id", which one workspace's engine cannot look up; the app asked anyway and showed its own refusal as an unreadable answer. It now says "This task is from the All workspaces list. Its details, history and graph need This workspace: switch Tasks to it and choose the task again." and asks no engine. The Tasks inspector for such a task says "Details need one workspace" instead of loading forever.

### Changed

- A real "could not be read" in the Mac app now says what to do: the message gives one next step, a Try again link sits next to it, and Settings > Diagnostics lists each screen whose answer could not be read with the request and the field that failed (never a task's text) and puts the same lines in Copy report. A too-large answer says to open one project or leave projects out (`abacus config add exclude PATH`). An unknown write result says to refresh.
- The doctor, when asked by the Mac app, compares the app's version with the engine's: "Abacus 0.21.0 is open with engine 0.21.1" with the fix to quit and open Abacus again (or update it). Additive: one more check, `app and engine`, under Installs.

## [0.21.1] - 2026-12-09

Fixes the Mac app quitting when you click Relaunch to finish an update.

### Fixed

- The Mac app no longer quits when you click Relaunch to finish an update. It started the new copy and then crashed instead of relaunching, because the code that waits for the new copy to start ran on the wrong thread. It now starts the new copy, quits only after that copy is up, and ignores a second click while it starts. A test now guards this kind of callback.

## [0.21.0] - 2026-12-08

The Mac app opens more than one window (Command-N is now New Window), sidebar clicks work again on macOS 27.2, the engine is lighter and faster with many projects, and projects abacus cannot read now say why.

### Added

- The Mac app opens more than one window. File > New Window (Command-N) gives another window with its own section, selection, filters and inspector, and "Open in New Window" is in the context menu of a task, a sidebar row and the project filter. All windows share one engine and one set of reads, so a second window costs no extra helper process and no second read of your projects; a changed setting or the demo switch moves every window at once. New Task is now Shift-Command-N (Command-N is New Window). Windows come back as they were, one by one, and the system's Window > Merge All Windows turns them into tabs.
- The Mac app shows "Reading N of M projects" with a determinate bar while the first read of every project runs. `Abacus --perf-bench=PATH` times the app on its own data and writes the report as JSON; the budgets are in docs/scale.md.
- `abacus workspaces --unreadable` lists the workspaces that could not be read, each with the reason in plain words and one command to try. The doctor line "N projects could not be read" points to it. Additive JSON: `problem` and `suggest` on an unreadable workspace in `workspaces`, and `excluded` on the report.
- Settings `exclude` and `include` (global only) leave trackers out of the all-workspaces view or bring one back, and `abacus config add|remove KEY VALUE` changes one entry of `roots`, `exclude` or `include`. Nothing in a tracker or on disk is touched.
- `abacus serve`: a cached all-projects `tasks.list` carries `progress {done, total}` while the read of every project is still running, so the Mac app can show how far it has got. Additive.

### Changed

- The scan for workspaces skips folders starting with `_` and `*.bak` / `*.backup` folders, as it already skipped hidden ones.
- A workspace whose files are in the folder but whose database was never created on this machine (a fresh clone, or a git worktree, of a repository that commits its `.beads` folder) is no longer run through the tracker tool: it is reported at once as "its tracker files are here but its database was never created on this machine", and a stopped database server as "its database server is not running". Before, every such folder was a tool process that ended in "no tracker found here".
- Less work and memory while many projects are read. The engine no longer decodes a project's saved copy from disk again when it already holds it in memory (the Mac app asks for what has been read so far every couple of seconds during a first read: 92 ms and 72 MB down to 12 ms and 40 MB for 100 projects of 200 tasks), reading an export copies each task's text once instead of twice and allocates a line buffer once, and a read starts with the projects that changed most recently and leaves the ones that failed last, so a partial list shows the active work first.
- The engine behind the Mac app keeps much less in memory for the all-projects view: it drops the free text of tasks (description, notes, comments) that the lists never show, keeping only whether a task has a description and its comment count. On 100 projects and 20,198 tasks the memory in use after a read went from 117 MB to 26 MB. Nothing visible changes. See `docs/design/2026-12-09-lazy-task-text.md`.

### Fixed

- The Mac app's sidebar rows can be clicked again on macOS 27. Each row's selection tag was set before its badge, which macOS 27 no longer honours, so no row took a click or showed as selected (Command-1 to Command-0 and the Health row still worked). `scripts/mac-sidebar-click-check.sh` clicks every row of a running build and checks the section changes.
- An upgrade no longer throws away the saved copy of every project. The copies were tied to the build, so the first launch after each release read every project again (minutes of engine work at 100 projects). They are now kept under the tracker's change fingerprint and a schema number that changes only when the file's shape does. The first launch of this release still reads once, because the file shape version moved.

## [0.20.6] - 2026-12-08

A speed patch for the command line: `abacus doctor`, `status` and `tasks list --all` stay fast when many project folders hold a tracker that cannot be read, and `tasks list` can page.

### Added

- `abacus tasks list --limit N --offset N`: a window of the rows, with the same JSON as `abacus serve` (`matched` and `total` still count the whole list; the report says `offset` and `limit`). The text header says which rows of the matches it shows. Not combined with `--tree`.

### Changed

- `abacus doctor`, `status` and `tasks list --all` are much faster when many folders hold a tracker that cannot be read. A failed read is remembered on disk for 10 minutes (or until the folder changes), the scan for trackers is reused for 60 seconds, snapshots up to 32 MiB are kept, and Tasks, Leases, Queues, Board and Agents are read side by side, each probe with its own 8 second limit. `doctor` asks each tracker for its task count instead of reading every task, so its Tasks line shows the total only ("abacus status has the breakdown"); `status`, the cockpit and the Mac app keep the same derived counts as before. Unreadable folders are one line ("N projects could not be read") and `doctor --verbose` lists them; `tasks list --all` names at most 3 and counts the rest. On a machine with 97 trackers (83 unreadable) and 20,198 tasks, `doctor` went from 9.8 s to 1.1 s warm (4.0 s cold), `status` from 8.5 s to 2.2 s, `tasks list --all` from 4.1 s to 2.1 s warm. Additive JSON: `tasks.unreadable` and `overview.unreadable`.

## [0.20.5] - 2026-12-08

A speed-and-reliability patch: big task lists are much lighter to use, the Mac app finds your tools when started from Finder, and Diagnostics tells the truth about what needs attention.

### Added

- Reload background service: when the Queues service check warns that the service's PATH lacks your agent runner, Diagnostics offers the fix as a button in the Mac app and `S` in the cockpit. It asks first, says exactly what it does (reinstalls the launchd or systemd unit of the Queues supervisor, keeping the config it already runs) and runs through the tool bridge. It is never run automatically.
- Mac app launch options `--health-state=ok|attention[:N]|blocked|preparing|setup` and `--update-state=available|ready|relaunch` show a sidebar footer state for screenshots, like `--section`.

### Changed

- Many tasks are lighter to use. The terminal's Tasks list draws only the rows on screen (a frame of about 20,000 tasks went from 180 ms to under 20 ms, and a cursor move from 170 ms to 14 ms). The engine behind the Mac app can answer a change of view (filter, sort, tab) from the read it just made instead of reading every workspace again (3 to 7 s down to under 0.1 s with about 20,000 tasks), and the Mac app's task list now loads 500 rows at a time with a Show more button, and no longer redraws when a refresh found nothing new.
- `abacus serve`: `tasks.list` takes `limit` and `offset` (a window of the rows; `matched` and `total` still count everything, and the report says `offset` and `limit`) and, with `tasks.list`, `tasks.tree` and `tasks.board`, `max_age_ms` (accept a read at most that old; the default reads fresh). Additive; the command line's JSON is unchanged.
- Built-in tools updated: lambe 0.15.1 (its diagnostics report the service's real settings and PATH) and beads-lease 0.3.1 (a default identity when none is set, friendlier diagnostics on a fresh machine).

### Fixed

- The Mac app and anything started from Finder, launchd or cron can now find the tools you installed. They run with a minimal `PATH`, so Queues could not find your agent runner (opencode, claude, codex), Rex looked missing and Homebrew or bun tools were invisible. When `PATH` looks minimal, abacus asks your login shell for its `PATH` once at startup (three seconds at most, never hangs), merges the usual install folders, and uses it for every tool it runs. Nothing is written; `ABACUS_LOGIN_PATH=0` turns it off. Doctor says `PATH: using your login shell's PATH` when it applied. See `docs/where-abacus-writes.md`.
- Diagnostics no longer says Ready while a check failed. A section with a failed check reads `needs attention` and the summary reads `Needs attention` (before the first-run setup is finished, not-set-up checks stay skips). Section headings drop the redundant `(ready)` and show a word only when something is wrong, in `abacus doctor`, the cockpit, the Mac app and the copied report.
- Agents appeared twice in Diagnostics (process scan and live session monitor): they are one section now. The JSON report is unchanged.
- A missing agent runner reads `Your agent runner "opencode" was not found. Install it or choose another.`, or says it is installed but not on the PATH the app runs with, and names the setting (`acp.agent` or `acp.command` in the Queues settings file).
- Vercel Board is just Board in Diagnostics and the tool list.
- Diagnostics checks the Queues config the background service actually runs (read from its launchd or systemd unit; Abacus's own when there is no unit) and says so, instead of warning that the unit "points at a different config". A deliberate unit is never overwritten: the old advice to run `service install --force` is gone for that case.
- Mac app sidebar spacing: the Health and update rows at the foot of the sidebar now line up with the section rows above them (same icon column, same rounded selection highlight, no more full-width slab against the window edge), "Relaunch to finish" and "Update available" stay on one line (a narrow sidebar drops the version before it wraps the title), and the sidebar is at least 200 pt wide (it was 170) with 220 pt as the default.
- The Mac app no longer sits on a bare spinner while many projects are read. The window and sidebar show at once, each screen fills in when its own data arrives, and the first screen is read before Doctor (the health dot). A screen that is still waiting after 15 seconds says so, says what it is waiting for, and offers Try again.
- A reopened window shows the tasks of every project from the last read straight away, then updates them. The engine keeps each project's last read (new `cached` option on the all-projects task reads, see `docs/serve-protocol.md`).
- Reading many projects is much faster when some are broken: a project that failed to read is not asked again for 30 seconds (or until it changes), and the scan for project folders is reused for 30 seconds. On a machine with 97 projects, 82 of them broken, a repeat read went from about 3 seconds to about 1.

## [0.20.4] - 2026-12-08

A wording patch: `abacus doctor` stays in product terms and shows no tool names or temporary folders when all is well.

### Fixed

- Doctor no longer names tools or shows temporary folders when all is well: the `Built-in tools: 5 of 5 ready` line and the component list appear only when something needs a look (or with `abacus doctor --verbose`), a built-in tool's unpacked location reads `built in`, and the Queues and Leases checks use product words (`configuration`, `task tracker`, `supervisor`, `hub wrapper`) instead of tool names. Fixes that ran a built-in tool's command now say `abacus tool lambe ...`.

### Changed

- Dependency updates: lipgloss and bubbles (terminal UI).

## [0.20.3] - 2026-12-08

A tooling-and-polish patch: agents get a built-in `abacus tool` bridge and skill, Doctor becomes Diagnostics inside Settings, and Mac updates handle an app replaced while it is open.

### Added

- `abacus tool NAME ARGS...` runs a tool abacus carries (bd, beads-lease, lambe, board, abtop) or Rex exactly as it is, with its input, output and exit code passed through and the project, actor and Queues config already set, so agents can use a tool's whole CLI without knowing paths. `abacus tool list [--json]` shows each tool, which copy is in use and what it is for. It skips abacus's confirmation and `--dry-run`; with several projects and none chosen, `tool bd` asks `which project? use --project NAME`. Design: `docs/design/2026-12-09-tool-bridge.md`.
- `abacus skill show|path|install`: a short agent skill (built into the binary, so it matches the version) that teaches agents to use abacus and `abacus tool NAME --help`; `install` writes it to `~/.claude/skills` and `~/.agents/skills` only after you confirm.
- Use your own copy of a tool: the `bd_path`, `beads_lease_path`, `lambe_path`, `board_path`, `abtop_path` and `rex_path` settings (global only; the `ABACUS_*_BIN` variables still win). Every read, the cockpit and `abacus tool` use the same program. A version other than the tested one is never refused; `tool list` and Doctor add one line, `untested version: abacus may misread task data`.

### Fixed

- Mac app updates: after `brew upgrade --cask abacus-app` replaced the app on disk while it was open, the running copy offered an update that failed with "An error occurred while launching the installer". It now says "Relaunch to finish" instead, and any update that cannot be started shows one plain message with Try Again, Download from GitHub and Copy Details (and the `brew upgrade --cask abacus-app` command for Homebrew installs) instead of Sparkle's wording.

### Changed

- Doctor is now Diagnostics and lives inside Settings instead of being a screen of its own. Mac app: Settings has General and Diagnostics pages; the Health item at the foot of the sidebar (and the Welcome screen when something is broken) opens Settings > Diagnostics, so does Help > Diagnostics (Shift-Command-D); Diagnostics has Run checks again and Copy report, and every check shows an icon and a word, not color alone. Terminal cockpit: `D`, `:doctor` and search open Settings on its Diagnostics pane (`tab` switches to the Interface pane). `abacus doctor`, `abacus tui --tab doctor` and the Mac `--section=doctor` launch argument keep working (`diagnostics` is accepted too, and the Mac app has `--settings-page=diagnostics`).
- Diagnostics, the terminal Settings panes and `abacus doctor` speak in product terms: areas and checks are titled Tasks, Leases, Queues, Board and Agents, and the built-in tools with their versions and paths sit under "Built-in components" (collapsed in the Mac app and the cockpit, shown by `abacus doctor` only when one has a problem; `--json` is unchanged and Copy report still includes them). A tool is named only where you can configure it or a fix needs its name.

## [0.20.2] - 2026-12-08

A speed-and-polish patch: `abacus doctor` and `abacus status` are much faster with many projects, and the demo setup shows the real first run.

### Fixed

- `abacus doctor` and `abacus status` are much faster when many projects are found: linked git worktrees that share their main checkout's tracker are read once instead of once each, unchanged trackers are not read again (the same on-disk snapshots as `tasks --all`), and one slow or broken tracker is a single warning for that project (30 second limit) instead of stalling the report. On the author's machine `doctor` went from 22 s to 6.5 s cold and 5.3 s warm (`docs/scale.md`).
- Doctor no longer says "Graph insights could not be read" when every project is shown together; Tasks says "per project: open one project to see its graph insights" instead.
- `abacus setup --demo`, the serve demo and the Mac app's demo setup now show the real first run: projects found and shown together, Leases set up with a default actor, and Queues as the one step left (they used to show "No project found yet" and a needed actor name). The Queues step, when it cannot be planned with every project shown, now says it needs one project instead of "Tasks has no usable tracker".
- Doctor: a stopped coordination hub database is one plain line with what to do (`bd dolt start`) instead of the tool's warning and circuit-breaker log lines, and a board you have not chosen is skipped as optional instead of warned about. The Leases actor already defaults from your user and machine names; a test now pins that the bundled lease tool receives it (abacus has no lease write path, only reads).

## [0.20.1] - 2026-12-08

A fix-and-polish release: a new Mac app icon, a calmer first run (Doctor says "Finish setup" instead of failing), every project's tasks shown together by default, and a Tasks toolbar that fits at the smallest window width.

### Changed

- The Mac app icon (and the README logo) now sits on a deep violet gradient instead of near-white, so it stands out in the Dock and Finder in light and dark mode.

### Fixed

- Abacus now shows every project's tasks together by default instead of asking you to pick one. With no tracker selected (not inside a project, no `--tracker`, no `tracker_dir`) it reads every Beads tracker found under `roots` (default `~/Code` and the usual project folders), read only. `abacus setup` reports "N projects found, showing all" as done, the Tasks "No project found yet" guide appears only when nothing is found at all (and then says to set the folder that holds your projects), and `abacus tasks list` and `board` gain `--project NAME` to filter. The Leases actor name is chosen from your user and machine names with no setup step, and Leases, Queues and Board left unset are information on their own line, never "needs attention". Running inside a project or `--tracker DIR` still narrows to that one tracker.

- Doctor no longer reports a fresh install as broken. Before first-run setup is done (no tracker connected yet) and while nothing is actually wrong, `abacus doctor`, the TUI Doctor panel and header indicator, and the Mac Doctor footer show "Finish setup" with no failure count, and checks that only wait for setup (no queue config, no actor name, no hub wrapper, no tracker, no board selected) are `skip` with the next step instead of `fail` or `warn`. `abacus doctor` exits 0 in that state; a broken or unusable tool, an unreadable or invalid config file, or the same checks failing after setup still fail and exit 1. The doctor report gains an additive `overview.onboarding` field.
- Mac app: the Tasks toolbar fits at the smallest window width. Nothing falls into the `>>` overflow menu any more: where the tasks come from (workspace and project) is one icon menu, the List/Tree switch and the action buttons are icons with tooltips, and the filter field shrinks before any button is pushed out. Launch options `--section=NAME` and `--window-size=WxH` (also with a space) open the app on a screen at a size, for screenshots.
- `abacus update --check` now gives the next step that works for the copy you run: `brew upgrade abacus` for a Homebrew install, "update from the app (Abacus > Check for Updates)" for the engine inside the Mac app, and `abacus update` only for a plain binary. It used to always say `abacus update`, which Homebrew and app copies refuse.

## [0.20.0] - 2026-12-08

### Added

- Mac app: in All workspaces, Tasks has a Project column and a Project picker (one project or all), and Board cards show their project. The picker adds a `workspace:` term to the filter, so the filter box and the picker agree.

### Documentation

- `docs/release-acceptance.md`: a dated clean-Mac acceptance of the Mac app `.dmg` with exact repeatable steps, what was seen and what was not.

## [0.19.0] - 2026-12-07

### Changed

- Built-in tools re-pinned: Lambe 0.15.0 and beads-lease 0.3.0 (beads-lease now ships as `beads-lease-OS-ARCH` archives).
- `abacus workspaces` lists, per project, the Queues daemons that belong to it (new optional `queues` field: `instance`, `machine`, `queued`), matched by the `project_dir` and `config_path` that `lambe global --json` now reports. Daemons on a user-level config belong to no project, and an older Queues tool shows what it showed before. Read only; see `docs/where-abacus-writes.md`.

### Added

- Queues reads every live run daemon on the machine when there are several and none is chosen (one per project), merged into one view with a note, instead of failing with "several live daemons found"; `--lambe-config` still reads one. The Leases how-to-connect text now also names the config-file key the built-in beads-lease reads. The scope matrix is verified against the real tools (`docs/design/2026-12-09-subtool-scope-matrix.md`).
- Rex is now checked against a real Rex 1.0.1 (API revision 31) as well as 0.1.0-preview.25: the supported API window is 10 to 31, so Doctor no longer calls 1.0.1 "newer than checked". On a real Rex the blocked and working states of the tab status were seen from the real program and drawn in Rex.app (a blocked tab shows its reason in place of its title, with a dot; a working tab shows a three-dot mark), `-S` to a remote host and `abacus rex layout` inside that host's terminal work, and a new opt-in test (`ABACUS_REX_REAL_HOST`) runs the workspace read against a real host. `docs/tool-contract.md` has what was and was not seen.
- Terminal cockpit: a first-run screen, like the Mac welcome. With no tracker to read it opens once over the tabs: what abacus found (the setup report), the trackers it can already see to pick from (confirmed with `y`, nothing created), the exact commands to run, `d` for demo data, `c` to continue and `q` to quit. `:welcome` reopens it; `ui.hidden_views` accepts `welcome` (and Settings has a "First-run screen" row) to turn the automatic opening off.
- Terminal cockpit: switch between demo data and your own without restarting (`ctrl+d`, `:demo`, `:live`); the tab, size and command history stay, your own session is kept while the demo shows, and settings (`ui.*`) apply again on the way back.
- A pseudo-terminal test drives the real `abacus tui --demo` in tmux with real SGR mouse reports (tab click, wheel, row click, column heading click); skipped without tmux.
- `abacus update` verifies the build provenance attestation as well as the sha256: it looks up the attestation GitHub holds for the downloaded archive's digest and checks it with sigstore-go against this project's release workflow at the release tag (the Sigstore public-good trusted root is loaded through TUF; nothing is cached or written). A release with no attestation (those before 0.14.0) is refused with the exact command to install it on the checksum alone, `abacus update --checksum-only --version vX.Y.Z`; a failed verification is always refused. If the attestations API cannot answer (rate limit, offline) and `gh` is installed, `gh attestation verify` is used instead. The binary grows by about 12 MB (grpc, protobuf, the Rekor client and the TUF client come with the library).
- The release SBOM lists what is compiled into the bundled tools: the Go modules of `bd`, `lambe` and `beads-lease` (read from each binary's embedded build info at release time, `scripts/tool-deps.sh`) and the npm packages of the Board CLI (from its lockfile), each with a purl and a `DEPENDENCY_OF` relationship to its tool. `abtop` (Rust, no readable build info) is listed as a tool only.
- Reproducible release archives: `-trimpath`, `-buildvcs=false`, every timestamp is `SOURCE_DATE_EPOCH` (the tag commit's time), archives are written with a deterministic archiver. Built twice in different directories, all four archives were byte-identical. The release workflow rebuilds linux/amd64 from a copy of the source and fails if the sha256 differs (`scripts/check-reproducible.sh`). See `docs/reproducible-builds.md`.
- The Mac app is universal (Apple silicon and Intel): the release attaches `Abacus-<version>-universal.dmg` (replacing `Abacus-<version>-arm64.dmg`), with both engines inside one helper and the appcast pointing at it. The Homebrew cask follows it. An installed arm64 app updates to the universal one through Sparkle.
- The release workflow runs the macOS archive acceptance script (`scripts/release-acceptance-macos.sh --signed`) on the signed `darwin/arm64` archive in the existing `sign-macos` job; a failure stops the release before publish.
- `docs/platforms.md`: the supported platforms (macOS arm64 and Intel, Linux amd64 and arm64) and the decision on Windows: WSL2 only, no native build, with the reasons.

- Doctor warns when more than one `abacus` is on PATH (for example `~/.local/bin` from the installer and `/opt/homebrew/bin` from Homebrew), since the copies drift apart in version. The warning shows which copy is running, which one wins on PATH, each copy's version and a one-line fix; symlinks to the same file count once and a single install shows nothing. It appears in `abacus doctor`, the terminal Doctor panel and the Mac app's Doctor.
- Mac app, first run: the Welcome screen no longer offers to "Create a workspace". It looks (read only) in the usual project folders (`~/Code`, `~/Developer`, `~/dev`, `~/Projects`, `~/src`, `~/repos`, `~/work`, `~/GitHub`, `~/git`), lists the projects it found with one button, "Show all of them", and saves that folder as `roots` after a review. With none found it asks for "the folder that holds your projects"; "Open just one project..." and "Try demo data" remain. The Mac app never creates a tracker (a half-made one from an earlier version is still repaired). `workspaces` on `abacus serve` takes an optional `suggest` flag for this.
- Mac app: every review sheet starts with one plain sentence of what changes ("Abacus will remember ~/Code as the folder that holds your projects. No project files are changed."); the commands and `apply plan_... expected_digest ...` moved into a collapsed Details section.

- The installer script stops with a pointer to `brew upgrade abacus` when Homebrew already manages abacus (`--force` installs anyway), and prints the same duplicate-install warning after an install if another `abacus` is on PATH.
- All-workspaces view at scale. `abacus workspaces`, `tasks list|summary --all`, `status --all`, the terminal's `A` and the Mac app now handle 1,000 trackers: the scan limit rose from 200 to 2,000 workspaces (20,000 folders), 8 trackers are read at once instead of 4, and what was read from each workspace is kept under its change fingerprint (in memory in the terminal and the Mac app, and on disk in `state/workspace-cache/` for commands, with `ABACUS_SNAPSHOT_CACHE=0` to turn the disk copy off), so a refresh with nothing changed reads nothing: 1,000 workspaces warm take 0.3 to 0.7 s. A read that reaches the 2 minute limit keeps what it read and lists the rest as not read, and the next run carries on from there; scan notes are capped at 20; a terminal shows `reading workspaces N/M`. Measured numbers, limits and how to reproduce them: `docs/scale.md`; `scripts/gen-scale-trackers.sh` and `scripts/measure-scale.sh`.

### Fixed

- Terminal cockpit in the ASCII theme (`ABACUS_ASCII=1`, `TERM=dumb`): a click on a list row moved the selection to the wrong row (the panel's title row was taken for the cursor row) and clicking a column heading did nothing. Found by driving the real program in a pseudo-terminal.

## [0.18.0] - 2026-12-07

### Added

- Settings screens for what to show. In the terminal, `,` opens Settings: tick or untick tabs, Tasks views, columns, key hints and the Doctor wording; changes are reviewed, saved to this project's file (or the global one outside a project) and applied at once. Mac Settings has an Interface section with the same choices and a Show everything button; `abacus config unset ui` (or `config set ui ""`) does the same from the command line. The Mac app now sees a project's overrides too: `config.show` returns the settings in effect for the engine's folder, with where each came from.
- `abacus where` (and `where --json`, schema `where`): every path abacus reads or writes, the app home and why it is there, and what it never touches. New `docs/where-abacus-writes.md`; setup output points at it before any write.
- One app home. Everything abacus owns (settings, audit log, recent trackers, tools) now defaults to `~/.abacus`, moved with `ABACUS_HOME`; you are never asked for a folder. Installs that already have the XDG folders keep using them untouched. (The global `home` setting is read, but `config set home` is added with the settings work; until then edit the key by hand.)
- Mac app: updates in place. Abacus checks GitHub for a new version at launch and about once a day without opening a window, shows "Update available" in the sidebar and the app menu, and a click opens the update window with what changed in that version, Install and Relaunch, Skip This Version and Remind Me Later. Check for Updates is in the app menu (Shift-Command-U); Settings > Updates shows the app and engine versions, when it last checked, Check Now, and two switches (check automatically: on; download and install automatically: off). An update waits to restart while a change is being applied or a review is open, and never touches running agents or leases. The first release with this is installed by hand (or with brew) once. Built on Sparkle 2; the release adds a signed `appcast.xml`. Design: `docs/design/2026-12-07-mac-updates.md`.
- Terminal cockpit: a one-line "Update available: vX.Y.Z. Run: abacus update" hint on the footer when a newer release exists (Homebrew installs are told `brew upgrade abacus`, the engine inside the Mac app says it updates with the app). It reads the latest release number from github.com at most once a day, and never in demo mode, in CI, without a terminal or on a development build. New setting `update_check` (on by default; `abacus config set update_check off`, or `ABACUS_UPDATE_CHECK=0`). `abacus update --check` is unchanged.

- Setup offers a tracker that already exists (the ones you opened recently, then those found under your project folders or `~/Code`) as "use this tracker" before anything else; it only remembers the path.
- `abacus workspaces` shows, per project, whether it has its own Queues (`.lambe/config.yaml`) or Leases (`.beads-lease/config.json`) config (new `lambe_config` and `lease_config` fields); `where` lists them read only.
- Task changes are routed to the project that owns the task: `tasks create|update|close|reopen|label|assign|priority|dep|comment|bulk --project NAME`, or an id written `NAME:id`. `tasks create` with no tracker in reach asks which project (default: most recent) and never creates in an implicit global tracker.
- `home` is a registered global-only setting (`config set home DIR`; `ABACUS_HOME` wins). Existing files are not moved: `where` lists the folders left behind.
- A test runs the real program in a clean home and asserts that read commands leave nothing outside abacus's own folder.

### Changed

- Mac welcome: "Choose a folder..." is now an advanced link; the checklist leads with finding your project trackers.

- abacus no longer offers to create a tracker of its own: it finds the trackers in your projects (the folder you run it in, `--tracker`, or `roots`). A workspace tracker made by an earlier version keeps working; `ABACUS_NEW_WORKSPACE=1` offers creating one again. The Mac welcome row reads "Projects".
- `abacus update` refuses for the engine inside the Mac app (it updates with the app) and says so.
- The `abacus-app` Homebrew cask declares `auto_updates true`.
- Mac app: one design system for spacing, type, color and motion (tokens and shared components), so every tab uses the same insets, row rhythm, radii and status colors; footers and the Doctor bar line up; the task and agent inspectors share a width; the graph text follows the system text size; the window's minimum size is 1080 by 600 so the Agents table is no longer clipped. `make check` fails on a hard-coded spacing, size or color in a view.

### Fixed

- Reading no longer leaves files in your home directory. The tracker tool abacus runs wrote `~/.beads/machine-id`, `~/.beads/eventsData/` and `~/.config/bd/config.yaml` (usage metrics) as a side effect of any run; abacus now turns that off for every tool it starts (`BD_DISABLE_METRICS=1`, `DO_NOT_TRACK=1`; your own shell is untouched), and does not start the tracker tool at all for a read when no tracker is selected. In a clean home, `doctor`, `status`, `tasks list` and `setup --dry-run` write nothing outside abacus's own folders. Reading a tracker still lets the tool keep its own `~/.dolt/config_global.json` and lock files inside that tracker.

## [0.17.0] - 2026-12-10

### Added

- Leave out what you do not want to see: `ui.hidden_tabs`, `ui.hidden_views` (kanban, graph, insights, history, search), `ui.hide_footer_hints`, `ui.hide_doctor_details` and `ui.columns.tasks` settings, in the global or a project file (the project's value wins). The cockpit drops hidden tabs and views (tab bar, number keys, tab cycling, help, prompt) and does not read them in the background; at least one tab always stays, and the Doctor indicator keeps a mark and a count for a problem. `abacus tui --tab X` for a hidden tab says so; `abacus rex layout` skips hidden tabs; the Mac app sidebar honors the tabs and views (`config show` has an additive `ui` object). See `docs/tui.md`.
- Settings are first-class for people and agents: plain `abacus config` says where the files are, what is set and what to run next; `config list [--json]` shows every setting with its value and the level it came from (new `config-list` schema); `config unset KEY`; `config edit` (opens `$VISUAL`/`$EDITOR`, needs a terminal, checks the result); `config schema` (JSON Schema of the file, with default, description and the levels that may set each key); `config example` (a commented file). Unknown keys, wrong types and refused values in a settings file are reported (in `config`, `config list` and Doctor) and ignored instead of silently dropped; a wrong type in the global file now names the key. Lines starting with `//` in a settings file are comments. New reserved global setting `home` (`ABACUS_HOME`), not read yet. See `docs/config.md`, whose settings table is generated from the schema and checked by a test.
- Mac app: an app icon (the rainbow abacus) in the macOS icon style, generated from `apps/mac/Icon/source.png` by `scripts/make-app-icon.sh` (see "Changing the app icon" in `apps/mac/README.md`).

## [0.16.0] - 2026-12-09

### Added

- Mac app: the Tasks tab has a "This workspace / All workspaces" menu. All workspaces lists and boards the tasks of every workspace under your project folders (ids as `workspace:id`), read only: no changes and no detail pane there. Needs the `roots` setting (`abacus config set roots ~/Code`); there is no setup step for it in the app yet. The engine side is the new `workspaces` method and a `scope` of `all` on `tasks.list`, `tasks.tree` and `tasks.board` (see docs/serve-protocol.md).
- Tasks tab: `A` switches between this workspace and all workspaces (needs your project folders: `abacus config set roots ~/Code`). The list and kanban then show every tracker with ids as `workspace:id`, the `workspace:NAME` filter narrows to one, a workspace that cannot be read is a warning, edit keys say it is read only, and refreshes read only the trackers that changed.
- All workspaces: `abacus workspaces` lists every Beads tracker under the folders you name (`--root DIR`, `ABACUS_ROOTS`, or the new global-only `roots` setting) with task counts and whether it could be read; `abacus tasks list|board|summary --all` and `abacus status --all` show them as one, with ids qualified as `workspace:id`, a `workspace` field in the JSON and a `workspace:NAME` filter. Read only, depth-capped, never follows links out of the folders you name; a workspace that cannot be read is a warning, not a failure. `abacus tasks summary` is the same as `abacus tasks`. Measured on 200 copies of a real tracker: see the pull request.
- Settings at two levels: a project file `.abacus/config.json` beside the tracker can override `actor`, `tracker_dir`, `lambe_config` and `board_url` for that project; the project value wins over the global one, flags and environment win over both. `abacus config show|get|set` take `--global` and `--project` (`set` still writes the global file by default), `show` marks where each value came from, and a project file that sets a global-only key (`agent_command`, `search_history`), is a symlink or is writable by others is ignored with a note.
- `docs/stability-policy.md`: what `--json` and serve clients can rely on within `schema_version` 1, how it is tested, and the release cadence (monthly minor, patches as needed until 1.0).
- Audit entries say which front end made the write: a new `via` field (`cli`, `tui`, `mac` or `serve`). Additive; entries written before this have no `via`. Over `abacus serve --stdio` the handshake's `client.name` decides: `Abacus` (the Mac app) is `mac`, any other client is `serve`.
- A test drives a task create, update and close through `abacus serve --stdio` against a throwaway tracker and reads each result back (skips when `bd` is not installed).
- `scripts/release-acceptance-macos.sh` and a section of `docs/release-acceptance.md`: a headless acceptance check of the darwin arm64 release archive (checksum, version, demo status, built-in tools, signature).
- Docs: a threat model (`docs/threat-model.md`), a dependency policy (`docs/dependency-policy.md`) and a flaky-test rule in `CONTRIBUTING.md`.
- `SUPPORT.md` and an issue chooser link to GitHub Discussions for questions.
- A weekly `govulncheck` workflow (and a step in the release dry run) that fails only on known vulnerabilities in code abacus can reach; see `SECURITY.md`.
- Mouse in the cockpit: click a tab to switch to it, click a list row to select it, the wheel moves the selection, and on the Tasks list a click on a column heading sorts by it. Only on a terminal; `ABACUS_MOUSE=0` turns mouse reporting off so your terminal's own text selection and copy work as before.

### Changed

- First-run wording in the terminal: `abacus` with no arguments starts with a short "new here" list (setup, tui --demo, doctor); `abacus setup` ends by pointing at `abacus tui --demo`; and the guided lines no longer name tools ("No workspace yet" and "Queues need a starter setup" instead of the Beads and supervisor jargon). The README's "Connect a workspace" section lists the same steps the Mac welcome screen shows.
- The release SBOM (`abacus_<version>_sbom.spdx.json`) now also lists the bundled tools from `bundled-tools.json` (name, version, license, sha256 of each pinned download), and a test checks the list equals `bundled-tools.json`. Takes effect with the next release.
- Three colors on 256-color terminals with a light background (warn, and the teal and magenta name tints) are darker so text in them reaches a 4.5:1 contrast ratio. The accessibility review is in `docs/design/2026-12-07-tui-accessibility-review.md`.
- The `?` overlay lists the current view's keys first, under the tab's name, then the keys that work everywhere. A test checks that every key a view binds appears in it.
- The Mac app opens on a welcome screen, not five empty tabs, until it has a workspace: one line on what Abacus does, a checklist built from the engine's own setup report (engine, workspace, your name, queues, board, agents), one primary button for the next step (create a workspace, fix a half-created one, or try again when the engine did not start; each opens the usual review sheet first), "Choose a folder..." (a project folder, or a folder of projects), "Try demo data", "Read the guide" and "Skip for now". Tabs that have nothing to show link back with "Finish setup...", and demo data has a "Use my own data" link. A missing engine is explained in plain words with what to do, not as a raw error.

### Fixed

- Mac app: the window opens at 1180 by 720; Tasks columns flex with minimum widths (the title no longer truncates at the default width, and the inspector is narrower); the Agents table has minimum widths, "Last activity" and rate-limit reset times read as "5m ago" and "resets in 1h 12m" instead of raw ISO text; Doctor on demo data no longer reports "needs attention" or a setup problem, and a repeated line shows once; the sidebar Doctor count stays on one line; Kanban columns share the width (220 to 320) instead of a fixed 250; Tasks, Leases and Agents no longer draw striped empty rows under a short list.

## [0.15.0] - 2026-12-08

### Added

- Optional Rex plugin `integrations/rex/abacus.lua` with the actions `abacus_cockpit`, `abacus_layout`, `abacus_monitor` and `abacus_jump`, installed by copying the file and adding one `dofile` line to your own `init.lua` (see the README). Checked against Rex 0.1.0-preview.25 on a throwaway server: `rex config check` loads it and `rex actions` lists it.
- Inside a Rex terminal the cockpit and `abacus monitor` report their state to the Rex tab header (Program Status Protocol, OSC 7501): blocked when Queues has runs that need you, the Doctor indicator is red, or (monitor) an agent waits for you; working while a read is in flight; otherwise idle. Reported only on a change, at most once a second, and cleared on exit and on Ctrl+C. Never outside Rex, on a dumb terminal or when stdout is not a terminal; `ABACUS_REX_STATUS=0` turns it off. Checked against Rex 0.1.0-preview.25.
- The cockpit's loading state is a centered spinner (a plain bar in ASCII mode), and the not connected, unavailable and empty-list messages are centered in their panel instead of sitting in the top-left corner.

### Fixed

- `abacus update` no longer fails with "403 Forbidden" when the shared GitHub API quota is used up: it finds the latest release from github.com, which has no such quota, and `--version` needs no lookup at all. A rate-limit answer now says so ("GitHub rate limit reached; try again later") instead of a bare status.

## [0.14.0] - 2026-12-07

### Added

- Rex placement also reads tab labels: a tab named for a task or run (including firstmate's `fm-<id>`) is its placement and a jump goes to the pane the tab focuses; the agent pane of a worktree opened by rex-worktree-ops (`wt.<slug>.agent`, slug the whole id) is matched too, while its dev and tests panes are not, so one worktree is never ambiguous.
- `ABACUS_REX_HOSTS=@rex` also allows the host labels Rex keeps (`rex hosts list --json`, read without `-S`, only with this entry; labels `-S` cannot take are dropped). Without it that command never runs and a label you did not list is never contacted.
- The release includes the Mac app as `Abacus-<version>-arm64.dmg` (Apple silicon): signed, notarized and stapled, with the matching abacus engine inside, listed in `SHA256SUMS` and covered by the build attestation. Install with `brew install --cask andrew-bierman/tap/abacus-app` or download the image. Takes effect with the next release (pre-release versions ship without it).
- Releases carry a build provenance attestation for every archive, `SHA256SUMS` and the SBOM, and an SPDX SBOM (`abacus_<version>_sbom.spdx.json`) of the Go modules. Check an archive with `gh attestation verify abacus_<version>_<os>_<arch>.tar.gz -R andrew-bierman/abacus`. The SBOM does not list the bundled tools yet (see `EMBEDDED_TOOLS.md`). Takes effect with the next release.

### Changed

- The optional Rex integration now matches a real Rex (0.1.0-preview.25, API revision 24): inside a Rex terminal, `abacus rex layout` and "work on this" use the session that holds `REX_BLOCK` (Rex sets no `REX_SESSION`; it still works as an override), instead of failing with "not running inside a workspace session". API revisions above the checked range (now 10 to 24) are accepted, a missing `api_min_revision` is fine, and Doctor says when Rex is newer than abacus was checked against. `abacus rex layout` also opens the Agents tab. `docs/tool-contract.md` records what was verified and what was not.
- The Board, Leases, Queues and Agents panels fill the body the way Tasks does, instead of stopping at their content.
- One progress-bar style (`▰▱`) for a ratio in the Tasks detail and Insights, matching the list; the Insights task-count line leads each count with its bar glyph as a legend; a narrow Insights row shows `u2` for "unblocks 2" (explained under `?`).

## [0.13.0] - 2026-12-06

### Added

- `abacus update` installs the latest release (or `--version vX.Y.Z`) over the running binary: it checks the archive's sha256 against the release's `SHA256SUMS` and replaces the file atomically, so a failed download leaves the old one working. `--check` only reports whether a newer release exists. It runs only when you type it, refuses a Homebrew-managed copy (run `brew upgrade abacus`) and a directory it cannot write to. It does not verify build attestations yet.

### Changed

- Every command's `--help` (and a bad flag) prints `usage:`, one description line and `--flags`; `abacus tui` no longer lists or accepts `--json`, which it ignored.
- Text output says "in progress" where it printed `in_progress`; `--json` keeps the id.
- `abacus` with no arguments prints usage on stdout and exits 0; unknown commands still exit 2.
- The monitor footer uses the cockpit's `key desc · key desc` style.
- The Tasks footer lists `v view` before `s/S sort`, and a narrow form or confirm footer keeps `ctrl+c quit`.

## [0.12.1] - 2026-12-04

### Fixed

- The signing action ignores a lone `team-id` (the release workflow always passes the default one), so API-key notarization no longer fails with "1 of 3 set".
- Signing: a notarized bare command-line binary no longer fails the Gatekeeper check (`spctl` reports it as valid but "not an app"); found by a real notarization.
- macOS release archives are now signed with the Developer ID certificate and notarized by Apple (the signing secrets are set).

## [0.12.0] - 2026-12-03

### Added

- CI fails when a Go module or a built-in tool has a license incompatible with GPL-3.0-or-later
  (`docs/license-policy.json`, `internal/release`).
- The release workflow runs the linux/arm64 archive on a native arm runner before publishing.
- The TUI and `abacus monitor` draw plain ASCII (borders, marks, bars, cursor, separators) on a dumb terminal or a
  non-UTF-8 locale; `ABACUS_ASCII=1` forces it and `ABACUS_ASCII=0` forces Unicode. Default output is unchanged.
- Signing works for other apps too: `scripts/sign-macos.sh` accepts an `.app` bundle or a single file (stapling only
  apps, pkgs and dmgs) and an Apple ID notary mode (`APPLE_ID`, `APPLE_APP_PASSWORD`, `APPLE_TEAM_ID`);
  `.github/actions/sign-and-notarize` wraps it as a reusable composite action (pin it by commit SHA), and
  `scripts/set-secrets.sh` sets the repo secrets from `~/.config/apple-release/credentials.env`. The release
  workflow now uses the same action and also accepts the `DEVELOPER_ID_*` / `APPLE_NOTARY_*` secret names. Steps:
  `docs/development.md`, "Signing and notarizing a release".

## [0.11.0] - 2026-12-03

### Added

- macOS release archives can be signed with a Developer ID certificate and notarized by Apple
  (`scripts/sign-macos.sh`, a `sign-macos` job in the release workflow, `make sign-macos-local`). A release
  made without the signing secrets still builds and says in its notes that the macOS archives are not signed.
  Steps for the owner: `docs/development.md`, "Signing and notarizing a release".

### Changed

- The release workflow is three jobs (build, sign-macos, publish); `SHA256SUMS` is written after signing, over the
  archives that ship.

### Fixed

- The closed-task mark is now `■` and the error mark `×` (they were `✓` and `✕`, which draw as empty boxes in several common monospace fonts).
- While a form, the confirm screen or a filter takes keys, the footer offers only `ctrl+c quit`; it listed `q quit`, `? help` and next tab, which do not work there.
- `abacus help NAME` and `abacus NAME --help` for a command that does not exist now exit 2 with the error on the last line (they printed a wrong name and exited 0); `unknown command` also ends on the error line, so it stays visible under the long usage.
- Counts say `1 cycle`, `1 thread`, `1 reply`, `1 event`, `1 task` (they said `1 cycles` and so on), in text and in the `summary` and `meta` JSON strings.
- `abacus monitor --once` ends with a newline; `abacus version` lines up its columns; `config get` of an unknown key lists the known keys; queue history lines have no blank gaps; the `--lambe-config` help reads the same everywhere.

## [0.10.0] - 2026-12-02

### Changed

- Graph insights are computed by abacus itself. The same sections appear (next picks, blockers, longest chain,
  bottlenecks, most depended on, cycles, tracks, ready and blocked counts) and `abacus tasks insights` and
  `abacus tasks graph` keep their JSON shape. Differences: the next-pick score, order and reasons use a new
  documented definition (the first pick is unchanged on the fixtures); nothing ready now means no picks instead
  of a list of work that cannot start; bottleneck and influence entries with a score of zero are not listed;
  bottlenecks are exact up to 1,000 issues; above 50,000 issues the centrality scores are skipped with a note.
  Definitions and bounds are in `docs/tool-contract.md` ("Graph engine").
- The binary no longer links a third-party graph library: `abacus licenses`, `THIRD_PARTY_NOTICES.md`, the
  release archive's `third_party/` folder and the README credits no longer list one, and `go.mod` drops it and
  its dependencies (gonum, goccy/go-json, golang.org/x/sync).

## [0.9.0] - 2026-12-02

### Added

- `make screenshots` (`scripts/screenshots.sh`) regenerates the README images from the demo data with termshot, and
  the README has a visual tour: Tasks list, Kanban, Graph, Insights, Board, Leases, Queues, Agents, the monitor,
  Doctor and the CLI. The old tab-bar screenshot is replaced.

### Changed

- Tab bodies name what a domain needs, not the tool that supplies it: "Tasks need a tracker; run abacus setup.",
  "Leases need a coordination hub.", "Queues need a run daemon.", "Board needs a message board." Tool names stay in
  Doctor, the README and error text.
- Insights headings use plain language (Bottlenecks: tasks many paths run through, Longest chain, Most depended
  on); the `?` overlay keeps the technical terms.
- An empty filter result says how to undo it: "No tasks match this filter. Press esc to clear it" (the quick filter
  says "Press f to change it"), the same in Kanban and the tree; a search with no hits says esc closes it.
- `version` takes only `--json`: `--demo`, `--tracker` and `--lambe-config` are refused (and `ABACUS_DEMO` is
  ignored), `-tab` exists only on `tui`. The Mac app no longer sends `--demo` to `version`.

### Added

- `ABACUS_REX_PROBE_TIMEOUT` (100ms to 30s, default 500ms) sets the Rex startup probe deadline; an invalid value warns once and
  keeps the default. Leases drilling into its detail below 100 columns (Enter, esc) now has tests and a golden screen.

### Fixed

- CI: the macOS job compiles under the hosted runner's stricter Swift (the Insights cell helper is
  nonisolated, a dead `catch` and a captured `var` are gone) and pins Xcode 16.4. The release workflow is
  idempotent: if the tag's release already exists it stops without touching it, verifies the linux/amd64
  archive (`abacus version`, `abacus doctor`) before publishing, and no longer needs a download token.

### Added

- Turborepo drives the monorepo with a local cache (`bun run check`, `bun run check:mac`, `--filter`, `--affected`;
  see docs/development.md). It only orchestrates the Makefile, which stays the one implementation, and plain
  `make check` still works without Node. New Makefile targets: `fmt-check`, `vet`, `lint` (shellcheck, and
  actionlint when installed), `test-isolated` and `check-embedtools`; `make check` runs the same checks as before
  (plus actionlint when it is installed). CI runs `turbo run check`; the macOS job runs `turbo run check:mac`.
  No remote cache is configured.
- The native app's Agents screen shows a compact host strip (CPU, memory, load) from the report's `host` object; it is
  hidden when the engine reports none, and any part it could not read is left out.

### Fixed

- First run on a loaded machine no longer reports the built-in tools as "broken: detection timed out".
  Unpacking now finishes first, with its own deadline, before any tool's detection deadline starts; a detection
  that times out is retried once with a longer deadline; and a tool that is still silent just after being
  unpacked is shown as the new state `preparing` (a warning, never a failure; additive in `--json`) instead of
  `broken`. `doctor`, `version`, `status` and `tui` at a terminal wait (up to 60 s in all) for it; `--json` and pipes report
  it at once and exit 0. Every other command unpacks first with its own deadline too, `abacus serve` answers
  `preparing` without blocking other requests and notifies when ready, and the first run prints progress
  ("2 of 5 unpacked"). Two abacus processes starting together both end up ready: one lock acquisition covers all
  tools, and the wait honors Ctrl-C and the 5 minute preparation deadline.
- The native app's copied fixtures were behind core (the Agents `host` object from 0.8.0); refreshed with
  `apps/mac/scripts/sync-fixtures.sh`, so `make check-mac-fixtures` passes again.
- `abacus tasks board --help` no longer lists `assignee` as a grouping (it was always refused); the usage lines of
  `tasks label|assign|priority|dep|comment` no longer print `abacus tasks tasks ...`. Tests pin both.
- `--tab` is registered only on `tui`, so `version`, `status` and `doctor` no longer show it; the `tui --tab` help
  lists the Agents tab.

### Changed

- Docs: the README and `docs/built-in-tools.md` credit every linked Go library (bv, modernc.org/sqlite, gopsutil and
  the rest of the `abacus licenses` list); the README's archive instructions carry the macOS quarantine note; the
  Layout example in `docs/tui.md` shows the Agents tab; `CONTRIBUTING.md` and `scripts/package-release.sh` describe
  where the third-party notices come from; `apps/mac/README.md` paths are corrected; `docs/design/` files are marked
  as historical planning records.
- Doctor is no longer a TUI tab. The tabs are Board, Tasks, Leases, Queues and Agents (keys `1`-`5`). A health indicator at
  the right of the tab bar ("● ok", "! N need attention", "✕ N blocked" or, on first run while the built-in tools start, a neutral "… preparing"; colored but told apart without color) is on every tab at every
  size from 40 columns, read again every 30 seconds, and `D`, `:doctor` or ctrl+k (type `doc`) open the Doctor panel over the current tab: the same
  content as before, scrollable, `esc` or `q` closes it. `abacus doctor` is unchanged; `abacus tui --tab doctor` still works
  and opens the panel. The indicator also refreshes after a setup step or a Doctor run.
- The Mac app moves Doctor out of the sidebar list into a status item at its foot, with a health dot and what needs
  attention (plural-aware), refreshed on live changes and every 30 seconds. Command-0 still shows it.

## [0.8.0] - 2026-11-30

### Added

- Agents: Copilot CLI, Qwen Code, Grok and Hermes Agent join Gemini CLI as known harnesses (ids `copilot-cli`,
  `qwen-code`, `grok`, `hermes`; `harness` stays an open string, so the schema is unchanged). Each reads only what
  its own documentation or source verifies: Gemini CLI, Copilot CLI and Qwen Code session files, Hermes's session
  database (read-only, immutable); Grok is process-only because its session layout is not documented by its
  maker. Bare, common executable names (`copilot`, `qwen`, `grok`, `hermes`) are listed only when the tool's own
  state folder corroborates them. `docs/agents.md` has a per-harness support table, pinned by a drift test.
- The native macOS app (SwiftUI, `apps/mac`) now lives in this repository, with its history. `make mac-test`,
  `make mac-build` and `make check-mac-fixtures` (also in `make check`) cover it; a macOS CI job builds and tests it.
  The app's copies of core fixtures are refreshed by `apps/mac/scripts/sync-fixtures.sh`. Release archives do not
  include the `.app` yet.
- `abacus monitor`: a btop-style full-screen view of the running coding agents. It draws the same Agents report as the
  tab and `abacus agents` (host CPU, memory and load, rate-limit gauges, a row per agent with context gauge, token
  sparkline and ports, and the selected agent's detail). Keys `j`/`k` `g`/`G` `r` `t` `q`; `--interval`, `--theme
  auto|basic|mono` (NO_COLOR is always honored); `--once` prints one plain-text frame. It is a read: `--demo` shows the
  demo agents. It works from 40x12 and is laid out for 60x24 to 140x40.
- The Agents report gains an additive `host` object (`cpu_percent`, `mem_used`, `mem_total`, `load` as the 1, 5 and 15
  minute averages). A part that could not be read is absent, never zero; values pass the core boundary (percent clamped to
  0..100, only finite numbers, memory used never above a positive total). `cpu_percent` needs two samples at least a second apart, so a one-shot read has none. `docs/schema/v1` is regenerated; `status
  --json` and `serve` carry it too. `token_rate` is now bounded (a billion per second; infinity is dropped).

### Fixed

- Demo mode no longer reads real state: `config show|get|path` (command and serve `config.show`) answer from empty demo
  settings with a demo path marker, and `setup --demo --repair` is refused instead of inspecting the real workspace.
- `tasks.since` ties its fingerprint to the tracker (another tracker's token is `full`), answers an unchanged tracker
  without reading it when the tracker has a cheap change check, and answers `full` for a snapshot with a repeated id.
- The serve request queue is strictly first come, first served: a request takes its place in line when it is read,
  not when its goroutine happens to run.
- `agent_command` given as a list or as text (any spacing) is one value with one digest; `[]` is refused, only `""` clears.

## [0.7.0] - 2026-11-26

### Added

- A user-local installer for the macOS and Linux terminal releases verifies the download and installs the `abacus` command.

- Serve gaps found by the macOS client, all additive (`schema_version` and the protocol version stay 1):
  - Demo mode offers the setup and settings sheets: `serve --demo` `setup.state` lists the steps of a first run
    (workspace and actor `needed`, queues `blocked`), `plan.setup` and `plan.config.set` return demo-flagged plans
    with demo digests, and `apply` stays refused (nothing written, read or audited; `plan.config.set` is no longer
    refused in demo mode). `abacus setup --demo` and `--demo --dry-run` print the same steps.
  - The setup step `state` is a closed, documented set: `done`, `needed`, `blocked`, `unavailable`, `repair`. It is
    a typed Go enum (`core.StepState`) and a JSON-schema `enum` in `docs/schema/v1/setup.json`; a test enumerates it.
  - `plan.config.set` takes a JSON list of strings for `agent_command` as well as the text form (same parser, same
    digest), and `docs/tool-contract.md` has a "Settings" table with the typed value of every key (`lambe_config` and
    `search_history` are editable: a path or `""`, and `on`/`off`/`""`).
  - New read `tasks.since {fingerprint?}`: the task rows that changed since a fingerprint the server handed out,
    the ids that were removed, and the new fingerprint, or `full` when the fingerprint is unknown or too old or the
    tracker holds more than 5000 tasks. A full response carries all rows with their snapshot fingerprint. A row counts as changed when its derived state moved too (a freed
    blocker). Schema `serve-tasks-since`; no `tasks list --since`, as one process has no earlier state.
- `abacus serve --stdio` refinements for native clients, all additive (`schema_version` and the protocol version
  stay 1; `docs/serve-protocol.md`, `docs/tool-contract.md`):
  - Demo mode makes plans: every `plan.*` works against the demo data and returns a plan flagged `"demo": true`
    with the demo digest `--demo --dry-run` prints, so a UI can show and screenshot its confirm sheets. `apply`
    stays refused (`refused`, nothing written or audited). A test enumerates every `plan.*` method against that rule.
  - Notifications carry `kind` (`full` or `ids`), an opaque `fingerprint` and, when known, `changed_ids`, so a
    client refetches only what changed. Changes that arrive while a notification waits are merged into it, a
    notice past 256 ids is `full`, and an unknown change stays `full` (the old behavior). New `agents` topic and
    `agents.changed` notification from a 30-second poll that ignores token and activity figures.
  - `initialize` returns the `contract` section `version --json` prints, plus `limits.max_queued`.
  - The request past `max_in_flight` waits for a slot (in arrival order, under its own deadline, up to 32)
    instead of being refused; past that it is refused at once with the new `busy` code and `retry_after_ms`.
  - A plan past its time to live fails with the new `expired` code and `expires_at`, no longer `changed`
    (`changed` stays for a moved task, a digest mismatch and a plan pushed out by newer ones). The ttl was
    already announced as `limits.plan_ttl_seconds`.
  - `plan.setup {step}` and `plan.config.set {key, value}`: setup steps and `config set` as gated plan and
    apply (same digest, freshness check, audit written before the write and "result unknown" rules). The
    `setup` and `config set` commands are unchanged. `serve-applied` gains `setup` and `config` results.
  - Shutdown never starts a queued write: a waiting `apply` is cancelled with its plan unclaimed, and an `apply`
    that gets its turn after shutdown began is refused before the plan is claimed. The request queue is strictly
    first-in, first-out. Watchers take their baseline at subscribe time; the agents watcher ignores a poll in
    which a feed failed; the tasks watcher keeps at most 5000 tasks (a bigger tracker is `full` only). Config
    sets are compared again under the file lock and audited with a bounded value for `actor`, `tracker_dir`,
    `board_url`.
  - Error codes `expired` and `busy` join the closed set (`contract.error_codes` is now 2); a client that does
    not know a code treats it as `failed`.
  - `core.DemoDigest` (the demo marker moved out of the CLI), `core.PlanConfigSet` and `core.ApplyConfigSet`.

### Changed

- The demo Doctor tab explains sample data and points to live diagnostics.

- The README opens with a preview of the Tasks view and links to the demo and workspace setup.

- Serve: a request past `max_in_flight` used to be refused with `refused`; it now queues first (see above), and
  the refusal is `busy`. Expired plans were `changed`; they are `expired`.

### Fixed

- Setup text reports unavailable and blocked steps as remaining work, explains the tools needed for live setup,
  and points to a preview-only fixture demo.

## [0.6.0] - 2026-11-24

### Added

- Agents: richer reads, all additive (`schema_version` stays 1), ported from the parallel sessions work
  into the one Agents domain rather than a second domain. New agent fields `context_tokens`,
  `context_window` (a share is derived when both are known), `turn_tokens` (per-response token series
  for a sparkline, cache reads left out) and `git` (`added`/`modified` uncommitted files); `rate_limits`
  entries gain `short_window_minutes`, `long_window_minutes` and `stale`, and one entry is kept per
  harness. New sources: OpenCode sessions from its local SQLite database (read-only, immutable, through
  the linked pure-Go `modernc.org/sqlite`, BSD-3-Clause, notices shipped), pi sessions from its JSONL
  files (new `pi` harness), Codex rate limits and context window from its session files, Claude rate
  limits from the status-line file when one exists, Claude and Codex per-turn tokens. The Agents tab
  shows a per-turn sparkline, a context bar with tokens and window, uncommitted files and dimmed stale
  limits with no reset countdown; `abacus agents` prints the same. Hardened: every token figure from a
  file is bounded (a trillion) and the sparkline cannot overflow; the uncommitted-file count empties
  content filters and ignores submodules before running git; a bare `pi` or `aider` process needs
  corroboration to be listed; the OpenCode database is size-capped and its text columns bounded.
- `abacus serve --stdio` (`docs/serve-protocol.md`): a long-lived JSON-RPC 2.0 server for a native client, one
  message per line on stdin and stdout, no network port, refusing to run unless stdin is a pipe or socket
  (SIGPIPE ignored, loader variables scrubbed). It returns the same typed `schema_version` 1 reports as the
  `--json` commands (board, tasks list, tree, board, show, graph and history, leases, queues, agents, status,
  doctor, search, setup state, workspace, config), plans every write (`plan.task.*`, `plan.tasks.bulk`,
  `plan.board.post|reply`) under a server-held single-use plan id and applies it once with `apply {plan_id,
  expected_digest?}`, through the same gate: the digest the command line prints, the freshness check, the audit
  line written before the write (fail closed) and "result unknown" for a timeout or cancel, with errors in the
  closed code set. Request ids, `$/cancelRequest`, per-request `deadline_ms`, a limit on requests in flight, one
  read per domain and one write at a time, strict size, depth and JSON limits, `shutdown`, and bounded
  `tasks.changed` / `workspace.changed` / `engine.degraded` notifications from the TUI's fingerprint poll and the
  workspace provider's event feed. Additive: schemas `serve-initialize`, `serve-plan`, `serve-applied`,
  `serve-error` and `workspace` in `docs/schema/v1`; `taskview.ReadSearchFeeds` (moved out of the CLI). `version --json` `contract.serve` is now true and lists the `serve` capability; the effects table classifies `serve` as reads, and `serve --demo` serves reads marked `demo: true` and refuses every plan and apply. The write gate turns a panic in a provider into a recorded result unknown.
- Client contract (the core prerequisites of `docs/design/2026-11-24-plan-native-clients.md`, section 9;
  all additive, `schema_version` stays 1, exit codes 0/1/2 keep their meaning, no success path changes):
  - Golden fixtures for every read command and every write envelope (dry-run, applied, bulk, board) in
    `internal/cli/testdata/contract`, from the demo providers, with the `-update-golden` flow and a drift
    test.
  - Stable error codes: a command that fails with `--json` prints one `{schema_version, error: {code,
    message, retryable?, unknown_outcome?}}` document on stdout (stderr text and exit codes unchanged). The
    closed set (`usage`, `not_connected`, `needs_setup`, `not_found`, `refused`, `changed`,
    `already_applied`, `unknown_outcome`, `applied_mismatch`, `audit_failed`, `timeout`, `unsupported`,
    `failed`) is typed in core and documented in `docs/tool-contract.md`.
  - `plan_digest` in the `--dry-run --json` of every write (and in the applied result), and
    `--expect-digest DIGEST` on every write: apply refuses with code `changed` when the plan made now is
    not the one reviewed.
  - `abacus tasks reopen ID [--reason R]`, through the same gate as close, refusing a task that is not
    closed and one that changed after the plan.
  - `abacus schema [NAME] [--out DIR]` and `docs/schema/v1`: JSON Schemas derived from the Go types, with a
    test that fails when a type changes without the checked-in schema and one that validates every golden
    against its schema.
- Client core gaps (additive, `schema_version` stays 1), for the native clients:
  - `--demo` (or `ABACUS_DEMO=1`) on every read command (`board`, `tasks` and its views, `leases`, `queues`,
    `agents`, `status`, `doctor`, `setup`, `search`, `version`): the same invented fixtures as `tui --demo`,
    marked `"demo": true` in the JSON (optional boolean in every schema). A write in demo mode is refused
    (`refused`, nothing audited) unless it is a `--dry-run` plan; the demo Board and Tasks providers can now
    plan a post or read a task's history.
  - `abacus tasks history ID --json` has a contract golden, and a drift test now requires a golden for every
    schema but the repair plan.
  - SIGINT or SIGTERM while a write is being applied stops the tool, finishes the audit record as `unknown`
    and exits 1 with the `unknown_outcome` document under `--json` (it used to kill abacus between the
    attempt and the outcome line). Tested with a real signal and a fake slow tool.
  - `--tracker DIR` on `tasks` (every verb), `search`, `status` and `doctor`: wins over `ABACUS_BD_DIR` and the
    settings, validated like a tracker switch, writes nothing to the settings.
  - `version --json` gains `contract` (`schema_version`, `error_codes` version, `plan_digest`, `serve`,
    `capabilities`) so a client can feature-detect.
- `abacus help [COMMAND]`, `abacus --help` and `COMMAND --help` (also `tasks VERB --help`) print usage on
  stdout and exit 0 (they used to be an "unknown command" usage error, exit 2). `abacus completion
  bash|zsh|fish` prints a shell completion script. The top-level usage lists every `tasks` verb
  (graph and history were missing) and the exit codes.
- A test that fails when a key the TUI binds is not named in `docs/tui.md`.

### Changed

- Review fixes to the client contract: an empty or malformed `--expect-digest` is a usage error, never "no
  check"; `schema --out` never overwrites a file that is not an abacus schema (without `--force`) or follows a
  symbolic link, and writes atomically; a command-line board post's idempotency key has no clock in it (the
  digest no longer depends on the ten-minute bucket) and repeats are refused from the audit log unless
  `--again`; the setup digest covers blocked steps and an unreviewed step is not run under `--expect-digest`;
  a provider answer that cannot be matched to the write is "result unknown" (code `unknown_outcome`), not
  "not applied"; `tasks reopen` refuses an id the tracker resolved to another; `--json` is read with the
  command's real flag semantics; `setup --repair --json` failures carry an `error` object; a stale contract
  golden fails the run (and `-update-golden` removes it).

- A command that fails with `--json` now prints the error document on stdout (it used to print nothing
  there); stderr and the exit code are as before. A failing command that already printed its own document
  (`doctor` with a failing check, a `tasks bulk` where some tasks did not apply, `setup`) keeps it.

### Fixed

- Sidecar tool discovery refuses files and directories whose ownership cannot be verified.
- The footer hints no longer end in a word cut in half ("H/L move car..."): hints that do not fit are
  dropped whole and an ellipsis says so. The Board confirm screen keeps "y apply" and "n/esc edit" ahead
  of the scroll hint when the footer is narrow.
- The `?` overlay said `1-9 jump to tab`; there are six tabs, and only `1`-`6` jump now.
- Agents: "1 port(s)" is "1 port"/"2 ports", and the sort label reads `sort: attention` like the Tasks one.
- `docs/tui.md`: removed the duplicate `?` row, the stale "`:kanban` not available yet" and "switching
  trackers is not available yet" notes (`P` and `:ctx NAME` switch).
- README: usage lists `agents`, `board post|reply`, `tasks list|show|board|graph|history`, `rex layout`,
  `completion` and `help`; the domain table and the Writes section match the current write verbs and the
  Board's TUI compose.

### Tests

- New behavior tests for the plan wording of create and update, bulk summaries, the repair size and
  unreadable-folder limits, init outcomes (timeout and cancel are "result unknown"; a half-created folder is
  never initialised over; a fallback bd is never used to write) and the `config` verbs and exit codes.

### Docs

- `docs/design/2026-11-24-plan-native-clients.md`: a proposal for a native SwiftUI macOS client over the
  typed `schema_version` 1 JSON (contract inventory, write-gate over the CLI and a serve mode, fixtures and
  drift tests, bundling, security, signing steps, phased roadmap). Docs only; nothing is built.

## [0.5.0] - 2026-11-24

### Added

- Marks and bulk changes on the Tasks list and tree: `space` marks, `R` marks a range, `I` inverts,
  `U` clears; with marks, `x` `e` `p` `t` `u` `a` act on all of them. One plan lists every task with its
  exact command, one `y` applies it (only once the whole plan has been on screen), each task is read
  again and guarded right before its own write (a changed task is skipped and reported, a failure does
  not stop the rest, a timeout leaves the rest `result unknown`), at most 25 tasks per batch, an audit
  entry per task all carrying one `batch` id (additive field). `abacus tasks bulk --ids ... --op ...
  [--value V | --clear]` does the same with `--yes`, `--dry-run` and `--json` (typed `schema_version` 1
  result with per-task outcomes). Core: `core.PlanBulk`, `Applier.ApplyBulk`, `BulkReport`.
- Insights view rebuilt as readable sections with a cursor: Next picks (reasons on the selected row),
  Blockers, Bottlenecks (betweenness), Critical path (impact depth), Influence (centrality, a
  PageRank-style score), Cycles and Parallel tracks, with value bars, `s` `S` sort, `enter` to open the
  task and `g` for its graph, and the meaning of each number on `?`. The insights report gains
  `influencers` (additive).
- Board: write from the TUI. `n` starts a thread and `c` replies to the selected one, through the same
  gate as `abacus board post|reply`: a multi-line form (paste works, capped at 4000 characters as you
  type), a channel picker that filters as you type, a confirm screen with the exact command and the
  idempotency key (scrollable; `y` only works once all of it has been shown), and a "result unknown"
  screen, never "not applied", when the board does not answer. Channels beyond the first 50 are read
  page by page (up to 200, the rest counted), long messages are cut at 4000 characters and marked
  (`cut` in the JSON, additive), threads that changed since you looked get a dot, and the list shows
  how long ago each thread was active. `pgup`/`pgdn` scroll a long message. The post plan gains a
  `Key` and an idempotency-key line (additive). In the TUI the idempotency key follows the draft (a
  random nonce made when it is opened), so an unchanged retry after an unknown outcome reuses it at any
  time and an edit is a new post; the command line keeps its ten-minute bucket and says it is best effort.
  Channel names and cursors that the board reads as paths (`//`, `..`, leading or trailing `/`) are refused.
- Terminal workspace (optional), first class: `m` brings an item's terminal to the front and `W`
  opens a terminal running the new `agent_command` setting (an argv with `{task_id}` and `{title}`,
  each word one argument, never a shell) from a task, run or lease, each behind the usual plan,
  confirm, single-use and audit gate with its own exact argv allowlist (nothing is typed into any
  terminal). A terminal named for an item shows the end of its output in the detail pane (bounded,
  sanitized). Live updates replace session polling while the workspace's change feed is connected.
  `abacus rex layout [--new NAME]` opens the Board, Tasks, Leases and Queues tabs, and
  `abacus tui --tab NAME` opens a tab first. Status and doctor JSON gain a typed `workspace` state
  (additive); the supported Rex API window is now 10 to 14.

- Agents: a fifth domain, one dashboard of every running coding agent (Claude Code and Codex first;
  OpenCode, Gemini CLI and Aider as processes). `abacus agents [--json] [--harness] [--state] [--repo]`,
  an Agents tab (list and detail, sort and filter, context and rate-limit gauges, ports, children,
  subagent tree, the line to copy to reach an agent's terminal), search coverage, `:agents`, a status
  line and Doctor rows, and demo data with invented agents. The typed `AgentsReport` (schema_version 1,
  additive) says for every state how it was learned (`source`); a state inferred from files is marked
  `~` in the TUI. Native feeds read the process list and session-file tails (bounded, read only) and
  tmux pane ids; an optional built-in live monitor adds context, rate limits, ports and subagents. See
  `docs/agents.md`. New dependency: `gopsutil` (BSD-3-Clause) and its transitive modules, with its
  license shipped verbatim.
- Agents hardening: every string from outside is sanitized at the core boundary (rate limits and orphan
  ports included), secrets are masked more widely (flags, `NAME=VALUE`, URL passwords), non-regular
  files (FIFOs) are never opened, only the current user's agents are listed (`--all` for the rest), and a
  shared session id no longer merges two live processes.
- abtop 0.5.5 (MIT) is built in as an optional fifth tool: pinned and sha256-verified per platform like
  the others, its license shipped verbatim, run with one argv (`--json`), a deadline, an output cap and
  a scrubbed environment (`ABACUS_ABTOP_BIN` overrides it). The bundle scripts now read `.tar.xz`
  assets and `{triple}` asset names. Without it the Agents tab still works from processes and files.

- Open-source readiness: `SECURITY.md` (private GitHub advisories), `CONTRIBUTING.md`,
  `CODE_OF_CONDUCT.md` (Contributor Covenant 2.1), issue and pull request templates, `CODEOWNERS`,
  Dependabot config, `.editorconfig`, `docs/README.md` (index), `make help` and `make cover`.
  Doc comments on the main exported identifiers in `internal/core`, `internal/lambe`, `internal/board`.
- `abacus setup --repair` fixes a half-created workspace (a `.beads` folder with no
  `metadata.json`, left by an init that failed). It shows the exact plan, asks (or takes `--yes`;
  `--dry-run` only shows it), re-checks the folder at apply time and audits first. Nothing is
  deleted: the unfinished `.beads` is moved to `.beads.incomplete-<time>` and the workspace is
  created again. It refuses unless the folder is exactly what a failed init leaves (an allowlist found by failing a real init: a `.gitignore` and an empty database tree, a few KiB in all; any other file, link, `config.yaml`, hooks, backups or a database with data is refused), if init could not run, or if another process holds the workspace lock. The Tasks tab offers it
  with `r`, and Doctor and `setup` say so instead of failing at apply. `setup --yes` never repairs.
  Core: `core.InspectWorkspace`, `StepRepair`, step state `repair` (additive JSON).
- Leases detail shows the time a held lease has left (`remaining`); core `Lease.Until`.

### Changed

- The Doctor tab moves from key `5` to `6` (Agents is `5`); `:agents` jumps to the new tab.
- The internal planning notes moved from `docs/plans/` to `docs/design/` (history kept).
- Demo and fixture data no longer carries real-looking host, user and task names (invented ones
  instead); no behavior change.
- The release workflow installs the bun version `bundled-tools.json` pins before packaging (it was
  missing on the runner; the workflow has not run end to end yet).
- Run states are parsed once, in core (`core.ParseRunState`, `lambe.Run.RunState`); the Queues
  tab no longer lowercases or matches state strings. Typed `LeasesReport` rendering and the
  `RunState` enum with its tone were already in place.

- Gated edits in the Tasks workspace beyond create, update and close (U8 of
  `docs/design/2026-11-23-feat-tasks-workspace-plan.md`): add or remove a label, set the priority,
  assign or unassign, add or remove a blocker, and add a comment. CLI:
  `abacus tasks label add|remove ID LABEL`, `tasks assign ID NAME|--clear`, `tasks priority ID N`,
  `tasks dep add|remove ID --blocked-by OTHER|--blocks OTHER`, `tasks comment ID TEXT|--text TEXT`, each
  with `--yes`, `--dry-run` and `--json` like the other writes. TUI (List view, selected task): `t` add
  label, `u` remove label, `a` assign, `p` priority, `b` add blocker, `B` remove blocker, `c` comment,
  each a one-field form and then the existing confirm screen (`?` lists them). Every edit is a typed
  plan in core with an exact argv allowlist (one label per call; an assignment always carries
  `--if-assignee`; a comment follows `--`; no `--force`, `--claim`, `--set-labels`, link types or
  `--no-cycle-check`), is checked against a re-read of the task when the confirm screen opens and again
  right before the write, and goes through the single-use, fail-closed audited gate. Dependency edits
  are refused before anything is planned when they name the task itself, a task that is not in the
  tracker, an edge that already exists, a link that is not a blocking one (bd's own `dep remove` would
  remove a parent link), or would close a cycle (the chain is named, parent links included). A comment
  that times out is reported as an unknown result, never as not applied. The prompt (`:`) still never
  writes. `core.Task` gained additive `labels` and `depends_on` (filled by a single-task re-read);
  `schema_version` stays 1.

### Fixed

- Board: a read that ran out of time said "canceled: context deadline exceeded"; it now says "the
  board did not answer in time" (and is a timeout). Failure reasons `board_outdated`, `lockout`,
  `not_available` and `canceled` get plain one-line states.

## [0.4.0] - 2026-11-23

First release since 0.2.0. The 0.3.0 section below was never tagged; its changes ship here.

### Added

- Command prompt and k9s-style layer (U6 of `docs/design/2026-11-23-feat-tasks-workspace-plan.md`):
  `:` opens a prompt in the footer row with aliases (`:tasks :board :leases :queues :doctor`,
  `:list :tree :kanban :graph :insights`, `:search TEXT`, `:filter QUERY`, `:ctx`, `:help`, `:q`),
  tab completion (commands, then query fields and values), history, and a closest-command
  suggestion for typos. It only navigates, filters and describes; it can never write or run a tool.
  `d` describes the selected task and `y` shows it as the typed JSON `tasks show --json` prints
  (read-only panels). From 100 columns the tab bar shows the tracker, task counts and board target
  on its right; the cursor row fill is brighter; `?` lists the prompt commands and scrolls. The
  command table, parse, completion and closest match are pure code in `internal/core/commands.go`.
- Tasks goes live (U10 of `docs/design/2026-11-23-feat-tasks-workspace-plan.md`): the 30-second poll
  is replaced by a cheap check about every 5 seconds (the embedded store's manifest file, which moves
  on every write and never on a read) and the tracker is read in full only when it moved; one check
  or read at a time, none while the tab is hidden, a longer wait after a slow read. A change by
  someone else keeps the cursor on its task, adds a `● N changed just now` marker to the panel title,
  and `F` follows the most recently changed task. `H` shows a task's history (who changed what, newest
  first) in its detail, and `abacus tasks history ID [--limit N] [--json]` prints it. `ctrl+s` and
  `ctrl+o` save and apply named queries (`saved-filters.json` in the abacus config directory), and
  `ctrl+p` and `ctrl+n` recall recent `/` queries. `P` switches tracker among the ones you opened,
  through a confirm screen that saves `tracker_dir`, audits it and re-points every Tasks view; no
  tracker is written. New: `internal/taskview` fingerprint, diff, poll scheduler and history parser,
  `core.SavedFilters`, `core.RecentTrackers`, `core.Switcher`, with fixtures captured from real `bd`
  1.3.4 output.
- Dependency graph view in Tasks (U5 of `docs/design/2026-11-23-feat-tasks-workspace-plan.md`): `g` on
  a task (or `v`) shows what blocks it and what it blocks, as boxes with connectors from 100 columns
  and an indented outline below; `g` again shows the whole graph in topological layers with the
  longest chain of unfinished work, cycles, self-dependencies and missing blockers marked. `[` `]`
  depth, `h` `l` siblings or layers, `enter` refocuses or opens the task in the list. The layout is
  pure and deterministic (`internal/taskview/graphlayout.go`, typed `core.GraphView`); the engine's
  bottlenecks are marked on the nodes. `abacus tasks graph [ID | --whole] [--json]` prints the same
  view. The Tasks view strip is now `List Graph Insights`.

- **abacus is one self-contained binary.** bd, Lambe, beads-lease and the Vercel Board CLI are built
  into it (pinned and sha256-verified at build time, zstd-compressed with `-tags embedtools`) and
  unpacked on first use into a private per-user folder (`$XDG_DATA_HOME/abacus/tools/<content
  hash>/`, mode 0700; `ABACUS_TOOLS_DIR` chooses another). The user never installs, fetches or runs
  a script. One resolver in core: an `ABACUS_*_BIN` override, then the built-in copy, then (development
  builds only) sidecar folders and `PATH`. A binary with its tools built in never runs another
  version from `PATH`. Extraction is atomic and locked, refuses links and files that are not private
  to the user, and fails closed on a hash mismatch. Doctor shows each tool as `built in` with its
  version; a failure says what failed, the path and the one fix (a folder to write to, or download
  abacus again).
- The Board CLI is built from its npm package at a pinned integrity (`scripts/board/package-lock.json`,
  `npm ci --ignore-scripts`, then `bun build --compile` per platform) and shipped inside the binary;
  the sha256 of each compiled output is recorded in `EMBEDDED_TOOLS.md` next to the release archives.
- Review fixes: other versions are pruned only under non-blocking locks, by last use (14 days), keeping
  the newest two; a built-in path is re-checked before every run and unpacked again if it vanished;
  interrupted or killed extractions leave nothing; failures are remembered per run and a full disk is a
  write failure; a tools folder under a directory others can write to is refused; a start waits at most
  30 s for another abacus and prints "Preparing built-in tools (first run only)…"; the Board CLI is
  unpacked on first use; a program the system refuses to start gets a plain message with the folder and
  the fix; the bun runtime inside the Board CLI is the sha256-pinned official release.
- `abacus licenses` prints the third-party notices and every license text carried in the binary.
- `make build` (embedded), `make build-dev`, `make release VERSION=x`, `make check-tools`;
  `scripts/embed-tools.sh` replaces `scripts/dev-bundle.sh`.

- Tasks is a real work browser (U1 of `docs/design/2026-11-23-feat-tasks-workspace-plan.md`): every
  task listed (no 8-row cap) with a full-row cursor, status mark, priority, blocked-by and blocks
  marks, type, age, assignee and (from 140 columns) labels; a detail pane with the description,
  comments, what blocks the task and what it blocks, and children with a progress bar; eight stable
  sorts (`s`, `S`); quick filters (`f`: open, ready, blocked, closed, all); a live `/` query
  (`status:open label:ui !assignee:none priority<=1 updated>7d ...`) that `enter` keeps and `esc`
  clears, with typed errors that name the column; Insights as a second view (`v`). New
  `abacus tasks list` and `abacus tasks show ID` print the same typed reports (`--json`,
  `schema_version` 1). Everything derives from one read of the tracker (`bd --readonly export`, a
  fixed read-only argv), so the list, detail and counts agree on what is blocked and ready. New
  packages `internal/query` (the shared filter grammar) and `internal/taskview` (snapshot parse,
  derive, sort, list, detail), with fixtures captured from real `bd` 1.3.4 output. Read only: no
  write path changed.

- Global search (U3 of the same plan): `ctrl+k` opens a live search over Tasks, Board (threads,
  replies, tasks), Leases and Queues (runs, queue, attention, history) with the Tasks query grammar,
  results grouped by domain (20 each), `enter` to jump to the owning tab with the row selected,
  stale-read marks, plain-language not-connected and loading lines, and a history of the last 100
  queries in the abacus state directory. `abacus search QUERY [--domain] [--limit] [--json]` prints
  the same hits (`schema_version` 1, exit codes 0/1/2). The core `SearchIndex` is built only from
  the reports the tabs already hold, so search runs no tool of its own. `queues --json` runs gain an
  additive `workflow` field. `expires` durations point ahead (`expires>2h` is more than two hours from now);
  `search_history` is a new config key (`off` keeps no query history).

- Tasks tree (U2 of the same plan): when a tracker has parent-child links the Tasks list opens as a
  foldable tree of epics and children (`T` switches to the flat list; `h` `l` fold and unfold, `+`
  `-` expand and fold all), with branch lines, a progress bar of closed children on each epic row, the
  ancestors of a filter match kept visible and dimmed, and the selection kept on the same task through
  refreshes, filters and resizes. Fold choices are kept per tracker in abacus's state directory, never
  in the tracker. `abacus tasks list --tree` prints the same typed report (`--json`, `schema_version` 1).
  Orphans, cycles of parent links, duplicate ids and deep nesting are handled and tested; fixtures
  come from a real `bd` 1.3.4 tracker with nested epics. Read only.

- Tasks Kanban view (U4 of the same plan; `v` after List): columns by stored status with card,
  urgent and held counts, closed folded to a count (`Z` shows it), regrouping by priority or type
  (`s`), a derived-blocked badge on the card (never a column), keyboard-first (`h` `l` between
  columns, `j` `k` between cards, `H` `L` moves the card), side by side from 100 columns and a tab
  strip below. Moving a card is a gated write: plan, re-read, confirm screen with the exact command,
  single-use apply, audit before and after. New guarded verb `bd update ID --json --status=S
  --if-status=OLD` (the tracker refuses with exit 13 if the status changed; reported as "changed
  since you opened it"), `bd reopen` for the way out of closed, and a re-read after the write. New
  `abacus tasks board [--json]` prints the same typed report. Core owns the board and the pure move
  planner (`internal/taskview`).

### Changed

- A status change now always names the status the task has (`--if-status`): the TUI edit form and
  `abacus tasks update --status` read the task first and send it, and the write allowlist refuses a
  status update without that guard (and `--force`). `abacus tasks update --status` therefore needs a
  readable tracker. The view strip is now List, Kanban, Insights (`V` from List still reaches Insights).
- The release archive is `abacus`, `LICENSE`, `THIRD_PARTY_NOTICES.md` and `third_party/<tool>/LICENSE`;
  the `bundled/` folder and the shipped manifest are gone. The binary is about 87 MB (darwin-arm64) because
  the tools are inside it.
- No message tells the user to install a tool, run a script or put anything on `PATH` (a tripwire test
  scans doctor, status, setup, every domain command and every TUI render). A plain `go build` says
  "Development build: tools are not built in; build with make build" once, in Doctor only. The Board tab
  says how to point it at a board, never how to install anything. The Board CLI is looked up as `board`
  only; the unrelated npm package `vb` is never run.

- abacus no longer says it has no issue browser: the Tasks tab is its own list and detail view. The
  summary counts and the graph insights moved from beside the list to a second view (`v`), the
  `o` handoff to b9s stays as an optional extra, and the demo tracker is now fourteen tasks with an
  epic, a blocking chain and a cycle (the demo summary's ready count is 3).

## [0.3.0] - 2026-11-22

The headline changes, in plain words:

- **Self-sufficient builds:** abacus ships its own pinned, checksum-verified copies of the tools it
  uses, and `make dev` gives a local build the same set. A missing tool is abacus's problem to
  report, never the user's.
- **A framed, responsive TUI** on every tab, form and confirm screen, from 40 to 140+ columns, with
  a restrained visual language that never depends on color alone.
- **A demo** (`abacus tui --demo`) that shows every tab with invented data and never touches a real
  fleet.
- **Optional Rex workspace layer** (core, adapter and TUI): where each item lives, and a gated jump
  that runs only one validated step on an explicit keypress.
- **Optional in-process graph engine** (`ABACUS_GRAPH_ENGINE=library`) using bv's analysis as a Go
  package. The default is unchanged. Building now needs Go 1.26.11 or newer.
- **Safer confirms:** a confirm that does not fit on screen cannot be applied, and the command shown
  is always the command that runs.

### Added

- The TUI shows the optional workspace layer: the Queues, Leases and Tasks detail shows where the
  selected item lives (session and machine, match, ambiguity with candidates, not placed, cached or
  truncated reads), and at 140 columns and wider the lists get an aligned `where` column. The new
  `w` key on Leases and Tasks (and `o` on Queues for a run the workspace knows) runs only the first
  interactive step of core's open plan, on that keypress, when the placement is unambiguous;
  otherwise it shows a framed notice with the candidates or the command to copy. The key is absent
  without workspace data or a placement. A demo session never runs a step (this also stops `o` on
  an unplaced demo run from handing over the terminal). The demo workspace now places task ac-09.
  See `docs/tui.md`. Without workspace data every screen is unchanged.
- Release notices: `THIRD_PARTY_NOTICES.md` now says the bundled tools ship unmodified and run as
  subprocesses, and that the `abacus` binary also statically links parts of bv's Go packages (bv
  v0.27.0 `pkg/analysis` and dependencies) under bv's license (`third_party/bv/LICENSE`, verbatim).
  It ends with every Go module linked into the binary and its license text, generated offline by
  `scripts/lib/golicenses.sh` from `go list -deps`.
- The library engine reports a stale export (older than `.beads/*.db` or the dolt directory) as a
  degraded insights header and a Doctor warning, shows the export's age otherwise, never reads an
  export above the tracker directory or through a symlink that leaves it, reports an export over
  64 MiB as `export larger than 64 MiB`, and switches off bv's `BV_DEBUG` stderr logger.
- An in-process graph engine for the Tasks insights (opt-in when added, now the only engine: see Changed): set `ABACUS_GRAPH_ENGINE=library` and
  abacus runs bv's analysis package inside its own process (new `internal/graph`) over the
  tracker's `.beads/issues.jsonl` export, with no `bv` binary and no subprocess. The default is
  unchanged (the bv subprocess), `--demo` never uses it, and an unknown value keeps the default
  and shows a Doctor warning. Doctor says which engine is active. The report has the same shape,
  so the Tasks tab and JSON output do not change. How the two differ is in
  `docs/tool-contract.md` ("Graph engine"). The assessment is marked "prototype built".
- `scripts/dev-bundle.sh` (`make bundle`, `make dev`): a locally built binary gets abacus's own
  pinned, sha256-verified copies of bd, lambe and beads-lease in `bin/bundled/`, so Doctor shows
  every tool as `bundled` and tabs are no longer "not connected" on a dev machine. It fails closed
  on any hash mismatch, builds in a temp directory and moves it into place, is idempotent and has a
  `--check` mode. `package-release.sh` now also verifies every manifest tool landed in `bundled/`,
  and a test fails when a tool in `bundled-tools.json` lacks an asset for a release platform.
- `abacus doctor` and `abacus version` report "Bundled tools: 3 of 3 verified" (or what is wrong);
  JSON gains `bundled` (version) and `overview.bundled` (doctor) and tool lines gain `bundled_tool`
  and `optional`, all additive (schema_version stays 1). Doctor's header says `Ready` only when bd,
  lambe and beads-lease are usable.
- `scripts/dev-bundle.sh --out DIR` refuses a DIR that is not empty and does not look like its own
  install (it replaces the whole directory), re-checks each kept tool's license and file modes (and
  drops tools the manifest no longer lists), and manifest tool names must match `^[a-z0-9-]+$`.
- `core.HowToConnect` (map) and `core.HowToConnectInsights` (var) are now `core.HowToConnectFor(domain)`
  and `core.HowToConnectInsights()`, computed from the build kind: no shared state, race-free.

### Changed

- Graph insights are now computed in-process, always. The bv binary is no longer bundled or
  required: the `bv` subprocess provider (`internal/bv`), `ABACUS_BV_BIN`, `bv` in
  `bundled-tools.json`, in the sidecar lookup, in Doctor's tool list and in "Bundled tools" (now
  `N of 3`) are gone, and so is `ABACUS_GRAPH_ENGINE` with its Doctor line (the in-process engine
  from "Added" below is no longer opt-in). bv's analysis package is linked, so the archive's
  `THIRD_PARTY_NOTICES.md` lists bv v0.27.0 as a linked library and `third_party/bv/LICENSE`
  still ships verbatim, now copied from the pinned Go module and checked against a sha256 pin in
  `bundled-tools.json` (`linked_licenses`; the build fails on a mismatch or if the linked version
  is not the pinned one; `update-bundled-tools.sh --license bv` re-pins). The license is shipped verbatim.
- The archive is smaller because it no longer carries the bv binary (bytes, 0.0.0 build before to
  after): darwin-amd64 82,277,755 to 66,749,912 (-15.5 MB), darwin-arm64 75,243,652 to 60,629,053
  (-14.6 MB), linux-amd64 80,695,147 to 65,322,147 (-15.4 MB), linux-arm64 74,049,082 to
  59,936,655 (-14.1 MB). The abacus binary itself already linked bv's analysis and is 30 to 65 KB
  smaller.
- A tracker without `.beads/issues.jsonl` (bd's default) is read for insights through
  `bd --readonly export`, one more fixed read-only argv on the bd adapter's allowlist; an export
  file still wins when there is one.
- A bundled tool abacus cannot use is never "missing" or "install X" to the user. In a release the
  text says abacus's own copy is damaged or was moved, gives the refusal reason when a copy was
  refused, and says to re-extract the archive and keep the folder together; in a dev build
  (`version` is `dev`) it says to run `scripts/dev-bundle.sh`. Optional tools that abacus does not
  ship (Vercel Board CLI, b9s) say they are optional and what they add. Doctor's tool badge reads
  `unavailable` or `optional` instead of `missing`; the raw `where: "missing"` in JSON is unchanged.


- `docs/design/2026-11-22-board-bundling-assessment.md`: how to ship the Board domain without asking for Node (compiled binary measured, native client judged, trust model, recommendation).
- An optional workspace layer. `internal/core` gains a `WorkspaceProvider` capability (not a fifth
  domain; navigation stays four tabs plus Doctor): typed placements saying where a run, lease,
  task or queue row lives as a terminal session, and an open plan (an ordered list of argv rungs
  plus a command to copy) that core never runs. Unknown kinds pass through, text from the
  workspace is sanitized and bounded, and no provider is an empty, non-error result. `status
  --json` gains a `workspace` section only when there is something to report (additive;
  `schema_version` stays 1, and the output is byte-identical without a provider).
- `internal/rex`, the first workspace provider, composes only the `rex` CLI: `ls --json` and
  `version --json` (always `--autostart=false`) behind an argv allowlist and a scrubbed
  environment, gated on API revision overlap (compatible iff `api_revision >= 10` and
  `api_min_revision <= 13`). Placement comes from session labels (conventions are data; `bd-1`
  does not match `bd-1.2`), a label two sessions claim is reported as ambiguous and never picked.
  Only this machine and hosts in `ABACUS_REX_HOSTS` are ever contacted (`-S` can open an ssh
  connection; another machine gets a copy-only "host-not-configured" placement), the environment
  passed on is `HOME`, `PATH`, the XDG dirs and `REX_*` (`ABACUS_REX_PASS_ENV` opts in to more),
  and an unrecognized `ls` shape is a degraded read, never an empty one. No server is not an
  error; an unsupported revision or a failed probe is a Doctor warning, never a failure, and an
  absent Rex does not appear in Doctor or the tool list. `ABACUS_REX_BIN` overrides the lookup.
  The open plan (in `status --json` as `open` on every placement, with `rungs` always a list and
  an `interactive` flag) is the existing `rex -S <machine>` handoff, then the command to copy;
  richer jumps are deferred until verified against a real Rex. The workspace read overlaps the
  other reads with a one second budget, and the adapter caches per-host results for 3 s.
- `tui --demo` has fixture placements (including an ambiguous one) from the demo Leases provider.
  The TUI does not show the workspace yet.
- `abacus tui --demo` shows every tab with invented data: Board, Tasks (with graph insights and the
  confirm flow), Leases and Queues, plus Doctor. The fixtures live in `internal/demo` (core types
  only) and are the same ones the TUI goldens use. A demo session reads nothing from your machine,
  a demo "write" is applied to nothing, and nothing is recorded in the real audit log.
- README: supported platforms, verified on Linux amd64 from the release archive (doctor, setup, TUI with only bundled tools). A plan for Windows support is in `docs/design/`.
- The Board domain: channels, recent threads and messages (author, time, text) and open tasks
  with their state and claimant, read from the Vercel Board CLI (`@vercel/board`, `board` or
  `vb`) as a subprocess behind an argv allowlist and a scrubbed environment. Not found, not set
  up (no board selected, not signed in) and connected are three distinct states, each with the
  exact next step. A `vb` that is not Vercel Board is rejected by its own `--help`.
- `abacus config set board_url URL` and `ABACUS_BOARD_URL` (passed as `--url`), `ABACUS_BOARD_BIN`.
- `abacus board post CHANNEL TEXT` and `abacus board reply ID TEXT` through the plan, confirm,
  single-use and audit gate; the message is re-read by id afterwards.
- Board tab: list with a detail pane, refresh polling only while visible, `o` opens the CLI's
  local web inspector.

### Changed

- `core.Sanitize` now also drops every Unicode format character (word joiner, soft hyphen, tag
  characters and the like) and the blank Hangul fillers, not only bidi controls and zero-width
  characters. `core.ShellJoin` now quotes words containing `=` or `%`.
- The minimum Go version is now 1.26.11 (it follows `github.com/Dicklesworthstone/beads_viewer`
  v0.27.0, pinned exactly), and lipgloss moves from v1.1.0 to the pseudo-version
  `v1.1.1-0.20250404203927-76690c660834` that bv's module requires, with `x/ansi`,
  `colorprofile`, `displaywidth` and a few smaller modules following. Every TUI golden is
  unchanged. The release binary grows by about 1.8 MB (linux/amd64, 8.39 MB to 10.19 MB).
- A visual pass over the tabs, restrained and meaningful: Tasks opens with a bar of the task states
  in proportion (at most 40 cells; blocked in red, in progress in the accent color, closed quiet),
  status is colored by meaning (blocked red, deferred amber, in progress accent) and only P0 is
  alarmed, Queues states get a mark whose shape differs per state, section headings are accent
  colored, and a person or machine (an agent, a lease holder, a run's machine) has one color on every
  tab. Tints come from a palette that never resembles a state color; a 16-color terminal gets the
  two hues it can tell apart. Each color is also carried by a glyph or word, so nothing depends on color:
  the bar uses a different glyph per state and the dot is a character. Selected rows stay plain on
  the highlight. In `--demo`, Doctor now lists the demo tools as demo instead of missing.
- The Tasks forms and the screens around the write gate are framed panels like the other tabs: the
  new and edit forms (fields aligned in a table with a marker and caret on the focused one, the
  error under them), "Checking the current state…", the confirm screen (the "changed since you
  opened it" note, the plan, and the exact command wrapped in full, never cut) and its "applying…"
  state. The first-run setup prompt and its confirm screen, and the not-connected and unavailable
  states of Tasks, Board, Leases and Queues, are framed too. Wording, keys and the write gate are
  unchanged: nothing is written before `y` on the confirm screen. Long titles and commands wrap
  instead of being cut, and a body that does not fit a short terminal ends in a "+N more" row.
  A confirm screen that does not fit cannot be applied: its more-row says to enlarge the terminal
  to review, `y apply` leaves the footer and `y` does nothing until the whole plan and command are
  visible (the same for the first-run setup confirm). The command shown is the command run: an
  argument with an invisible, bidi or control character is shown quoted. While a form or confirm is
  open its keys lead the footer. The not-connected panels of Board, Leases and Queues put how to
  connect first when the height cannot hold everything, and a one-row panel still marks hidden rows.
- Internal: Leases, Queues, Board and Tasks share one list-navigation piece (`listNav`: cursor,
  scroll, selected row identity, drill), with direct tests. Selection and key behavior are unchanged
  (Leases and Queues still pin the selection when its row disappears; Board and Tasks follow the
  clamped row). The Tasks section moved to its own file, and the Board builds only the selected
  row's detail text instead of one per row on every render. No output changed.
- Tasks and Board are drawn in framed panels with aligned columns. Tasks shows the counts and an
  aligned task table in a list panel and the graph insights in their own panel, beside the list from
  100 columns and under it below that. Board shows the summary, channels and aligned thread and task
  tables in a list panel with the selected message or task in a detail panel beside it from 100
  columns (Enter and Esc drill in below that). Selection still follows the thread or task across
  refreshes. The forms, the confirm screen and every write path are unchanged. The README sample
  is regenerated and now ends at a panel border.
- Leases, Queues and Doctor are drawn in framed panels with aligned columns. Leases has a cursor
  (up and down), a detail panel beside the list from 100 columns and Enter and Esc to drill in
  below that. Queues keeps its keys, attention block and selection rules, with its run list as a
  table (a stalled column only when a run is stalled; workflow and last event on wide terminals).
  Doctor shows Areas and Tools side by side from 100 columns and one panel per tool, with long
  details wrapped instead of cut. Columns size to their content and drop by priority as the
  terminal narrows; ids and states keep their width (up to 24 and 12 cells for leases), and a short list in a tall terminal is a
  compact box. Output is otherwise the same data; JSON and CLI are unchanged.
- TUI foundations for the redesign: named breakpoints (`bpMin`, `bpCompact`, `bpWide`, `bpUltra`,
  `hMin`, `hRule`, `hSummary`, `hTall`) in one file with unchanged values, new layout helpers
  (`split`, aligned flexing `fitColumns` and `formatRow`, titled rounded `panel`) and panel and focus styles in the
  theme. The help overlay is now a framed panel with aligned keys. Below 40 columns or 12 rows
  the body says "Terminal too small" and what is needed, with the tab bar and footer kept. The
  golden height 10 became 12 (a 10-row terminal now shows the too-small message). While the terminal is too small the hidden tab gets no keys (tab switching, help and quit still work), so a confirm screen the user cannot see can never be answered; growing the window brings it back. Keybindings,
  CLI output and JSON are unchanged.
- Leases tab renders the typed `LeasesReport` (each lease's own state, tone and detail) instead of
  re-shaping it into text lines first. Output and JSON are unchanged.
- Run states are a typed `core.RunState` (pending, running, deferred, settled, failed, canceled; an
  unknown state from a newer supervisor passes through and is shown quietly). The severity
  mapping lives once in core instead of a string switch in the TUI. The JSON `state` stays a plain
  string, so `schema_version` 1 is unchanged. The TUI no longer colors `active`, `error`,
  `blocked`, `waiting`, `retrying` or `paused`, which the supervisor's state API does not report.
- **Breaking, JSON:** the Board report (`abacus board --json` and `status --json` `domains.board`)
  no longer has `columns` or `insights`. `columns` was never populated (no Board provider existed)
  and `insights` was a copy of the Tasks insights; neither ever held Board data, so no consumer
  can have depended on its content, but a consumer that read the keys will not find them. New
  keys `channels`, `threads`, `tasks` and `truncated` are additive, and `schema_version` stays 1.
  The Board domain no longer runs graph insights (bv); they stay on Tasks.
- A board URL (`board_url`, `ABACUS_BOARD_URL`, or the shell's `BOARD_URL`) must be https, or
  http for a local board (localhost, 127.0.0.0/8, ::1), with no query, fragment or credentials.
  `BOARD_URL` is validated and passed as `--url`, never inherited by the CLI.
- The identity probe (`--help`) runs with no tokens; Vercel Board 0.54.0 or newer is required.
- A Board write whose outcome is unclear (timeout, cancel, network error, unreadable answer) is
  reported as "result unknown", and its idempotency key is derived from (board, op, destination,
  text, 10-minute window), so retrying after an unknown outcome posts at most once. The same
  text to the same place within ten minutes is treated as that retry.
- The write confirm shows the board (and where the URL came from) and, for a reply, the message
  it answers; for a post, whether the channel is new. The `[y/N]` prompt goes to stderr.
- `o` on the Board no longer hands off to b9s (b9s stays on Tasks).

## [0.2.0] - 2026-11-22

Works out of the box: a self-contained archive and guided first-run setup.

### Added

- CI on every pull request and push to main (gofmt, vet, shellcheck, tests), and a release
  workflow that builds the four archives from a version tag. The release workflow needs the
  `ABACUS_RELEASE_TOKEN` secret to read the private beads-lease release.
- Works out of the box: the release archive bundles `bd`, `bv`, Lambe and beads-lease as
  sidecar binaries in `bundled/` (pinned and sha256-verified in `bundled-tools.json`, built by
  `scripts/package-release.sh`, refreshed with `scripts/update-bundled-tools.sh`), with their
  licenses in `third_party/` and `THIRD_PARTY_NOTICES.md`. abacus looks for a tool next to its own
  executable, then `../libexec/abacus/`, then `bundled/`, then `PATH`; an `ABACUS_*_BIN` override
  still wins. A bundled tool is run only if it is a regular, executable, non-world-writable file.
- First-run setup, never silent: Tasks offers to create a managed fleet workspace (`bd init`
  through the write gate, with a new narrow `init` verb), Leases offers an actor name, Queues
  offers to write an abacus-owned Lambe config (`lambe init`, no daemon started). Each is a
  confirm screen with the exact command and an audit entry. `abacus setup [--json] [--yes]
  [--dry-run]` does the same from the command line, and `abacus config show|get|set|path` edits
  `$XDG_CONFIG_HOME/abacus/config.json` (`actor`, `tracker_dir`, `lambe_config`).
- Doctor leads with "Ready" or "Needs attention", one line per area, and where each tool was
  found (bundled, PATH, override, missing) with its version; `doctor --json` gains an
  additive `overview`.

### Changed

- An empty tracker reads "no tasks yet" in Insights instead of a bv failure, and bv is not run.
  A bv failure on a tracker with tasks is one plain line; the reason moved to Doctor.
- Empty or unconfigured domains say so in one plain line each; the Board no longer shows
  implementation details (they stay in the README and Doctor).
- Child tools run with the sidecar directories first on `PATH`, so bv finds the bundled bd.

## [0.1.0] - 2026-11-22

First release: one cockpit for Beads-powered agent fleets.

### Added

- Domain-first TUI (`abacus tui`, `--demo` for fixtures): Board, Tasks, Leases, Queues and
  Doctor, with an adaptive light/dark theme, a width-responsive layout (side by side from
  100 columns, stacked below), `/` filter, `?` help and `NO_COLOR` support. Domains with no
  provider show how to connect instead of disappearing.
- Read commands: `abacus tasks|leases|queues|board [--json]`, plus `status`, `doctor` and
  `version` (JSON carries `schema_version` 1; `status --json` adds a `domains` section).
- Tasks writes through `bd` only: `abacus tasks create|update|close` and `n`/`e`/`x` in the
  TUI. Every write is an explicit plan with a confirm step, applied once, with a fail-closed
  audit log, `--dry-run` and `--yes`. A timeout reports "result unknown" rather than "not
  applied".
- Graph insights (ready work, blockers, critical path, cycles) from beads_viewer, run as a
  separate read-only process; absent tools degrade to a "not connected" hint.
- "Open in full view" handoff to b9s on an explicit keypress.
- Providers detected through their own CLIs and APIs: Lambe (queues, runs, attention,
  history), beads-lease (leases, doctor), `bd` (tasks) and `bv` (insights).

### Security

- Read and write allowlists per provider, matched argument by argument; no shell; text from
  tools is sanitized, including bidi and zero-width characters, before display.

### Known limits

- Never run against a real fleet by the maintainers' tests: only fakes, fixtures and
  isolated temporary trackers.
- The TUI has not been reviewed on every terminal; goldens are rendered through a fixed
  color profile.
- Leases, Queues and Board writes are blocked on upstream surfaces (see the README).
