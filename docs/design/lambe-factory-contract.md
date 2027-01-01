# Lambe → Factory contract

`adapters/lambe/module/factory_bridge.go` projects one Lambe supervisor `View`
(`Snapshot`, `Queue`, `History`, `Notes`, daemon tick heartbeats, runs,
attempts/steps, and `NeedsHuman` gates) into the Factory tab's model. It is
pure and deterministic: no I/O, no mutation of the input, every string passed
through `core.Sanitize`, and identical input always gives identical output.

## Entry points

- `FactoryInputFromView(v View, now time.Time) core.FactoryInput` — the
  `QueuesReportOf` report plus the maps `core.BuildFactorySnapshot` reads:
  `RunAge` (computed from `last_event_at`/`last_activity_at`, falling back to
  the daemon's `last_event_age`), `RunActor`, `AttentionSince` (from
  `NeedsHuman.Since`), and `QueueBlockers` (queue row → blocker ids).
- `BuildFactoryBridge(v View, now time.Time) FactoryBridgeResult` — the
  input above, the resulting `core.FactorySnapshot`, and the bridge-only
  views below. A zero `now` leaves ages to the daemon's own strings.

## Factory lanes and step progress

`FactoryStep` is one run's progress summary: issue, host, normalized state,
phase, workflow, attempt, stalled flag, and age. Steps are sorted by host,
then issue. The `core.FactorySnapshot` lanes group the same runs by host
(`Machine`, else `Origin.SSHHost`, else `local`).

## Needs-You anomalies

`FactoryAnomaly` carries `Kind`, stable `Code`, `Severity`, `Issue`, `Host`,
`Reason`, `Detail`, `Since`, `Duration`, and a remediation `Hint`. Sorted by
severity (critical > high > warn > info), then host, issue, code.

| Kind | Code | Severity | Trigger |
|---|---|---|---|
| `stale_heartbeat` | `daemon_tick_stale` | high | `tick_at` older than the heartbeat threshold |
| `stale_run` | `run_stalled` / `run_stale` | high / warn | `Stalled` flag, or a running/pending run silent past the stall threshold (from `last_event_at`/`last_activity_at`, else the daemon's `last_event_age` string) |
| `crash_loop` | `repeated_failures` | critical | ≥3 attempts on a stalled/failed live run, or ≥3 failed history runs for one issue (failure read from `state`/`outcome`, else the `phase` — `stopped: …`, `interrupted` — or a single history row with `attempt` ≥ 3) |
| `needs_human` | `human_gate` | high | one `NeedsHuman` gate |
| `failed_run` | `run_failed` | high | a run in `failed` state (not already a crash loop) |
| `blocked_queue` | `queue_blocked` | warn | a blocked queue row, detail naming its blockers |

## Thresholds

- Run staleness: `stall_after_seconds` when the daemon reports it, else
  5 minutes (`FactoryDefaultStallAfter`).
- Heartbeat staleness: `max(30m, 6 × stall threshold)`
  (`FactoryStaleHeartbeatFloor`), matching the `healthNotes` bound so a
  healthy slow cycle is not flagged. Unparseable timestamps never flag.
- Crash loop: 3 failures (`FactoryCrashLoopFailures`).

## Transitions

`FactoryTransition` records one lifecycle move, `From` → `To`:

`Backlog → Queued` (pending), `Queued → Running` (running),
`Running → Needs input` (stalled), `Running → Failed` (failed),
`Running → Succeeded` (settled), `Running → Canceled` (canceled),
`Running → Blocked` (deferred), and `Unknown → <state>` for states this
build does not know. Sorted by host, issue, then `To`.
