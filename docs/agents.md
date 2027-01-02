# Agents

The Agents tab shows coding agents that Abacus can find on the local machine. Open it with
`:agents` in the TUI, or use `abacus agents` from a shell.

```sh
abacus agents --harness codex
abacus agents --json
```

Native discovery reads local session data for Claude Code, Codex, OpenCode, pi, Gemini CLI, Copilot CLI,
Qwen Code and Hermes Agent; Grok and Aider can appear through process discovery only (the "Harness support"
table says what each one gives). The optional bundled abtop monitor adds live detail,
including child processes, listener ports, subagents, and orphan-port alerts. Both sources are
read-only.

### The monitor

`abacus monitor` is a full-screen, btop-style view of this same report: host vitals, the rate-limit gauges, a row per
agent (state, where, age, context gauge, per-turn token sparkline, ports and child processes) and the selected agent's
detail. It is the same read, so it never shows a fact the tab and `abacus agents` do not. `--once` prints one plain-text
frame (`COLUMNS` sets the width); `--interval D` sets the refresh (at least 250ms); `--theme auto|basic|mono`, or `t` in
the view. `NO_COLOR` always wins. Keys: `j`/`k` or arrows move, `g`/`G` jump, `r` refreshes, `q` quits.

The report's `host` object is the machine's own load (`cpu_percent`, `mem_used`/`mem_total` in bytes, `load` = the 1, 5
and 15 minute averages). Each part is read through gopsutil and is absent when it could not be read. CPU is the busy share between two samples taken at least one second apart by the feed itself, so the first read of a process (a one-shot `abacus agents --json`, the first monitor frame, a fresh `serve`) has no `cpu_percent`; later reads do. On Windows the load average is an estimate that starts at zero, so an all-zero answer is left out until it warms up.

## What an agent is

The `AgentsReport` JSON uses `schema_version` 1. It includes `agents[]` and `rate_limits[]`.
The report also carries an optional `host` object (see [The monitor](#the-monitor)). The live monitor can also supply `orphan_ports[]` and `token_rate`. If a source cannot be read,
`notes[]` records the problem and the report still includes the available sources.

| Field | Meaning |
| --- | --- |
| `id`, `harness`, `pid`, `session_id` | `claude-code`, `codex`, `opencode`, `gemini-cli`, `aider`, `pi`, `copilot-cli`, `qwen-code`, `grok`, `hermes`; the id is harness plus pid, else harness plus session |
| `repo`, `branch`, `worktree`, `cwd` | from the directory's own git files (`.git`, `HEAD`, `commondir`); `worktree` is set only for a linked worktree |
| `state` | `running`, `idle`, `waiting` (wants a person), `error`, `stopped`, `unknown`: a closed set, anything else becomes `unknown` |
| `source`, `sources` | how `state` was learned and every source that saw the agent (below) |
| `waiting_for` | what the agent itself says it waits for (`permission prompt`, `input needed`); absent when it does not say |
| `task` | the last prompt a person typed (or the monitor's title), one line, at most 160 characters, obvious credentials masked |
| `last_activity` | when its session file last changed (RFC 3339, UTC) |
| `tokens`, `cost_usd`, `context_pct` | pointers: absent means unknown, never zero |
| `context_tokens`, `context_window` | what the last model call read in, and the model's limit when the harness records one (Codex does; Claude Code, pi and OpenCode do not). `context_pct` is derived from the two when no source gave a share; a call larger than its window is unknown, not 100%+ |
| `turn_tokens` | one point per model response, oldest first, at most 120, for a sparkline. Cache reads are left out (input, output and cache writes are counted). It covers the part of the session file a bounded read saw (the last 512 KiB), not necessarily the whole session; OpenCode records none |
| `git` | `added` (new or untracked files) and `modified` (every other change, deletions and renames included) uncommitted in the agent's repository; absent when git could not be read, `{0,0}` when the tree is clean |
| `term` | where its terminal is: `kind`, `ref` and a `command` a person can copy; abacus never runs it |
| `ports`, `children`, `subagents` | live detail from the monitor |

### Harness support

What each harness gives beyond its process. A dash means unknown (absent in the report), never zero.
`abacus agents` and `--json` use the id in the first column.

| Harness id | Discovery | Tokens | Context | Task | Status |
| --- | --- | --- | --- | --- | --- |
| `claude-code` | process + session files | yes | window unknown | yes | its own word, else inferred |
| `codex` | process + session files | yes | with window | yes | inferred |
| `opencode` | process + database | yes | - | title | inferred |
| `pi` | process (corroborated) + session files | yes | window unknown | yes | inferred |
| `gemini-cli` | process + session files | - | window unknown | yes | inferred |
| `aider` | process (corroborated) | - | - | - | process only |
| `copilot-cli` | process (corroborated) + session files | - | - | yes | inferred |
| `qwen-code` | process (corroborated) + session files | - | with window | yes | inferred |
| `grok` | process (corroborated) | - | - | - | process only |
| `hermes` | process (corroborated) + database | yes | - | title | idle once ended, else unknown |

### Evidence: a guess is never shown as certain

Every state carries where it came from. In the TUI a state that is an inference from files or a bare
process is drawn with `~` (`idle~`); one the monitor reported is not.

| `source` | Meaning | Strength |
| --- | --- | --- |
| `hook` | the harness announced it itself (reserved, see Later) | strongest |
| `monitor` | the live monitor, which watches processes and sessions together | strong |
| `transcript` | inferred from the last records of the session file and its age | a guess |
| `pane` | inferred from a terminal pane | a guess |
| `process` | a matching process exists, nothing is known about what it does | `unknown` |

When two sources see the same agent (same harness and pid, or same session id) they are merged: each
field comes from the strongest source that has it, and `state` and `source` from the strongest source
that knew a state.

### How a state is inferred from a session file

Only the tail of a file is read. The last meaningful record and the file's age decide:

| Last record | Age | State |
| --- | --- | --- |
| a person's prompt, or a tool's result | up to 3 minutes | `running` |
| the same | longer | `unknown` (a long tool run looks like this) |
| the model asked for a tool | up to 5 seconds | `running` |
| the same | up to 30 minutes | `waiting` (a permission prompt, or a long tool: a guess) |
| the model finished its turn | any | `idle` |
| an API error | under 30 minutes | `error` |

pi's last records map the same way (a user message, a tool result, a response that stopped for a tool, a
response that ended, an error); OpenCode's own busy and idle stamps stand in for the last record.

A session with no process is `stopped` (shown for 15 minutes after its last change); when the
process list itself could not be read it is not called stopped.

## Sources

A process named only `pi`, `aider`, `copilot`, `qwen`, `grok` or `hermes` (names common enough to be something
else) is listed only when something corroborates it: pi's session folder for its directory exists, aider's
history files are in its directory, Qwen Code's project folder for its directory exists, Copilot CLI's
`~/.copilot/session-state`, Grok's `~/.grok` folder or Hermes's `~/.hermes/state.db` exists (these three are
machine-level evidence: they show the tool is installed for this user, not which directory the process works
in; such a row is drawn as a guess, `~`, with source `process`, and a machine that has the folder but runs some
other program called `copilot` or `grok` would still be listed). A package path in its arguments
(`@mariozechner/pi-coding-agent`, `aider-chat`, `@github/copilot`, `@qwen-code/qwen-code`) is enough by itself,
but it must match on a path boundary: `@github/copilot-language-server`, `@github/copilot-sdk` and
`@qwen-code/qwen-code-sdk` are other packages and are not agents. Hermes Agent is a Python console script, so
`python3 /venv/bin/hermes` (any `python3.N`) counts as the bare name `hermes` and needs its state database too.
`gemini` is distinctive enough to stand alone.

**Native** (always there, in this process, no helper and no daemon):

- *Processes*: the process list through `gopsutil` (BSD-3-Clause, maintained), keeping processes whose
  name or first arguments match a known harness. A helper whose parent is the same harness is not a
  second agent. The directory of each match is read for git facts.
- *Session files*: `~/.claude/projects/*/*.jsonl`, `~/.codex/sessions/YYYY/MM/DD/*.jsonl` and
  `~/.pi/agent/sessions/--<directory>--/*.jsonl` (a session folder pi's own settings move elsewhere is
  not looked at). Gemini CLI, Copilot CLI, Qwen Code and Hermes each have their own budget of 24 files and 8 MiB per read, so
  one of them cannot use up another's. Reads are bounded: the last 512 KiB of a file (plus the first line of a Codex file, where its identity is), at
  most 64 files and 24 MiB per read, under a deadline. Text is sanitized (control characters removed,
  one line, credentials masked) before anything shows it. On Windows only the process list is read.
- *Claude Code's own state*: `~/.claude/sessions/PID.json`, which it keeps for each session it runs. Its
  `status` (`busy`, `shell`, `idle`, `waiting`), `waitingFor`, `sessionId` and `startedAt` are read, and
  nothing else of it. It is the harness's own word (`source: hook`), so it wins over the transcript and a
  monitor: a permission prompt is known, not guessed, and `waiting_for` holds it. A file older than its
  process is ignored; a version without the file, or with a status abacus does not know, falls back to
  the transcript.
- *OpenCode's session database*: `$XDG_DATA_HOME/opencode/opencode.db` (else `~/.local/share/opencode/`),
  read through a pure-Go SQLite driver linked into abacus (`modernc.org/sqlite`, BSD-3-Clause, no cgo, no
  `sqlite3` program: users install nothing; the driver adds about 6 MB to the binary, and its license texts and those of the modules it needs ship in the notices). It is opened `mode=ro&immutable=1` with `query_only`, only
  after the path is checked to be a regular file: no lock is taken and no `-shm` or `-wal` file is
  created, so nothing is ever written next to OpenCode's data. The price is that rows still in OpenCode's
  write-ahead log are invisible until it checkpoints, so a live session can lag; its state is therefore
  read with the same age rules as a transcript (a `busy` stamp older than three minutes is `unknown`, never
  `running`). A database over 2 GiB is not opened (a note says so); text columns are cut inside SQLite (title and model 400, directory 1024 characters). The newest 50 sessions of the last 7 days are read; a session with a parent is a subagent and
  not an agent of its own. The table must have `id`, `directory` and `time_updated`; every other column is
  optional, so a layout change costs a field and a different file reads as "nothing here". Any other
  failure (a corrupt file, a torn read) is a note. The column names come from OpenCode's own schema as
  described by the parallel work, not from a live OpenCode checked here: the invented test databases pin
  what is read, and a real one should be looked at before relying on `state`.
- *Rate limits*: Codex writes the account's limits into its session files (a `token_count` event); the
  newest read wins and the window length decides which slot it fills, so a free plan's 30-day window is
  never drawn as 5 hours. A read dated in the future (past two minutes of clock skew) is as untrustworthy as one with no time and is stale too. A limit named for one model is not the account's and is ignored. Claude Code
  keeps its limits out of session files. The native provider reads `abtop-rate-limits.json` from
  `~/.claude` and, when set to an absolute path, `CLAUDE_CONFIG_DIR`. The newest status-line reading
  wins, with the configured directory preferred on a tie. A status-line hook creates the file.
  Every entry older than ten minutes, or with no time, is `stale`: the tab draws it dim with no reset
  countdown, since the window may have rolled over. One entry per harness is kept, the most recently
  updated winning when two sources saw the same account.
- *Uncommitted files*: for an agent that runs inside a repository, `git status --porcelain=v1` after a
  read-only `git config --name-only --get-regexp` that finds the filter names in effect. This is the one
  place abacus runs a program in a directory a repository controls, so exactly what is switched off, on
  the command line (which beats the repository's own configuration): `core.fsmonitor` and
  `core.untrackedCache`; submodules are not inspected (`--ignore-submodules=all`; the fsmonitor override
  is also what stops a submodule's own fsmonitor, as it travels to the status git starts there); and every content filter the configuration defines
  (`filter.NAME.clean`, `.smudge` and `.process` set empty, `.required` set false), since a `.gitattributes` line can make git run
  a filter to compare a file with the index. A filter name that is not plain text makes the count
  unknown. Also: `GIT_ATTR_NOSYSTEM`, `core.attributesFile=/dev/null`, no optional lock, an environment cut
  to what git needs, a 3 second deadline and a 2 MiB output cap. Not switched off: git itself, the user's
  global configuration, and the repository's own `.gitattributes` (its filters are emptied, not its
  attributes). `status` runs no hooks, textconv or `diff.external`. Only an absolute directory that
  already has a repository is asked, at most 24 directories per read, four at a time, each answer reused
  for 15 seconds. No git, a failure or a timeout is `git` absent. Real hostile-repository tests (a filter
  with `.gitattributes`, a submodule's own fsmonitor, the repository's fsmonitor) check that none runs.
- *Terminals*: Rex first, then tmux. For Rex, the variable `REX_BLOCK` is read from the agent's
  process environment (`/proc/PID/environ` on Linux, `kern.procargs2` on macOS; the rest is dropped
  unread, and Windows is not read). For tmux, `tmux list-panes -a` (one fixed read-only argv, short
  deadline, scrubbed environment); the agent's process, or an ancestor, is matched to a pane's process.
  Every block and pane id is validated before it is put in a command line a person copies.
  `cmux surface` exists as a `term.kind` value for later.
- *Omnigent*: `OMNIGENT_TERMINAL_LAUNCH_SESSION_ID`, the only other variable read, says which Omnigent
  session an agent is. The factory view and the home screen then count it once, as that session. An agent
  that such a session starts inherits the variable and stays an agent of its own.

- *Gemini CLI*: `~/.gemini/tmp/<project>/chats/session-*.jsonl`, where `<project>` is the slug that
  `~/.gemini/projects.json` gives the process's directory (older installs: the SHA-256 of the directory; a slug that
  is not `[a-z0-9-]` is ignored). Layout and record shapes verified against Gemini CLI's own source
  (`chatRecordingService.ts`, `storage.ts`, `projectRegistry.ts`). Messages Gemini rewrites when their usage arrives
  count once; `$set`/`$patch`/`$rewindTo` lines are not applied (after a rewind the state is that of the last
  message until Gemini writes the next); a message whose tool calls were all cancelled ends the turn (`idle`); subagent files (one folder deeper) are not read. The
  records carry no directory, so a session belongs to a process by the directory it was found through. Context is
  the last response's prompt size; there is no session total (`tokens` stays absent) and no window.

- *Copilot CLI*: `~/.copilot/session-state/<session id>/events.jsonl`. The folder layout is from the Copilot SDK's
  session-persistence docs and the CLI's changelog; the event shapes are from the SDK's generated session-event
  schema and streaming-events reference (the CLI is closed source, so no source of its own was read). Only
  persisted events are in the file: `assistant.usage` and `session.idle` are ephemeral, so there is no per-call
  usage and no idle marker. `tokens`, `context` and `turn_tokens` therefore stay absent, and state is inferred
  from the last of `user.message`, `assistant.message` (with or without tool requests), `tool.execution_*`,
  `permission.requested`, `assistant.turn_end` and `session.error`. The directory comes from `session.start` /
  `session.context_changed` (`workspace.yaml`, whose format is not published, is not read; a flat pre-1.0.11
  `<id>.jsonl` is not read). The 200 newest session folders (by folder time, of at most 50,000 listed) are looked into and the 24 newest logs
  read; with no Copilot process only a log written within the last 15 minutes is read at all.

- *Qwen Code*: `~/.qwen/projects/<directory>/chats/<session id>.jsonl`, `<directory>` being the process's
  directory with every character that is not a letter or digit turned into `-`. Layout and record shapes verified
  against Qwen Code's own source (`storage.ts`, `paths.ts`, `chatRecordingService.ts`). Records of type `system`,
  records with a subtype and side-chain (subagent) records are bookkeeping and are skipped; the `.runtime.json`
  sidecar is not read. Context is the last response's prompt size, with the model's window when the record names
  it; there is no session total.

- *Hermes Agent*: `~/.hermes/state.db` and `~/.hermes/profiles/<name>/state.db` (at most eight profiles), the
  `sessions` table (layout verified against Hermes's own `_schema_ddl.py` and session-storage guide), opened
  `mode=ro&immutable=1` like OpenCode's, regular files only, 2 GiB cap, text columns cut inside SQLite. Hermes's
  gateway writes in WAL mode, so a live session can lag until a checkpoint. Only sessions with a directory are
  read (a messaging gateway's have none); subagent, cron and kanban sessions are dropped inside SQLite (so they
  cannot use up the 50-row limit), and a session that a compression carried on into a child is the child (a
  session with a parent is kept: it may be that child). Messages are not read: `task` is the session title,
  `tokens` is input + output + cache writes, `context` is unknown, and the state is `idle` once the session has
  ended and otherwise `unknown`, never `running`, because Hermes stamps its activity on every reply and the
  reader cannot tell a turn in progress from a finished one.

**Live monitor** (built in, optional): a pinned release of `abtop` (MIT) is carried inside abacus
like the other add-on tools (pinned version and sha256 per platform in `internal/core/pins.go`, its
license shipped verbatim). It adds the real process behind a session, context use, rate limits, child
processes and the ports they hold, subagents, and orphaned ports. abacus runs exactly one argv,
`--json`, with a deadline, an 8 MiB output cap and an environment cut to the variables it needs to find
its files. Its other modes (a terminal UI, a hook installer, an updater) cannot be reached.
Set `ABACUS_ABTOP_BIN` to override the bundled executable. A development build can use native
sources by itself. If the monitor is missing or unavailable, its additional telemetry is omitted.

The monitor's JSON has no schema version. The shape this build reads is that of the pinned release
(`internal/agents/testdata/monitor-v0.5.5.json`, an invented snapshot in that shape). Unknown fields
are ignored and missing ones are unknown; an answer with no `sessions` list, or not JSON, becomes a
note and the native sources carry on. An activity word the build has not heard of is `unknown`.
Re-pinning the monitor means re-reading its `snapshot.rs` and updating the fixture and the tests.

## Privacy and safety

- Every string that comes from outside abacus (session files, the process list, the monitor's JSON,
  git files) is cleaned in one place before any front end sees it: control and escape sequences, bidi
  and zero-width characters are removed, text is one line and bounded. That covers agents, ports,
  child processes, rate-limit labels, the cwd and harness ids, so the CLI, `--json`, the TUI and search
  all get safe text.
- Credentials are masked on a best-effort basis: well-known token shapes (`sk-`, `ghp_`, `xox`, AWS
  keys, `Bearer ...`), a flag that names one (`--api-key`, `--token`, `--password`, `--secret`, ...),
  `NAME=VALUE` where the name contains KEY, TOKEN, SECRET, PASSWORD or CREDENTIAL, and a password inside
  a URL. A secret in plain prose, behind a flag with an ordinary name, or as a bare `-p VALUE` is not
  recognized. Treat `task`, commands and directories as private regardless.
- Only regular files are read. A FIFO, device or socket named like a session file (or standing in for
  `.git/HEAD`) is refused before it is opened, and the real file system opens non-blocking, so one cannot
  hang a read.
- Only agents run by the current user are listed. `abacus agents --all` includes other users' agent
  processes (the process list is world-readable on most systems; their session files are not, so those
  rows show a process only). The TUI shows your own only. The monitor, when present, lists what it can
  see as the user abacus runs as.
- Two live processes are never merged into one agent because they share a session id (a resumed session
  can be open twice); records merge on harness and pid first.
- Terminal lookup through Rex goes by name (the worktree or repository), so it is offered only when one
  agent carries that name; the Rex block or tmux pane found from the agent's own process is the exact route and stays
  in the detail as the line to copy.

- Everything is read only; there is no write path, no network and no new daemon.
- `task` is derived from your own prompts and can still carry project context. `--json` prints it.
  Treat the output as private.
- Tests use fixtures and temporary directories only: every outside source (process list, files,
  terminals, the monitor) is injected, so no test reads the real `~/.claude`, `~/.codex` or process list.

## Terminal kinds: rex and tmux detected, cmux later (design note)

`term` is `{kind, ref, command}`. `kind` is one of `tmux pane`, `cmux surface`, `rex session`; `ref` is
the address in that tool's own terms; `command` is a line a person can copy to get there.
`rex session` and `tmux pane` are detected; `tmux pane` comes from `tmux list-panes -a` matched to the
agent's process or an ancestor.

- **cmux surface**: cmux gives every terminal surface an id and a workspace, and exports them into the
  surface's shell environment. The step is to read those variables from the agent's process (or its
  ancestors) and emit `kind: cmux surface`, `ref: <workspace>/<surface>` and a focus command from
  cmux's own CLI. It is read only, like the tmux match, and needs a verified list of the variable
  names and CLI verbs before it is written; none is guessed here.
- **rex session**: `ref` is the block id from `REX_BLOCK` and `command` is
  `rex focus -s BLOCK BLOCK` (a full block id also names its session). It is preferred over tmux, and
  offered only when the Rex server (a process named `rex`) is an ancestor of the agent with no tmux,
  screen or zellij process between them: otherwise the variable was only inherited, from wherever a
  multiplexer's server was started or by something launched from a block and since detached. Limits: `rex focus` moves the focus
  inside the session; it does not switch a client that is showing another session, and Rex 1.0.1 has no
  attach verb. The command names no server, so it reaches the default one.
- Separately, the workspace layer the other tabs use (verified against Rex 0.1.0-preview.25, see
  `docs/tool-contract.md`) places an agent by name. In Rex's words a session holds tabs (windows) and a
  tab holds panes (blocks); abacus reads session labels and pane labels (a tab's label is not read yet).
  An agent is a workspace item of kind `agent`, named by its worktree or else its repository (an agent
  with neither has none, and nothing is guessed from a path). Where a Rex session or pane is named for
  that, the detail shows its placement, `w` offers the usual open plan, and `m` brings its pane forward
  after the same confirm screen. `W` (work on this) is refused on an agent row: it starts a new agent
  for a task. Two agents in the same repository share a name, so a placement can be ambiguous, and the
  layer then says so rather than choosing. The `term` line stays in the detail as the exact route.
- Whatever the kind, abacus never runs `command` itself from the Agents tab, and a ref that does not
  match the kind's expected shape is dropped rather than put in a command line.

## Later: a hook receiver (design only, not built)

A harness's own hooks give the strongest evidence (`source: hook`): Claude Code and Codex can run a
command on events such as a prompt being submitted, a tool about to run, a permission being asked and
a turn ending. The step would be an explicit `abacus setup` item that shows the exact change to the
harness's settings file (the diff, the file, the command that will be added), writes it only after
the usual plan, confirm, single-use apply and audit, and can be undone by removing that one entry. The
hook command would append one line of JSON per event to a file in abacus's own state directory (mode
0600, size-capped, never in a repository); the Agents feed would read its tail like a session file
and give those states `hook` evidence. Until then nothing here edits any harness configuration.

## Why one Agents domain

A parallel "Sessions" domain (PR #57) answered the same question with a second report, tab and command.
Two places for the same agents would disagree, so its genuinely new capabilities were ported here as
additive fields and sources, rewritten to this package's conventions (injected sources, text cleaned in
core at one door, bounded reads, regular files only, no real home or process reads in tests, invented
fixtures). Not ported: the second domain, command, tab and report types, its own process discovery (the
process list, ports and the monitor already cover it), its incremental file cursors (bounded tail reads
are simpler and safe), the `abacus sessions` schema, and a per-session OpenCode turn series (the
`session_message` table was not read; OpenCode has no `turn_tokens`).

## Harnesses that are process-only, and the generic reader that was not ported

- **Grok** (`grok`): xAI's documentation says only that sessions live under `~/.grok/sessions/`, keyed by working
  directory, and says nothing about what is inside; the file names and record shapes known from other tools'
  readers (`summary.json`, `updates.jsonl`, `signals.json`) come from third parties, not from xAI, and a second
  Grok CLI (superagent-ai/grok-cli) keeps its sessions in a SQLite file, `~/.grok/grok.db`, instead. Neither was
  verified against a real install, so Grok is listed from its process (corroborated by the `~/.grok` folder) and
  nothing else is read.
- **Not ported**: the generic mapping-driven JSONL reader of PR #57. The three JSONL formats read here differ in
  what matters (Gemini rewrites a message in place and edits earlier lines with `$set` and `$patch`, Copilot wraps
  every event in an envelope and keeps its usage out of the file, Qwen stores Gemini-API parts), so a declarative
  mapping would need an expression language to cover them, which is more code to bound and test than the three
  small readers. Add a reader when a harness's format is verified.

## Credits and references

- [abtop](https://github.com/graykode/abtop) (MIT): the live monitor, and the inspiration for the
  per-session context gauge, rate-limit gauges, ports, subagent tree and orphaned-port panels.
  abacus draws them natively over its own typed report and imports none of its code.
- [agent-deck](https://github.com/asheshgoplani/agent-deck) `docs/status-detection.md` and
  [agentsview](https://github.com/wesm/agentsview)'s transcript parsers (both MIT) were read as
  references for how to tell what an agent is doing from its files. No code was copied.
- [gopsutil](https://github.com/shirou/gopsutil) (BSD-3-Clause): the process list, linked into the
  binary; its license ships with abacus.
- [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) (BSD-3-Clause) and the modules it needs:
  the SQLite driver that reads OpenCode's database, linked into the binary; every license text ships
  with abacus (`abacus licenses`).
