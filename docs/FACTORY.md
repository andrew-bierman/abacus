# Factory: Abacus, Lambe and Rex across machines

A factory here is a small set of separate tools that together let you queue coding work on one
machine and have agents do it on others. This page says what each piece does, how to set it up on
a new machine, what was actually run end to end, and where it falls short of other factories.

Nothing on this page needs a server you host. Each piece is a single executable and a config file.

## Trackers: the default store, and lambe

The default tracker is taskstore's `files` adapter (`.tasks/`, one JSON file
per task, no binary or daemon). Abacus reads it through taskstore v0.4.0
(`internal/trackerstore`); `bd` keeps its `--readonly export` path where
taskstore would lose data. Lambe today is still bd-only: its tracker is
`bd` (`internal/tracker/local.go`), so a files-default factory needs lambe to
gain a taskstore-backed tracker — see the gap issue linked from the PR. Until
then, `abacus pack install factory --yes` installs lambe and the files default
is what abacus itself reads.

## The pieces

| Piece | What it does | Required |
|---|---|---|
| **Abacus** (this repository) | The glue and the operator's view. Lists queues on every machine, adds, retries and stops one task with a preview, an idempotency key and an audit entry, and shows the Factory board (who needs you, what is blocked, what is running where). It runs no agents. | yes |
| **[Lambe](https://github.com/andrew-bierman/lambe)** | The supervisor daemon. It claims tasks from a tracker, starts an agent on each, checks the work with gates (shell checks, CI, an agent review), retries up to a cap and parks what it cannot finish as needs-human. It follows the Symphony spec; see [Symphony conformance](#symphony-conformance). Abacus ships a pinned Lambe built in. | yes, one daemon per machine that runs agents |
| **Rex** | Terminal sessions across machines. Abacus and Lambe use it as one way to reach another machine, and Abacus can open a run's terminal in it. | no: SSH works instead |
| **rex-fleet, rex-ledger, rex-status, rex-worktree-ops** | Companion Rex tools: fleet health, recorded commands, agent-pane triage, and per-worktree ports. Abacus can show each as a card. | no: each is opt-in |

How they connect:

```text
 your machine                                   another machine
┌──────────────────────────────┐               ┌──────────────────────────────────┐
│ abacus queues / factory / TUI│               │ lambe run   (daemon, state API   │
│   └─ built-in lambe          │   Rex or SSH  │   on loopback only)              │
│        lambe act  --host X ──┼──────────────►│   ├─ tracker (beads, GitHub      │
│        lambe global --host X │               │   │   Project, or a command)     │
│ audit.jsonl                  │               │   ├─ agent per task, in its own  │
└──────────────────────────────┘               │   │   workspace                  │
                                               │   ├─ gates, review, attempt cap  │
                                               │   └─ actions.jsonl (audit)       │
                                               └──────────────────────────────────┘
```

Abacus never talks to another machine's state API. It runs its own Lambe, and that Lambe runs the
other machine's `lambe` over the transport. Tokens and loopback ports stay on their machine.

### Rex is a control transport, not an agent transport

Lambe refuses `transport: rex` together with `worker: true`. There are two shapes that work:

- **A daemon on each machine, controlled over Rex or SSH.** Each machine runs its own `lambe run`
  with its own tracker and agents. Your machine lists it under `hosts:` and Abacus drives it. This is
  the shape that was run end to end (see [What was verified](#what-was-verified)).
- **One daemon with SSH worker hosts.** A single `lambe run` dispatches agents to other machines
  listed with `transport: ssh` and `worker: true`. See Lambe's `docs/MULTI-MACHINE.md`. This shape
  was not run for this page.

## Install on a new machine

On every machine:

```sh
# Abacus (add-ons are opt-in: abacus addon install bd, then lambe, then beads-lease)
curl -fsSL https://raw.githubusercontent.com/andrew-bierman/abacus/main/scripts/install.sh | bash
# or: brew install andrew-bierman/tap/abacus

abacus doctor          # add-ons are optional; install the ones you use
```

On a machine that will run agents, also install Lambe on the login `PATH` (the other machine's
Lambe runs it by name), an agent it can start, and a tracker:

```sh
curl -fsSL https://raw.githubusercontent.com/andrew-bierman/lambe/master/scripts/install.sh | sh
lambe init             # writes a starter config, workflow and gate
lambe doctor           # checks the agent, the tracker and anything that would stall a run
lambe service install  # keeps the daemon running (launchd or systemd)
```

Queue actions need Lambe 0.25.0 or newer on both sides (`lambe act` first shipped there). On
Lambe 0.26.0 and newer the daemon also needs `stateapi.actions: true` (see below). Lambe 0.25.x has
no `actions` key, rejects it as an unknown config key, and needs only `stateapi.enable: true`.
Abacus builds from 0.90.5 on carry Lambe 0.25.2; earlier builds answer `incompatible`
for add, retry and stop.

Rex is optional. If you use it, install it, pair the machines, and check `rex -S NAME whoami` from
your machine before you put the name in a config.

### Configure the machine that runs agents

The daemon's config needs the state API turned on and at least one named workflow. This is the
config that was used for the run described below, with the agent swapped for a real one:

```yaml
# lambe.yaml on the machine that runs agents
harness: pi                    # or codex, claude, opencode, a named profile, ...
trackers:
  - name: work
    type: repo                 # a beads tracker in this repository
    path: /path/to/repo
stateapi:
  enable: true                 # loopback only; needed for add, retry and stop
  actions: true                # Lambe 0.26.0+: allow operator actions (separate opt-in)
supervisor:
  attempt_cap: 2               # attempts before a task becomes needs-human
workflows:
  - name: build
    label: work:build
    path: workflows/build.md
  - name: reviewed
    label: work:reviewed
    path: workflows/reviewed.md
```

`stateapi.actions: true` is a separate opt-in in Lambe 0.26.0 and newer, under `stateapi` beside
`enable`. With `enable: true` alone the state API serves queue reads, but every action, including
a preview, is refused with `unsupported: operator actions are off; set stateapi.actions: true`.
Lambe 0.25.x does not have this setting; omit it there.

A workflow is a Markdown file with front matter. The gate decides whether the work is done:

```markdown
---
max_turns: 5
gates:
  checks:
    - {name: tests, type: shell, command: "go test ./..."}
    - name: review
      type: review             # a second agent reads the diff
      reviewer: claude
      builder: pi              # must differ from the reviewer
      edits: false
      max_cycles: 2            # failed reviews before the task is parked as needs-human
---
Complete this task in the current workspace, then stop.

Task: {{ issue }}
```

### Configure your machine

Your machine needs only a Lambe config that names the other machines. It needs no tracker:

```yaml
# ~/.config/lambe/config.yaml on your machine (mode 0600)
hosts:
  - name: mbp                  # the name you pass to --host
    transport: rex             # or ssh
    target: mbp                # the Rex label or SSH destination; defaults to the name
    lambe: /Users/you/.local/bin/lambe   # only if lambe is not on the login PATH there
```

Abacus reads the same file. To keep a separate one, set `lambe_config` (`ABACUS_LAMBE_CONFIG`); see
[Settings](config.md).

## Use it

```sh
abacus queues                                    # queues here and on every host
abacus queues add ID --workflow build --host mbp --dry-run   # preview, changes nothing
abacus queues add ID --workflow build --host mbp             # asks, then applies
abacus queues stop ID --host mbp --reason "wrong branch"     # parks it as needs-human
abacus queues retry ID --host mbp                            # back to open, dispatched again
abacus factory                                   # the board
abacus factory --attention                       # only what needs you
abacus tui --tab factory                         # the same board; s stops, t retries, n adds
```

`add` queues a task that already exists in the other machine's tracker. It does not create one.

Each applied action writes two audit entries: one line pair in Abacus's `audit.jsonl` on your
machine ([Where Abacus writes](where-abacus-writes.md)) and one in the daemon's `actions.jsonl`
in its state directory. The receipt id is the same in both, and is the only field that joins them.

### The optional Rex tools

Each companion tool is a probe preset. Nothing runs until you add it:

```toml
# ~/.config/abacus/config.toml
[[probes]]
preset = "rex-fleet"           # fleet health --json

[[probes]]
preset = "rex-ledger"          # recent recorded commands

[[probes]]
preset = "rex-status"          # agent panes that need attention

[[probes]]
preset = "rex-worktree-ops"    # registered worktrees and their ports
```

`abacus probe test rex-fleet` runs one and validates its card. A tool or plugin that is not
installed is a probe error, not a failure of anything else. Details and requirements are in
[Host telemetry probes](rex-probes.md#rex-tool-presets). The presets are newer than Abacus 0.90.5.

## Symphony conformance

Lambe's extensions (named workflows, operator actions, multiplexed trackers, non-command trackers)
are refused when it runs as a strict Symphony implementation with `lambe run --symphony WORKFLOW.md`.
Under that flag `lambe act add|retry|stop` answers `unsupported: this tracker or daemon mode cannot
do that` (or the actions-off message above if the daemon has not set `stateapi.actions: true`), and
a config with named workflows is refused at startup. So everything on this page that
uses `abacus queues add|retry|stop` is a Lambe extension and is unavailable in strict Symphony mode.
Reading queues still works.

## What was verified

One run on 2026-12-30, between a Linux machine (control) and a Mac (daemon), reached over Rex.
Lambe 0.25.1 from its published release on both machines; Abacus 0.90.5 from its release build with
the built-in Lambe 0.25.2. That run predates Lambe 0.26.0's separate `stateapi.actions` opt-in, so
its config used only `stateapi.enable: true`.

| Checked | Result |
|---|---|
| Preview an add, then apply it; the task ran, passed its gate and closed | passed |
| Stop a running task with a reason; it showed under Needs You with that reason; retry closed it | passed |
| A failing agent review parked the task as needs-human (`review failed 1 consecutive cycles`); a passing one after retry closed it | passed, with a stub reviewer |
| Resending the same idempotency key replayed the same receipt and did nothing twice | passed |
| Audit entries on both machines, joined by receipt id, for all nine actions | passed |
| The Factory tab showed the other machine's lane and run; `s` and `t` stopped and retried | passed |
| No Rex sessions left behind after 24 reads and nine writes (21 before, 21 after) | passed |
| `act` verbs refused under `--symphony` | passed |
| Read-only run against a real GitHub Project with 854 items: 164 `gh` calls, none of them writes, the previewed issue unchanged afterwards | passed for add; see the gaps for the rest |

What that run did **not** establish:

- **The agent was a stub.** After three short runs with a real agent, the builder and the reviewer
  were scripts that call no model. The supervision, gates and parking are real; the quality of a real
  review is untested here.
- **One daemon, one other machine.** No run with several machines, several agents at once, or the
  SSH worker shape.
- **The Factory tab ran in a plain terminal**, not inside a Rex session, and the `n` (add) key was
  not pressed.
- **No action was ever applied to GitHub.** Only previews.
- **The four Rex tool presets were tested against sample output written from each tool's source**,
  not against an installed tool.
- **macOS builds of Abacus** were not exercised.

## Known gaps and rough edges

In this setup, found during that run:

- **Slow hosts hide real work.** A host that does not answer within 8 seconds over Rex becomes
  `host unreachable`, and `abacus factory --attention` then drops that host's needs-human items until
  the next good read. Writes time out at 30 seconds before applying anything; rerunning is safe.
- **Two names for one machine.** Write commands take the configured host name (`--host mbp`);
  `abacus factory --host` filters by the machine's own name (its hostname, as the daemon reports it).
- **An idle remote daemon reads as `degraded`** in `abacus queues` when your machine runs no daemon
  of its own, and the host appears only once it has a run or something needing attention.
- **GitHub Projects need matching status names.** Lambe's defaults are `Todo`, `In Progress`,
  `In Review`, `Needs Human`, `Done`. A board without a `Needs Human` option has nowhere to park a
  task; set `status_needs_human` (for example to `Blocked`) and the other `status_*` keys to your
  board's names. `lambe doctor` timed out reading an 854-item board that `lambe queue` read in about
  24 seconds. There is no read-only mode: the dry run above was enforced from outside, with a
  wrapper that refuses writes.
- **Stop from the Factory tab records no reason of yours** (`stopped by operator`), and the tab can
  show the old state for about 15 seconds after an action.
- **Abacus creates Rex panes but never closes them** (`abacus rex layout`). Lambe cleans up the
  sessions it opens for remote calls.

### Compared with OpenFactory and Omnigent Factory

Read from each project's own documentation and source in December 2026 (OpenFactory 1.24.0;
Omnigent 0.27.0, where Factory is a beta feature that is off by default). Neither was run for this
comparison, so their columns say what they document, not what was observed.

| | This factory | OpenFactory | Omnigent Factory |
|---|---|---|---|
| What it is | Separate CLIs: a supervisor daemon per machine and an operator view | A file-based standard for a repository's `factory/` pages, plus a Node CLI and terminal UI; your agent does the work | A server with web, mobile and Mac clients over many agents; Factory adds a ticket board, a Lead and roles |
| Task intake | Beads, a command, or one GitHub Project per tracker. No polling of Jira, Linear, Slack or PagerDuty | Typed tasks in the repository; no tracker sync documented | Its own board, plus automations that poll Jira, Linear, GitHub, PagerDuty and Slack |
| Other machines | Yes: daemons on other machines over SSH or Rex, and SSH worker hosts | Local worktrees only; no remote hosts documented | Registered hosts and cloud sandboxes (Modal, E2B, Kubernetes) |
| Sandboxing | None of its own; whatever the agent does | The agent's own sandbox | bwrap and seatbelt, plus the cloud sandboxes |
| Many agents at once | A concurrency limit per workflow and per worker host. No planner that splits one task into several | Several tasks visible at once; the limit is not enforced | A Lead delegates to parallel worktrees and helper roles |
| Review and gates | Shell, CI and agent-review gates that block completion | A second-agent review loop and a nine-row audit for CI | Reviewer roles and sign-offs; rules do not block stage moves |
| A person in the loop | Needs-human parking with a reason, stop and retry. No approval prompt before a merge | Stops for questions and before merge | Needs-human asks, and allow, deny or ask policies |
| Retries | An attempt cap, a watchdog for silent agents, and resume on another worker host | A step runs at most three times in a row without a person | Stall detection; automation start retries, off by default |
| Audit and cost | An action log on both sides and run history. Quota and spend only through probes you configure | Per-task logs, tokens and pace; deliberately no money | Ticket events, approximate daily spend, KPIs |
| Policy and accounts | None. Whoever can run the commands on a machine can do everything there | A Git push lock | Policies at three levels, spend caps, accounts and OIDC |
| Scheduling | None. The daemon works what the tracker has | None documented | Recurring automations |
| Interface | Terminal, and a Mac app that reads the same data | Terminal | Web, mobile and Mac |
| Setup | Two installs per machine and two short config files; workflows and gates are written by hand | Two commands, or one pasted prompt | One install; Factory also needs a flag, a project opt-in and a guided setup |

The short version: this factory is strongest at supervising runs on machines you already own
(gates that block, an attempt cap, parking with a reason, an audit trail on both sides) with no
server to host. It has no intake from chat or incident tools, no sandboxing, no policy or accounts,
no scheduler, no web interface, and nothing that plans or splits work. Those are not planned here
unless the [roadmap](ROADMAP.md) says so.
