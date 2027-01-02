# Factory/supervisor contract: `factory.v1`

One out-of-process program per supervisor (lambe, gc, omnigent, or any third party) behind
the same verbs. Abacus core never imports an adapter; it runs the configured command and
reads JSON. This is PR 1 of the lean-core split: additive only, no existing lambe behaviour
changes, nothing is removed.

## Transport

One subprocess per call, JSON on stdout, diagnostics on stderr. Exit 1 = a check, read or command
found a problem, 2 = usage error.

A read that fails answers `{schema_version: 1, error: {code, message}}` with exit 1, never an empty
list: "could not look" and "nothing running" must not look the same. `abacus factory` shows it as the
first attention item (`kind: source-error`), and `abacus doctor` fails. An HTTP door is optional
and out of scope for this PR.

Configure one adapter with the `factory_adapter` setting (a JSON list of words, global
only) or `ABACUS_FACTORY_ADAPTER`:

```sh
abacus config set factory_adapter '["lambe"]'
# or
ABACUS_FACTORY_ADAPTER='["/path/to/factory-adapter.sh"]' abacus factory --json
```

With nothing configured, `abacus factory` and its tab read every supported supervisor that is
installed: lambe, and Omnigent when it has a server. A configured adapter is shown as well. One that
answers `queue` and `history` feeds Queues and takes the writes (lambe is then shown beside it);
for any other, its `lanes` and `attention` are merged into the snapshot. An item two adapters
report (same host, kind and id) is listed once. A missing verb is hidden, never an error: if `version --json` does not claim a
capability, the caller does not call it.

The lambe adapter ships in the abacus binary as `abacus adapter lambe` (source in
`adapters/lambe/`), so existing users need no config change: when `lambe` is on PATH and
no adapter is configured, `abacus factory` and the TUI run it. It reads lambe's state
API when a descriptor is live, else the `lambe` CLI (`status`, `queue`, `history`,
`doctor`, `act`). The write path still goes through the in-process lambe module, so
`act` safety is unchanged.

The gc adapter ships the same way as `abacus adapter gc` (source in `adapters/gc/`),
but it is **config-only**: nothing resolves it by default, so point `factory_adapter`
at it (`["<abacus>", "adapter", "gc"]`, or `ABACUS_FACTORY_ADAPTER`). It is
read-only: `version` claims `lanes`, `attention`, `runs` and `read_only`, and
`actions` stays false. Lambe stays in place beside it.

The omnigent adapter ships the same way as `abacus adapter omnigent` (source in
`adapters/omnigent/`), read-only on the same terms. It needs no setting: when `omnigent`
is installed and has a server, `abacus factory` and the TUI read it beside lambe. It never
starts a server. The server is the first of `--server-url`, `OMNIGENT_SERVER_URL`, `server:` in
`~/.omnigent/config.yaml`, and the one this machine's newest host daemon is registered with
(`~/.omnigent/daemons/`). It reads that server's HTTP API, so sessions on every machine are
listed. If the server refuses (401 or 403), it asks `omnigent host status --sessions --json`,
which holds Omnigent's own sign-in and lists this machine's sessions, but only for that same
server.

The host name `local` is the machine abacus runs on. An adapter that knows an item is from this
machine answers `local`, whatever name that machine has in its own tool, so one machine is one lane.
The omnigent adapter compares host ids with `~/.omnigent/daemons/`; lambe's daemons say their name.

## Verbs

| Verb | Returns |
|---|---|
| `version --json` | `{version, api_version: 1, capabilities: {...}}` |
| `doctor -json` | `[{name, status, detail, fix?}]`, exit 1 iff any `fail` |
| `lanes --json` | `{schema_version: 1, lanes: [FactoryHostLane], collected_at?}` — the `factory.json` lane shape |
| `attention --json` | `{schema_version: 1, attention: [FactoryAttentionItem]}` — the `factory.json` attention shape |
| `runs --json` | `{schema_version: 1, runs: [FactoryRun]}` — lambe's `Run` fields, `issue` renamed to `id` |
| `queue --json` | `{schema_version: 1, queue: [{id, title?, blocked, blockers: [{id, title?}]}]}` — queued work with blockers |
| `history --json` | `{schema_version: 1, history: [{id, title?, state?, phase?, outcome?, attempt?, updated_at?}]}` — finished runs |
| `act <add\|retry\|stop> ID --json` | `abacus.action.v1` document (see below) |

Schemas live in `docs/schema/v1/factory-{version,doctor,lanes,attention,runs,queue,history}.json`,
generated from the Go types in `internal/core/factorycontract.go`. `doctor` reuses the
existing `Check` shape (`ok`/`warn`/`fail`/`skip`); `lanes`/`attention` reuse the existing
`factory.json` shapes; `act` reuses `abacus.action.v1` verbatim.

## Capabilities

All booleans, omitted = false, except `read_only` which defaults to true:

`lanes`, `attention`, `runs`, `queue`, `history`, `actions`, `preview`, `idempotency`, `expect_state`,
`reason`, `workflow`, `remote`, `quota`, `spend`.

Partial implementations work: abacus hides verbs it lacks, never errors. `api_version`
is an integer, bumped only on breaking change; within v1 only new optional keys, new verbs,
new capability flags and new open-set string values are added. Unknown keys and values are
ignored.

## `act` safety (unchanged from lambe)

- Preview by default: `act` without `--apply` returns the plan with `dry_run: true` and
  writes nothing; no idempotency key is needed.
- `--apply` requires `--idempotency-key K`. Resending the same key replays the same
  receipt and writes nothing twice.
- `--expect-state S` refuses (`refused` / `state_changed`) if the task has moved.
- `--reason` is for `stop` only, `--workflow` for `add` only.
- Audit before and after, single-use plan, fail closed (the write gate in
  `internal/core/action.go`).
- On timeout or cancel the outcome is `unknown`: refresh before retrying, never assume
  not-applied. The client reports this as an `ActionError` with `outcome: "unknown"`.

## Conformance

Any third-party adapter runs:

```sh
scripts/factory-conformance.sh /path/to/adapter
```

It checks `version`, `doctor`, the claimed read verbs, and `act` preview + apply +
same-key replay. Verbs a capability does not claim are skipped, not failed.

## Example

`examples/factory-adapter.sh` is a tiny adapter with no lambe and no gc: one lane, one run,
one attention item, preview-only `act`. Point `factory_adapter` at it and it shows up in
`abacus factory` by config only.

## What gc's real output expresses — and what it does not

Derived from gastownhall/gascity source (shallow clone, read-only; **unverified
against a live gc** — the owner shut the gc/dolt services down, so the fixtures
in `adapters/gc/adapter/testdata/` record the documented shapes and the adapter
is proven against a fake `gc` plus a stub HTTP API, not a running supervisor):

- `gc version --json` → `{schema_version: "1", version, commit, date, long}`
  (`cmd/gc/cmd_version.go`): `schema_version` is a string, so the adapter maps
  `version` only and reports `api_version: 1` itself.
- `gc doctor --json` → an object `{passed, warned, failed, blocking_failed,
  fixed, results: [{name, status, severity, message, fix_hint, details}]}` —
  not the contract's bare array (`cmd/gc/cmd_doctor.go`). A blocking failure
  wraps the same object in an envelope with `ok`/`error`. The adapter translates:
  `ok`→`ok`, `warning`→`warn`, `error`→`fail`; `message` (+ `details`) becomes
  `detail`, `fix_hint` becomes `fix`; exit 1 iff any check is `error`.
- Runs live only on the supervisor HTTP API: `GET /v0/cities` →
  `{items: [{name, path, running, status, error}], total}`
  (`internal/api/supervisor.go`, `huma_handlers_supervisor.go`) and
  `GET /v0/city/{city}/runs` → `{runs: [{run_id, formula, title, status, target,
  started_at, updated_at, last_error}], status_counts}`
  (`internal/api/huma_types_runs.go`). There is no `gc runs` CLI verb. The
  adapter reads them when `GC_API_URL` (or `--api-url`) names the supervisor;
  the supervisor's default port is 8372 (`internal/supervisor/config.go`
  `PortOrDefault`), not a fixed 42892 — that number is a local config fact.
  Without an API URL, `runs` is empty and `lanes` falls back to
  `gc agent list --json` (`cmd/gc/cmd_agent.go`: `{schema_version, city_name,
  agents: [{name, qualified_name, suspended, …}]}`).
- gc has **no needs-attention concept** (no `needs_attention` in `cmd/gc` or
  `internal/api`). Attention is derived: `failed`/`waiting` runs from the API,
  plus blocked work from `gc ready --json` (a bare array in bd's row shape,
  `internal/readywork/row.go`).
- `act` does not fit gc: `gc sling` has no idempotency key, `--expect-state`
  or retry/stop verb, and per-run stop is HTTP-only
  (`POST /v0/city/{city}/runs/{run_id}/cancel`, 202). So `actions` stays false
  and `act` is a usage error (exit 2) until a second implementation proves a
  generic write shape. `queue` and `history` are likewise unclaimed: `gc ready`
  is claimable work, not the contract's blocked-queue shape, and there is no
  finished-runs verb.

## What omnigent's real output expresses — and what it does not

Derived from omnigent-ai/omnigent source and checked read-only against a live 0.27.0 server.
The fixtures in `adapters/omnigent/adapter/testdata/` are invented:

- The stable read surface is the server's session list, not a CLI verb:
  `GET /v1/sessions` (`SessionListItem` in `omnigent/server/schemas.py`), read with
  `include_archived=true` as `omnigent host status` does, so the counts agree per machine.
  `GET /v1/hosts` names the machines. A session's page is `<server>/c/<id>`.
- `omnigent --version` prints `omnigent 0.27.0 (built …)` — no `--json` and
  no `api_version`; the adapter parses the dotted version and reports
  `api_version: 1` itself. `GET /v1/info` (unauthed,
  `omnigent/server/app.py`) carries `server_version` and
  `factory_available`; the adapter probes it only when a server URL is set.
- `omnigent diagnose --json` (`omnigent/diagnostics.py` `collect_snapshot`)
  is the read-only doctor source: `cli_version`, `server_version`,
  `server_url`, `auth_source`, `os`, `python`. `omnigent doctor --json`
  requires `--migrate-ledger` and writes the install ledger, so it is not a
  read-only check and the adapter does not call it.
- Attention is derived. What asks for a person, and for how long:

  | Session | Asks | Until |
  |---|---|---|
  | has a prompt waiting (`pending_elicitations_count`, or `blocked_on`: parked in its terminal) | `needs-input` | it is answered |
  | `failed` | `failed` | 24 hours after its last activity |
  | `idle`, marked unread by the user | `needs-input` | it is read |
  | `idle`, or `waiting` (the turn ended, background work remains) | no | |
  | archived | no | |

  Every session stays in its machine's lane with its real state; one that no longer asks is
  muted and not counted as blocked. Archived ones are listed last. `viewer_last_seen` is not used
  for "finished, not looked at": the server forgets it on restart.
- `act` does not fit omnigent: `omnigent host stop-session` stops sessions
  but has no idempotency key, `--expect-state` or preview, and `run` starts
  a session rather than retrying one. So `actions` stays false and `act`
  is a usage error (exit 2). `queue` and `history` are likewise unclaimed:
  sessions are not queued work, and there is no finished-sessions verb.

## What lambe's real output expresses — and what it does not

Verified read-only against installed lambe v0.25.1 (`version --json`, `help act`,
`status --json`, `global --json`, `queue --json`, `runs list --json`, `doctor -json`):

- `version --json` → `{version, commit, date, api_version: 1}`. Expressible, but it has
  **no `capabilities` block** — abacus must probe `help act` (as today) or default to
  `lanes, attention, runs, actions, preview, idempotency, expect_state, reason, workflow`
  and let a later PR add the block.
- `status --json` → `{schema_version, daemon, runs[], needs_human[], gate_rejections[], codex_totals, runs_as_of, needs_human_as_of, tick_at, stall_after_seconds}`. `runs[]` maps 1:1 to `FactoryRun` (`issue` → `id`); `needs_human[]`
  maps to attention items. `daemon` (pid, identity, machine, version, config_path, actor),
  `gate_rejections`, `codex_totals` and `stall_after_seconds` have **no home in this contract yet** — they stay lambe-only
  until a second adapter proves them.
- `global --json` → a bare array of queue documents (`{schema_version, daemon, as_of,
  rows[]}`), one per instance/host. The contract's `lanes`/`attention` are the merged
  view; per-instance `config_path`/`project_dir` and the unavailable-host row shape are
  **not expressible** yet.
- `queue --json` → `{schema_version, daemon, as_of, rows[]}` with `blocked`/`blockers`.
  Blockers feed attention derivation; the contract's `queue` verb carries them.
- `runs list --json` → `{runs: []}` (empty here; shape unverified against a live daemon).
  `runs status|output|cancel` have **no contract verb** yet.
- `history` comes from the state API (`GET /api/v1/history`) when a descriptor is
  live, else from `lambe history --json`; an adapter with neither reports an empty
  history, not an error.
- `quota`/`spend` have no CLI verb either: they come from `GET /api/v1/quota` and are
  reported as lane summaries by the in-process read until an adapter reads the state API.
  The `quota` and `spend` capabilities stay unclaimed by the lambe adapter.
- `act` → `abacus.action.v1` exactly, including `daemon_unavailable` with `not_applied`
  when no daemon runs, so `scripts/factory-conformance.sh` act checks need a live
  daemon (or a fake `lambe` answering `act`) to pass; the read verbs pass either way. `--via`, `--timeout`, `--state-dir`, `--config` are lambe flags
  with no contract home yet; `--via` is the only one worth carrying (audit label).
- `doctor -json` → bare array of `{name, status, detail, fix?}`. Expressible as-is.
- `status --json` run fields `last_event_age: "n/a"`, `phase`, `workflow`, `machine` are
  present but often empty; the contract keeps them optional strings, as today.

Nothing above blocks PR 1: the contract expresses every verb it claims, and the gaps are
listed here rather than hidden.
