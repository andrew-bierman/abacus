# Factory/supervisor contract: `factory.v1`

One out-of-process program per supervisor (lambe, gc, omnigent, or any third party) behind
the same verbs. Abacus core never imports an adapter; it runs the configured command and
reads JSON. This is PR 1 of the lean-core split: additive only, no existing lambe behaviour
changes, nothing is removed.

## Transport

One subprocess per call, JSON on stdout, diagnostics on stderr, exit 0 even for structured
errors (1 = a check or command found a problem, 2 = usage error). An HTTP door is optional
and out of scope for this PR.

Configure one adapter with the `factory_adapter` setting (a JSON list of words, global
only) or `ABACUS_FACTORY_ADAPTER`:

```sh
abacus config set factory_adapter '["lambe"]'
# or
ABACUS_FACTORY_ADAPTER='["/path/to/factory-adapter.sh"]' abacus factory --json
```

`abacus factory` merges the adapter's `lanes` and `attention` into the snapshot it already
builds. A missing verb is hidden, never an error: if `version --json` does not claim a
capability, the caller does not call it.

The lambe adapter ships in the abacus binary as `abacus adapter lambe` (source in
`adapters/lambe/`), so existing users need no config change: when `lambe` is on PATH and
no adapter is configured, `abacus factory` and the TUI run it. It reads lambe's state
API when a descriptor is live, else the `lambe` CLI (`status`, `queue`, `history`,
`doctor`, `act`). The write path still goes through the in-process lambe module, so
`act` safety is unchanged.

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
