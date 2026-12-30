# Serve protocol (`abacus serve --stdio`)

A long-lived JSON-RPC 2.0 server for a native client (the planned SwiftUI app, a script, a test
harness). It speaks only on stdin and stdout, one JSON message per line, and listens on no network
port. It returns the same typed reports the commands print with `--json` (it calls the same core
code, not the commands) and it writes only through the same gate as every other front end: plan,
confirm, single-use apply, fail-closed audit, exact argv allowlists, "result unknown" for a timeout or
cancel. This document is the protocol; `docs/tool-contract.md` has the report and error contracts it
reuses, and `docs/schema/v1` the JSON Schemas of the typed results.

Protocol version: **1** (`core.ServeProtocolVersion`). A new method, field or notification is
additive; a breaking change raises the number, and `initialize` is the one place a mismatch is decided.

## Running it

```
abacus serve --stdio [--demo] [--tracker DIR] [--all] [--lambe-config FILE]
```

- `--stdio` is required: it is the only transport. There is no flag for a port or a socket.
- It runs only when stdin is a pipe or a socket (what a parent process gives a child). A terminal, a
  regular file and `/dev/null` are refused with exit 2 and nothing on stdout.
- It drops `DYLD_*`, `LD_*`, `BASH_ENV` and `ENV` from its own environment, and core scrubs each tool's
  environment again when it starts one (as every command does). The client sets the tracker with
  `ABACUS_BD_DIR` in the child's environment, as for any command.
- It ignores SIGPIPE: a client that closes its end of stdout is a write error that ends the server
  (exit 1), never a signal that kills it mid-response. SIGINT, SIGTERM, SIGHUP and end of input end it
  cleanly (exit 0), after the shutdown rules below.
- stdout carries only protocol lines. stderr gets the first-run "preparing" notice and, when something
  goes wrong, one plain line (a handler failed, the client stopped reading). It never carries a request, a
  parameter or a result: task text, tokens and argv values are not logged.
- `--demo` (or `ABACUS_DEMO=1`) serves invented fixture data: every result carries `"demo": true`. Every
  `plan.*` works against the demo data (so a client can show and screenshot its confirm sheets) and returns a
  plan flagged `"demo": true` whose `plan_digest` is the demo digest: the one `--demo --dry-run` prints, never
  equal to a real plan's. `apply` is always refused (`refused`, "demo data cannot be changed", nothing written,
  nothing audited). That includes the setup steps and the settings, so a client can show those sheets with no
  tracker: `setup.state` lists the steps of a first run (the workspace and the actor name `needed`, queues
  `blocked` until the workspace exists; the same report `setup --demo --json` prints, with its demo digest),
  `config.show` answers an empty settings object with a demo path marker (the real settings file is never read or
  named), `plan.setup` plans a `needed` one (invented lines and display argv; `queues` and `repair` are `refused` as a
  step that is not offered is), and `plan.config.set` validates the value as `config set` does, against an
  empty settings file (the real file is never read, written or audited). A held demo plan can be cancelled like any other. `--tracker DIR` selects the tracker as on the other commands (not with demo). `version --json`
  reports `contract.serve: true` and the `serve` capability.

## Framing and limits

One message per line, UTF-8, compact JSON, `\n` terminated. A client sends requests and notifications;
the server sends responses and notifications. A blank line is ignored; an unterminated last line is not a
request. The server never writes a pretty-printed or multi-line message.

| Limit | Value | Over it |
|---|---|---|
| Request line | 1 MiB | the line is read to its end and thrown away (never buffered past the limit), error -32600 `usage` with id `null`; the server keeps serving |
| Nesting | 32 levels | -32600 `usage` |
| Result | 16 MiB | the request fails with `failed` and says to narrow it (a query, a smaller limit) |
| Requests in flight | 8 | the next ones wait for a slot, strictly in arrival order (a first-in, first-out queue), up to the queue bound (next row); a deadline or a cancel reaches a waiting request |
| Requests queued | 32 | past in-flight plus queued, the request is refused at once with `busy` and `retry_after_ms` (nothing ran) |
| Plans held | 64 | the oldest is pushed out; applying it gives `changed` |
| Plans remembered | 16384 applied ids, 1024 others (expired, cancelled, refused) | past the bound an old id is `not_found` instead of `already_applied` or `changed` |
| Plan age | 10 minutes | applying it gives `expired`, with `expires_at` |
| Deadline | 30 s default, 10 min most | see "Deadlines" |

All of them are announced in `initialize`'s `capabilities.limits`.

A message must be valid UTF-8 JSON. Refused with `id: null` (the id cannot be trusted): invalid JSON
(-32700), a batch (a JSON array; -32600, "one request per line"), a non-object, too deep a nesting, an
unknown top-level member (only `jsonrpc`, `id`, `method`, `params` and `deadline_ms` exist). An `id` is a
string of at most 128 bytes or an integer of at most 2^53; `null`, fractions and objects are refused. `params`,
when present, is an object, and an unknown field in it is an error (`usage`), never ignored. A request
whose id is already in flight is refused (the original keeps running).

## Errors

A failed request is a JSON-RPC error: `error: {code, message, data}`.

- `error.code` is a JSON-RPC number, for generic clients: -32700 parse, -32600 invalid request,
  -32601 unknown method, -32602 invalid params, -32603 internal error, -32002 not initialized, -32800
  request cancelled, -32000 everything else. Branch on `data.code`, not on this.
- `error.message` is plain, sanitized text for a person.
- `error.data` is the error object every failing command prints (`{code, message, retryable?,
  unknown_outcome?}`, the closed set of `docs/tool-contract.md` "Errors: stable codes": `usage`,
  `not_connected`, `needs_setup`, `not_found`, `refused`, `changed`, `already_applied`,
  `unknown_outcome`, `applied_mismatch`, `audit_failed`, `timeout`, `unsupported`, `expired`, `busy`, `failed`),
  plus, for a write, `plan_id`, `plan_digest` and `outcome` (below), `expires_at` for `expired` and
  `retry_after_ms` for `busy`. Schema: `serve-error.json` (`schema_version` is
  not repeated there). A code a client does not know means `failed`.

| Situation | `data.code` |
|---|---|
| bad params, unknown method, bad query, malformed or oversized input | `usage` |
| a read cancelled by the client, over its deadline, or cut by shutdown | `timeout` (retryable) |
| a domain the call needs is not connected | `not_connected` (the message says how to connect) |
| the task, message or plan id does not exist | `not_found` |
| the plan no longer fits (task moved, pushed out by newer plans, digest differs) | `changed` (retryable: plan again) |
| the plan outlived its time to live (`limits.plan_ttl_seconds`) | `expired` (retryable: plan again; `data.expires_at` says when) |
| the plan was already used | `already_applied` |
| a write may or may not have happened | `unknown_outcome` (`unknown_outcome: true`, never retryable) |
| the write landed but is not what was asked | `applied_mismatch` |
| the audit log could not be written, so the write was blocked | `audit_failed` |
| a repeat board post, a request before `initialize`, a demo write, a setup step that is not offered | `refused` |
| in flight and queue are both full | `busy` (retryable after `data.retry_after_ms`; nothing ran) |

A domain that is not connected is not an error for the read that reports it (`board`, `leases`,
`queues`, `tasks.summary`, `agents`, `status`): the report says `state: "not-connected"` with
`reason` and `how_to_connect`, as the command does. It is an error (`not_connected`) for a method that
needs it to answer (`tasks.list`, `tasks.show`, a plan).

## Handshake and lifecycle

`initialize` must come first; every other request before it fails with -32002 `refused`, and
`shutdown` is always answered. It is handled in order with the lines around it.

A client that names itself `Abacus` (the Mac app) with its `version` gets one more check in `doctor`:
`app and engine` under the `installs` module, `ok` when the versions match and `warn` with a `fix` (quit
Abacus and open it again, or update it) when they differ. A development build (`dev`) and other clients get none.

```
-> {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol_version":1,"client":{"name":"MyApp","version":"1.0"}}}
<- {"jsonrpc":"2.0","id":1,"result":{"abacus_version":"0.5.0","capabilities":{"limits":{...},"methods":[...],"notifications":["tasks.changed","workspace.changed","engine.degraded"],"topics":["tasks","workspace"]},"protocol_version":1,"schema_version":1}}
```

`client.name` is optional and also marks the audit: `Abacus` (the Mac app) makes its writes `via: "mac"`, any other name or none `via: "serve"`.

`protocol_version` is required and must be 1 (else `unsupported`, and the gate stays shut). The result
(`serve-initialize.json`) carries `schema_version` (the report contract this server prints),
`abacus_version`, `capabilities` (every method name, the notifications, the subscribable topics and the
limits, among them `max_in_flight`, `max_queued`, `plan_ttl_seconds` and `max_request_bytes`, the longest
request line) and `contract`: the same section `version --json` prints (`schema_version`, `error_codes`,
`plan_digest`, `serve`, `capabilities`), so a client feature-detects from the handshake with no second process.
A client treats a method missing from `methods` as unavailable.

`shutdown` (no params): the server stops accepting requests (new ones get `refused`), cancels reads in
flight and every request still waiting for a slot (a waiting `apply` is cancelled with its plan unclaimed),
refuses an `apply` that holds a slot but has not started writing (`refused`, plan unclaimed), lets a write in flight finish for up to 5 seconds (past that it is cancelled, and a cancelled
write is `unknown_outcome`), answers every request in flight, then answers `shutdown` with `{}` plus
`schema_version`, stops its watchers and exits 0. End of input does the same without the answer.

## Request ids, cancellation, deadlines, concurrency

- Responses carry the request's id and may arrive in any order. At most one request per id is in
  flight; ids compare in canonical form (`"a"` and `"\u0061"`, `0` and `-0`, are one id).
- **Cancel** with a notification (no id, no answer): `{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":7}}`.
  The cancelled request is answered with error -32800 and `data.code` `timeout` if it was a read or had
  not been claimed yet. A cancel that arrives after an `apply` has started the write cannot un-write it:
  the answer is `unknown_outcome`. An id nobody is serving is ignored.
- **Deadlines**: a request may carry `"deadline_ms": N` (1 to 600000, a top-level member). Without it
  a read or a plan has 30 seconds and an `apply` has the batch time (5 minutes) plus 30 seconds. A read
  that runs out of time is `timeout`; a write that does is `unknown_outcome`. A read or a plan whose
  request ended (deadline, cancel or shutdown) before it answered is always `timeout`, never a
  `not_connected` or a result made from tools that were still being checked.
- **Concurrency**: requests run concurrently up to the in-flight limit, with two rules the TUI also
  follows: one read per domain at a time (a second `tasks.*` read waits for the first, under its own
  deadline), and one write at a time (applies are serialized; a second waits, and a cancel while it
  waits leaves its plan untouched).
- A panic in a handler is answered with -32603 `failed` ("internal error"), logged without its value
  (it could hold task text), and the server keeps running.

## Methods: reads

Parameters are the command's flags as named fields (snake_case, all optional unless noted). Every
result is the typed report the command prints with `--json`, on one line, with `schema_version`; the
tests compare the bytes with the command's output. The schema is the same file the command's `--json`
is described by.

| Method | Params | Result (schema) | Command |
|---|---|---|---|
| `version` | none | `report` | `version --json` |
| `doctor` | none | `report` | `doctor --json` |
| `status` | none | `report` | `status --json` |
| `board` | none | `board` | `board --json` |
| `leases` | none | `leases` | `leases --json` |
| `queues` | none | `queues` | `queues --json` |
| `agents` | `harness`, `state`, `repo`, `query` | `agents` | `agents --json` |
| `tasks.summary` | none | `tasks` | `tasks --json` |
| `tasks.list` | `query`, `sort`, `reverse`, `preset`, `scope`, `limit`, `offset`, `max_age_ms`, `cached` | `tasks-list` | `tasks list --json` |
| `tasks.tree` | `query`, `sort`, `reverse`, `preset`, `scope`, `max_age_ms`, `cached` | `tasks-tree` | `tasks list --tree --json` |
| `tasks.board` | `query`, `group`, `closed`, `scope`, `max_age_ms`, `cached` | `tasks-board` | `tasks board --json` |
| `tasks.show` | `id` (required; `PROJECT:id` reads that project) | `tasks-show` | `tasks show ID --json` |
| `tasks.since` | `fingerprint` (optional) | `serve-tasks-since` | none (see below) |
| `tasks.graph` | `id` or `whole`, `depth` (1 to 6, default 2) | `tasks-graph` | `tasks graph --json` |
| `tasks.history` | `id` (required), `limit` | `tasks-history` | `tasks history ID --json` |
| `search` | `query` (required), `domains`, `limit` | `search` | `search QUERY --json` |
| `workspace` | none | `workspace` | `status --json`, `domains.workspace` (an empty report when there is none) |
| `workspaces` | `suggest` (optional: with no roots set, look in the usual project folders; reads only, saves nothing) | `workspaces` | `workspaces --json` (every workspace under the roots, with counts) |
| `setup.state` | none | `setup` (steps and `plan_digest`; nothing is applied) | `setup --json` |
| `config.show` | none | `config-show` | `config show --json` (the settings in force: the global file with the project file at the engine's working folder over it; `sources`, `project_path` and `notes` say how) |

`agents` reads the processes, the session files and git, which takes a second or more on a machine with many agents. The
watcher and every request share that scan: a request that arrives while one runs waits for it, and one that arrives within
2 seconds of the last scan gets its answer (the filters are applied to it). `search` shares it too. Requests are not served one scan each.

`scope` on `tasks.list`, `tasks.tree` and `tasks.board` is `"this"` (default, the one tracker) or `"all"`: every
workspace under the roots (the `roots` setting or `ABACUS_ROOTS`), merged, with ids written `workspace:id` and a
`workspace` field on each row or card. Any other value is a usage error. The global read only reads;
`tasks.since` and the writes stay on the one tracker.

`max_age_ms` (0 to 60000, default 0) on those three says how old a read of the tracker the answer may rest on,
counted from when that read began. The engine keeps the last whole read of each scope; a request that accepts its age is answered from it, so a change
of view (a filter, a sort, a tab) does not read every workspace again. 0 reads fresh: the answer rests on a read
that began after the request arrived, which requests waiting together share, or on a kept read when the tracker proved
after the request arrived that nothing was written since (a Beads tracker with an embedded store can, from its store's
manifest; `read_at` is then still when it was read). `tasks.show`, `tasks.graph`, `tasks.since` and `search` reuse a read only under
that proof. A write drops what is kept, the tasks
watcher renews it, and nothing is kept longer than 60 seconds after it was read or last proved. `limit` and `offset` on `tasks.list` window the rows (`limit` 0 is every row from
`offset`): the report then carries `offset` and `limit`, and `matched` and `total` still count the whole list. The
order is the engine's and does not vary between calls, so consecutive windows tile the list. Both are additive; a
negative value is a usage error.

`cached: true` (optional, with `scope: "all"`) is a first-paint hint: the answer is built from what the server
last read of each workspace (in memory, then the files of an earlier run), with no tracker run, so it comes back
in milliseconds and can be out of date. It does not wait for a task read in flight. A client shows it and sends the same request without `cached` for the
real read. While that read is still running, a cached `tasks.list` also carries `progress: {done, total}`: how many of
the projects found are done (read, reused or given up on), so the client can say "reading 37 of 94 projects" beside the
rows read so far; it is absent when no read is running. Where nothing has been kept yet (a first run, demo data) the
answer is `not_found`, and the client just sends the ordinary read. The global
read also remembers, for 30 seconds, a workspace that failed to read (until its change fingerprint moves), and
reuses the scan for project folders for the same time, so a refresh with many broken or unchanged workspaces
costs about one pass over the healthy ones.

`tasks.since {fingerprint?}` is the incremental refetch: it returns the task rows that changed since a state
this server handed out, instead of the whole list. The answer is `{kind, fingerprint, rows, removed, total}`:

- `kind: "delta"`: `rows` are the tasks that are new or differ (the same row `tasks.list` shows, sorted by id) and
  `removed` the ids that are gone. A row counts as changed when the stored task changed *or* its derived state
  did (closing a blocker frees the task it held, and changes its epic's done count, though neither was edited);
  the age is the clock's, not the task's, and is not a change.
- `kind: "full"`: the `fingerprint` named is empty, unknown (another server, a restart, a typo) or forgotten, or
  the tracker holds more than 50,000 tasks (the size is only known once it is read), the fingerprint came from another tracker (the state is tied to the
  tracker's project directory, and so is the token), or the snapshot holds a task id twice (a by-id comparison
  would hide a change). Replace the client's entire task set with `rows`, which contains all tasks sorted by id.
  `removed` is empty. The rows and fingerprint come from the same snapshot, so initialization requires one call.
- When the tracker has its own cheap change check and it has not moved since the state was read, the answer is
  an empty `delta` without reading the tracker at all (`read_at` is then when that state was read). Otherwise
  each call reads the tracker whole, under the request's deadline, as `tasks.list` does.
- `fingerprint` is the opaque token of the state this answer describes: send it back next time (compare it,
  never parse it). The first call (no fingerprint) is how a client gets its baseline. It is **not** the
  `fingerprint` of a `tasks.changed` notice (that one is the tracker's own cheap check); a notice says "refetch",
  and `tasks.since` with the last token is the refetch.
- The server keeps the last 8 states (one per token it handed out, oldest forgotten first), a digest per task,
  not the tasks, so a client that falls further behind is told `full`. The states together hold at most 100,000
  digests: past that the oldest are let go (a 20,000-task tracker keeps its last 5 states, a 50,000-task one its last 2),
  the newest never. From a state without digests, and over 50,000 tasks, a change is `full`; while the tracker's own change check has not moved, the answer is still an empty `delta`. It is one read on the `tasks` domain. A second client using the same server shares the tokens.
- There is no `tasks list --since` in the command line: a command is one process with no earlier state to compare
  with, so it could only answer "unchanged" or "full".

The provider detection behind the reads is reused for 30 seconds and dropped after a write. There is no
snapshot id: each request is one read of its domain, as a command is, so two requests can show two
instants (a client that needs one instant uses one request: `tasks.list`, `tasks.board` and
`tasks.graph` each read the whole tracker once).

## Methods: writes

A write is two requests. `plan.*` validates the change, reads what the plan is guarded by, builds the
exact command core would run and **holds** it under a server-made single-use plan id (`plan_` and 32
random hex digits). `apply` claims the id once. The client never sends an argv, a path or a plan; a field
that is not one of the verb's own is refused.

### Plans

| Method | Params | Plans |
|---|---|---|
| `plan.task.create` | `title` (required), `description`, `priority`, `type`, `project` (All workspaces: the project, as `workspaces` names it, whose tracker gets the task; the review names it in `context`) | `tasks create` (`--project`) |
| `plan.task.update` | `id`, `title`, `description` (`""` clears it; absent or null leaves it), `priority`, `status` | `tasks update` |
| `plan.task.close` | `id`, `reason` | `tasks close` |
| `plan.task.reopen` | `id`, `reason` | `tasks reopen` (refused unless the task is closed) |
| `plan.task.label-add`, `plan.task.label-remove` | `id`, `label` | `tasks label add\|remove` |
| `plan.task.assign` | `id` and exactly one of `assignee`, `clear: true` | `tasks assign` |
| `plan.task.priority` | `id`, `priority` | `tasks priority` |
| `plan.task.dep-add`, `plan.task.dep-remove` | `id` and exactly one of `blocked_by`, `blocks` | `tasks dep add\|remove` |
| `plan.task.comment` | `id`, `text` | `tasks comment` |
| `plan.tasks.bulk` | `ids` (at most 25, whole ids), `op` (`close`, `status`, `priority`, `label-add`, `label-remove`, `assign`), `value`, `clear` | `tasks bulk` |
| `plan.board.post` | `channel`, `text`, `again` | `board post` |
| `plan.board.reply` | `id`, `text`, `again` | `board reply` |
| `plan.setup` | `step` (`workspace`, `queues`, `actor`, `repair`) | one `setup` step, only when `setup.state` offers it (needed, or repair for a half-made workspace); else `refused` |
| `plan.queue.add`, `plan.queue.retry`, `plan.queue.stop` | `id`, `workflow` (add), `reason` (stop), `host`, `instance`, and to resend `idempotency_key` with `expect_state` | `queues add|retry|stop`: the plan is Lambe's own dry run. The plan carries `idempotency_key`; after an `unknown` outcome, plan again with it, never without |
| `plan.config.set` | `key`, `value` (text; for `agent_command` also a list of strings) | `config set KEY VALUE` (same validation; a demo plan in demo mode, never applied) |
| `plan.cancel` | `plan_id` | discards a held plan: `{plan_id, cancelled: true}` |

`plan.config.set`'s `value` is text, as `config set` takes it, and for a key that is an argv (`agent_command`)
also a JSON list of strings, so a client does not have to encode JSON inside a string: `{"key":"agent_command",
"value":["claude","Work on {task_id}: {title}"]}` is the plan `config set agent_command '["claude","Work on {task_id}: {title}"]'`
is, same parser and limits (the list is turned into that text before it is checked, so the digest, the audit
line and the stored value are the same either way; the text form is canonicalized to compact JSON, so any
spacing of the same words is one plan). A list for any other key, an empty list (only the text `""` or a blank
string clears; `[]` is refused), words that are not strings, and a number, object, boolean or null are `usage`. The typed values of every
key are in `docs/tool-contract.md`, "Settings".

Planning runs nothing and writes nothing (it reads the task or tracker it needs, as the commands do). A
change core refuses (a bad id, a status out of the set, a control character in a comment, a no-op) is a
`usage` error. A board post made again within ten minutes of the same content (the audit log says so) is
`refused` unless `again: true`, as `board post --again`.

The result is `serve-plan.json`:

```
{"plan_id":"plan_...", "plan_digest":"<64 hex>", "kind":"task|bulk|board|setup|config", "op":"priority",
 "lines":["set the priority of task ac-12", ...], "context":[...], "argv":["bd","update","ac-12","--json","--priority=3"],
 "items":[...], "skipped":[...], "expires_at":"2026-11-24T09:10:00Z", "schema_version":1}
```

`lines` and `context` are what a confirm screen shows; `argv` (a batch has it per item) is **display only**
(the same command `DisplayArgv` shows), never executed by a client and never accepted back. `plan_digest` is
the digest `--dry-run --json` prints for the same change and `--expect-digest` takes: a test checks they
match for every verb.

### Apply

`apply {plan_id, expected_digest?}`:

1. `plan_id` must be a plan id; `expected_digest`, when given, must be 64 hex digits (an empty or
   malformed one is `usage`, never "no check").
2. One write at a time: the call waits its turn (cancelling while it waits changes nothing).
3. The plan is **claimed**: removed from the held set in one atomic step, so a second `apply` of the
   same id (concurrent or later) gets `already_applied` and nothing runs. A digest that is not the
   plan's is `changed` (nothing written, nothing audited, the plan stays held: the client had a different
   one). A plan past its time to live is `expired` (with `expires_at`) and one pushed out by newer plans is `changed`; an id never issued, or cancelled, is `not_found`.
   If the request is cancelled or runs out of time after the claim but before the write (the re-read in
   step 4), the answer is `timeout` carrying `plan_id` and `outcome`, and says nothing was written and the
   plan is spent: plan again.
4. The task is read again and checked against what the plan was made from (the status or assignee
   guard, a dependency cycle, a reopen of a task that is no longer closed). A task that moved is `changed`,
   before anything is audited or run, and the claimed plan is spent (`changed` again if reused).
5. Core's gate runs it: the attempt is recorded in the audit log first (a log that cannot be written is
   `audit_failed`, nothing ran, the plan is spent as in step 4), then the one allowlisted argv, then
   the outcome (`ok`, `error`, `unknown`, `applied-mismatch`).

Success is `serve-applied.json`: `{plan_id, plan_digest, kind, outcome: "applied", task | board | bulk | setup | config}`
(`setup` and `config` are `{step, message}`: the step or key and its one-line result).
Every failure after the claim carries the plan and what became of it in `data`:

| `data.outcome` | `data.code` | Meaning | The client |
|---|---|---|---|
| `applied` | (a result) | it ran and is what was asked | refresh |
| `not_applied` | `failed`, `audit_failed`, `refused`, ... | it did not run | plan again if it still makes sense |
| `unknown` | `unknown_outcome` | it may or may not have happened (timeout, cancel, killed, an answer that could not be matched) | show "result unknown", offer only a refresh, never retry |
| `applied_mismatch` | `applied_mismatch` | it landed, but not as asked | refresh |
| `already_applied` | `already_applied` | the plan was used | nothing |
| `changed` | `changed` | the plan no longer fits; nothing was written | plan again |

A batch is a result, not an error, once it ran: `outcome` is `applied` (every task written), `partial`
(some were skipped or failed: read `bulk.items`) or `unknown` (a task's result is unknown, and the tasks
after it were not started: read `bulk.items`), and `bulk` is the same report `tasks bulk --json` prints,
with the `batch_id` every audit line of the batch carries. A batch that could not start at all is an error.

A panic in a provider during the write is a result unknown: the gate records the outcome (`unknown`) after
the attempt line, and the answer is `unknown_outcome` with the plan named. A repeat of a board post is also
checked at apply: if the plan's idempotency key has been recorded since the plan was made (two identical plans
made before either was applied), the second is `changed` and nothing is posted.

What the protocol does not give: it does not make two *different* processes unable to apply the same
change. The id's single use holds inside one server; across processes the digest, the audit log and the
tracker's own guards remain the backstops, as for the command line.

`plan.setup` and `plan.config.set` go through the same gate. A setup plan holds one step, planned as `setup`
plans it (its `plan_digest` is the digest of that step's plan, the one `setup --repair --dry-run` prints for a
repair); at apply the step is planned again and must be the same plan and still offered, then core's setup
gate re-checks its own preconditions, writes the attempt to the audit log before anything runs and records the
outcome. A config plan is guarded by the value the key has when it is planned: if the key moved, apply is
`changed` and nothing is written or audited (the comparison is made again under the config file's lock, so a
concurrent change is never overwritten); the attempt and outcome are audited for every key: the key, and for
`agent_command` the argv "work on this" will run, for `actor`, `tracker_dir` and `board_url` the new value
(sanitized, at most 120 bytes), where the command line audits `agent_command` only. The
commands `setup` and `config set` are unchanged.

Not exposed: `rex layout` and the workspace actions (focus, run, split), `tasks delete` and everything else
the gate never offered.

## Notifications

A client subscribes to topics; the server sends a notification when something changed. A notification says
that, and at most which ids; it never carries the data: refetch. Losing one costs one refetch, and the server
never queues them without bound.

`subscribe {topics: [...]}` and `unsubscribe {topics: [...]}` (topics: `tasks`, `workspace`, `agents`) answer
`{active: [...], unavailable: {topic: reason}}`. Subscribing twice is harmless (one watcher per topic).

| Notification | Params | When |
|---|---|---|
| `tasks.changed` | `{topic, seq, reason, kind, fingerprint?, changed_ids?}` | the tracker's change fingerprint moved (`reason: "fingerprint"`), or, for a tracker with no cheap fingerprint, a full read differs from the last (`"snapshot"`) |
| `workspace.changed` | `{topic, seq, reason, kind}` | the terminal workspace's own event feed reported a relevant change |
| `agents.changed` | `{topic, seq, reason, kind, fingerprint, changed_ids}` | a poll (every 30 seconds) found an agent that appeared, went, or changed state, task, branch, model or session; token and activity figures are not compared |
| `engine.degraded` | `{topic: "engine", seq, reason, kind}` | the tracker could not be checked three times in a row (once per episode), or a provider panicked in a watcher (that watcher stops: subscribe again); also sent when tools an earlier answer called "preparing" have been unpacked or checked, so refetch (`reason` says which) |

`kind` says how much to refetch. `"full"` (the default, and the only one for `workspace` and `engine`): refetch
the topic, as before; a client that ignores the other fields does exactly that. `"ids"`: only the tasks (or
agents) in `changed_ids` were added, changed or removed, so refetch those (`tasks.show`, or one `agents` read)
and drop any that no longer exists. `fingerprint` is an opaque token of the state the notice is about: compare
it, never parse it. `tasks.changed` is `"ids"` when the tracker can be read whole and the two reads differ in
some task; otherwise (the fingerprint moved but no task did, a read failed, or this is the first change) it is
`"full"`. While a notification waits to be written, later changes are merged into it (their ids are added,
and an unknown one makes it `"full"`); a notice that would list more than 256 ids is `"full"`. So a client that
refetches only the listed ids misses nothing.

`subscribe` never waits for a tracker to be read, so a client may read at once. It answers after the cheap
change fingerprint is taken: a change after that is reported. A baseline that can only be had by reading (a
tracker with no cheap fingerprint, the agents) is taken after the answer; because it may already hold a change
an earlier read of yours did not, a client that has read that topic gets one `"full"` notice (`reason:
"baseline"`) when it is taken. With every project shown together, the tasks watcher compares only the
projects' fingerprints, every 30 seconds, and reads nothing: its notices are `"full"`. (If one of them can only
be checked by reading, a server-mode tracker for example, it reads and compares them as for any tracker
without a fingerprint.) The agents watcher skips a poll whose report carries a note or is not connected (a feed
failed: its agents are missing, not gone) and keeps its baseline. The tasks watcher keeps at most 5000 tasks to
compare by id; a bigger tracker is watched by a digest of it and every change is `"full"`
(`tasks.since` with your last token still answers that notice with only the rows that changed).

The tasks watcher is the TUI's live refresh without the screen (`taskview.Poller`): a check every 5
seconds, one at a time, a longer wait (up to 60 seconds) after a slow or failed one; the first look is a
baseline, not a change. `seq` counts per topic. At most one notification per topic is queued: while it
waits to be written, further changes are covered by it. If the output queue is full the watcher keeps its
old baseline and tries again at the next look, so a change is never lost, only late. Watchers end when the
server does.

## Backpressure

Output goes through one bounded queue (256 messages) and one writer. A response is never dropped: the
request that made it waits for room, and its read or write has already finished. A notification never waits.
Responses over 64 KB also share a limit of one maximum result (16 MB) of queued bytes; smaller ones never wait for it.
If a single write to stdout stays blocked for 30 seconds (a client that does not read) the server stops
with an error (exit 1) instead of holding every request, and a write error ends it too. Input is read
line by line within the size limit, so a slow or hostile writer cannot make the server buffer more than one
request.

## Compatibility

- A client ignores fields it does not know (additive changes) and branches on `data.code`, treating an
  unknown code as `failed`; it treats a method missing from `capabilities.methods` as unavailable.
- Reports follow `schema_version` 1 of `docs/tool-contract.md`, so a client written against the command's
  `--json` output decodes the same documents here. Key naming is mixed by origin and not renamed.
- `docs/schema/v1` has `serve-initialize`, `serve-plan`, `serve-applied`, `serve-error`, `serve-tasks-since` and `workspace`
  beside the report schemas; `abacus schema` prints them. Notification params are not schema files; the
  table above is their contract.
- The golden transcripts in `internal/serve/testdata` record whole conversations (handshake and
  malformed input, plan and apply and single use and digest mismatch, an unknown outcome, config and setup
  plans with an expired one, demo plans with setup and settings, `tasks.since`) and are
  validated against those schemas by a test.
