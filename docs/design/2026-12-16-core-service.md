---
title: Core service - what to build on top of `abacus serve`, measured
type: plan
date: 2026-12-16
status: proposed (slice 1 is in its own PR; the daemon needs an owner decision)
---

# Core service

Owner: "maybe frontend should not be polling a cli. make core service with all the chunk / lazy load / etc
engineers have solved for decades."

## Short answer

The core service exists: `abacus serve --stdio` (long-running, notifications, `limit`/`offset`, disk
snapshots, text loaded on demand). The Mac app does not poll a CLI. The engine checks a 150-byte Dolt
manifest every 5 s and runs `bd` only when it moved. What is slow is **starting `bd`**, about 0.45 s each
time however little it returns, and the places that still start it when they did not need to. Fix those.
Do not add a daemon or a database yet.

## What the clients use today

| Feature | Mac app | TUI (in-process, no serve) |
| --- | --- | --- |
| `limit` | 500 rows; "Show more" raises the limit and refetches from row 0 | no; draws only the rows on screen |
| `offset` | never sent | no |
| `tasks.since` (row deltas) | never called (no client calls it) | no (diffs its own snapshots) |
| `max_age_ms` | 10 s on a change of view | no |
| `cached` first paint from disk | yes, All workspaces only | reads the same disk copies |
| Lazy text | `tasks.show` on selection; engine memory holds no text for All workspaces | holds whole snapshots |
| Tree, board | sends `limit` for the tree; the engine ignores it, both are whole | draws the rows on screen |
| 30 s poll | only in the spawn fallback (an engine with no `serve`) | |

## Measured

100 synthetic trackers of 200 tasks (20,000; four 0.3 KB text fields), bd 1.3.4, Apple M2 Max under load
(average 20 to 60 unless said), `abacus serve --stdio`, origin/main at `2144075`.

| What | Time | Reply |
| --- | --- | --- |
| First read ever, `tasks.list` all, limit 500 | 26.4 s | 114 KB |
| New engine, `cached` first page (launch) | 0.12 s | 114 KB |
| Real read, nothing changed | 0.13 s | 114 KB |
| Tree / board, All workspaces | 0.12 / 0.08 s | 4.1 / 2.7 MB |
| `tasks.show`, one task | 0.47 s (0.57 to 1.8 s at load 170) | 1 KB |
| `search` | 0.45 s | 4 KB |
| `doctor`, first in an engine / again | 5.15 / 0.22 s | 3 KB |
| `bd export` / `bd list --all --brief` / `bd status`, one tracker | 0.44 / 0.44 / 0.15 s | 335 / 80 / 0.3 KB |

## What beads can give instead of a full export

Checked with `bd --help` and on a throwaway embedded tracker:

- `bd list --updated-after` exists, but `updated_at` **did not move** for a new comment, a dependency, a
  label or closing a blocker. A delta built on it silently misses changes, and it cannot report deletes.
- `bd diff FROM TO` printed "No changes" between two commits that differ by one label.
- `bd sql`: "not yet supported in embedded mode". `bd serve`: needs a Dolt SQL server.
  `bd list --offset`: proxied-server mode only.
- `bd list --brief` is no faster than `export` (the cost is the process and opening the store).

So for embedded trackers there is no safe delta. The fingerprint is already the delta, per tracker: an
unchanged tracker is not read; a changed one is exported whole (0.57 s,
[client cache note](2026-12-09-client-cache.md)). Server-mode trackers have no fingerprint and are read
every time; `bd sql` or `bd serve` might help them (not tested).

## Items

| Item | Cost today | Expected gain | Risk | Effort | Verdict |
| --- | --- | --- | --- | --- | --- |
| 1. Detail and graph (All workspaces) from the disk copy when the fingerprint matches | 0.47 to 1.8 s per click | to a few ms | low: read only, same rule the list uses | hours | **done, slice 1** |
| 2. The same for the single-tracker scope | 0.45 s per detail and fresh list | to a few ms | medium: write guards read through the same call and must stay fresh | 1 day | next |
| 3. `doctor` counts from the disk copy | 5.15 s, 100 `bd status` per engine start | about 1 s or less (estimate) | low; doctor no longer proves `bd` can open an unchanged tracker | hours | next |
| 4. Window the tree and board (additive `limit`) | 4.1 / 2.7 MB per refresh | smaller replies and Swift decode (about 10 ms per 1,000 rows) | medium: tree roots and board columns need their own counts | 2 days | when `--perf-bench` shows it |
| 5. Delete the Mac spawn fallback and its 30 s poll | a second code path | deletes code; no speed | check first that no shipped engine lacks `serve` | 1 day | yes |
| 6. Per-host daemon | one engine per client (peak heap 220 to 245 MB cold, [scale](../scale.md)) | memory and one watcher; about no latency | high | 1 to 2 weeks | **owner decision** |

Order: 1, 2, 3, 5, then 4 on evidence.

## The daemon, if wanted

Today each client keeps a child. They already share the disk snapshots, and a warm engine answers
`initialize` in 0.01 s, so a daemon buys memory and a single watcher, not speed. The TUI is not a serve
client at all, so it gains nothing without being rewritten as one.

If built:

- **Transport.** A unix socket in a 0700 folder under the state folder, mode 0600, the peer's uid checked
  on accept. No TCP, no flag for one. Path under 104 bytes. Same JSON-RPC lines as stdio.
- **Lifecycle.** The first client starts it under a lock file; it exits after 10 minutes with no client.
  No launchd or systemd unit. A crash is a reconnect; `--stdio` stays.
- **Version skew.** The socket name carries the build, so an updated app starts its own daemon and the old
  one idles out. No negotiation.
- **The hard part.** An engine today takes its folder, tracker, environment (`BEADS_ACTOR`, `PATH`,
  `ABACUS_*`) and audit identity from whoever started it. A shared one needs all of that per connection,
  or a write can run under another client's actor. That, not the socket, is the work.

**Question for the owner:** is one shared engine wanted for its own sake (memory, one watcher), knowing it
will not make anything visibly faster? Without a yes, we do not build it.

## Do not build

- **A SQLite task store.** Launch already comes from disk in 0.12 s. A database adds a schema, migrations
  and a second copy of the task text. Revisit if search (decoding every snapshot, 0.45 s) becomes a
  complaint, or one tracker's snapshot passes the 32 MiB that is kept.
- **Cursor pagination.** The order is deterministic and the app refetches from row 0, so a write between
  pages cannot skip or repeat a row. `limit`/`offset` is enough.
- **A Swift client cache or optimistic writes.** Decided in the [client cache note](2026-12-09-client-cache.md).
- **A delta from `updated_at` or `bd diff`.** Wrong results, above.
- **More `tasks.since`.** No client calls it. It is in the version 1 contract, so it stays until a version
  bump; do not extend it until a client needs it.
