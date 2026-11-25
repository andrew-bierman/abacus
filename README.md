# abacus-mac

A native macOS client for abacus (the fleet cockpit for Beads-powered agent fleets). Hand-rolled SwiftUI,
system controls only (plus Swift Charts), no web view. It is a front end over the abacus engine: reads, live
refresh and writes all go through core, which keeps sorting, filtering, blocked/ready and the write gate.

Local repository, not pushed anywhere. Phase 1 was the spawn-per-call client; phase 2 (this) talks to one
long-lived `abacus serve --stdio` (docs/serve-protocol.md in the abacus repo) and keeps the spawn runner as
the fallback for engines whose `version --json` has no `contract.serve`.

## Layout

| Path | What |
|---|---|
| `Sources/AbacusKit` | Library, no UI. Models of `docs/schema/v1`; `AbacusAPI` (what the app needs); `ServeClient` (JSON-RPC actor), `ProcessTransport`, `LineFramer`; `ServeBackend` (typed API over serve), `AbacusClient` (spawn fallback), `AdaptiveBackend` (picks one from `contract.serve`); `TaskChange` (every write verb, for both paths); text sanitizer |
| `Sources/AbacusUI` | SwiftUI views, `@Observable` view models (`AppModel`, `Loader`, `WriteFlow`), `AbacusCommands` (menus and shortcuts), `GraphLayout`, `A11y` (spoken labels) |
| `Sources/AbacusMac` | Thin `@main` shell: settings, `--demo`, builds the engine stack |
| `Sources/AbacusTestSupport` | Test doubles, not a product: `ReplayServe` (answers from serve transcripts), `ScriptedTransport` (an in-memory server) |
| `Tests/AbacusKitTests` | Contract and decode tests, serve client tests, backend tests, conformance tests against the real binary |
| `Tests/AbacusUITests` | View-model tests with a fake `ServeCalling` replaying the transcripts |
| `Tests/AbacusKitTests/Fixtures` | `contract/` and `testdata/` goldens, `schema/`, and `serve/` transcripts, copied from abacus by `scripts/vendor-contract.sh` (commit in `ABACUS_COMMIT`, hashes in `SHA256SUMS`). `serve/demo-reads.golden` is recorded from the real demo server by `scripts/record-demo-transcript.py` |
| `project.yml` | XcodeGen spec for the `.app` (`AbacusMacApp.xcodeproj` is generated and committed) |

## Build and test (headless)

Nothing here opens a window, takes focus or touches a tracker, hub or board.

```sh
# unit tests (Swift Testing)
swift test

# build the app bundle without a signing identity, nothing is launched
xcodebuild -project AbacusMacApp.xcodeproj -scheme AbacusMacApp \
  -destination 'platform=macOS' -derivedDataPath build/DerivedData \
  CODE_SIGNING_ALLOWED=NO build
# -> build/DerivedData/Build/Products/Debug/Abacus.app

# same, embedding an abacus binary at Abacus.app/Contents/Helpers/abacus
ABACUS_BINARY=/path/to/abacus xcodebuild ... build

# regenerate the Xcode project after editing project.yml (needs xcodegen)
xcodegen generate

# refresh the vendored contract and serve transcripts from a local abacus checkout (read-only)
scripts/vendor-contract.sh ~/Code/abacus

# re-record the demo transcript (real binary, --demo, empty temporary HOME)
scripts/record-demo-transcript.py ~/Code/abacus/bin/abacus > Tests/AbacusKitTests/Fixtures/serve/demo-reads.golden
```

`ConformanceTests` run the REAL `abacus serve --stdio --demo` (an isolated temporary HOME, demo data only).
The binary is `$ABACUS_BIN` or `~/Code/abacus/bin/abacus`; the suite is skipped when neither exists.
`ABACUS_SMOKE_BIN=/path/to/abacus swift test --filter SmokeTests` additionally runs the old spawn-path smoke test.

To start the built app on demo data (not done by any test here): `Abacus.app/Contents/MacOS/Abacus --demo`, or set
`ABACUS_MAC_DEMO=1`, or turn on Settings > Use demo data.

The app finds abacus at `Contents/Helpers/abacus` inside the bundle, or at the path set in Settings. It never
searches `PATH`, and a wrong configured path is an error, not a fallback. The tracker folder (Settings) becomes
`ABACUS_BD_DIR` for the child; no global config is written.

## How the engine is reached

- `AdaptiveBackend` runs `abacus version --json` once. `contract.serve == true` selects `ServeBackend` over one
  `ServeClient`; anything else (including a failed probe) selects the spawn `AbacusClient`. The status bar says
  which: "Live" or "Refreshes every 30 seconds".
- `ServeClient` (an actor): newline-delimited JSON-RPC 2.0 on the child's stdin/stdout. `initialize` is the gate:
  `protocol_version` must be 1 and `schema_version` not above what the app knows (else "update the app", the
  child is stopped, nothing else is sent). Methods missing from `capabilities.methods` are unavailable without
  being sent. Request ids are integers; every request carries `deadline_ms`; the client gives the server three
  more seconds, then sends `$/cancelRequest` and fails the read with a timeout. Cancelling the calling task
  cancels the request. A write (apply) is never cancelled by its caller; if the engine does not answer it is
  `unknown outcome`. At most `max_in_flight` (8) requests are outstanding: the rest wait in the client, because
  the server refuses (never queues) the ninth. Responses match by id in any order.
- Notifications (`tasks.changed`, `workspace.changed`, `engine.degraded`) arrive on an `AsyncStream` (newest 64
  kept). `AppModel` coalesces a burst into one refetch of the visible screen and ignores screens that show
  nothing from that topic. A notification never says what changed: it always refetches.
- Backpressure: a bounded line queue (256) between the stdout reader and the actor; past it the reader stops
  reading and the child's pipe fills. A line over 20 MiB is dropped as it is read and the connection is replaced
  (a response may have been lost). Requests are queued on a serial writer so no caller blocks on a stuck pipe.
- Lifecycle: if the child dies, pending reads fail as `crashed`/stopped, a pending write becomes `unknown
  outcome`, and the client restarts with backoff 0.5, 1, 2, 4, 8, 16, 30 seconds (seven tries), then `failed`
  with a Reconnect button. A newer schema is not retried. Every connection has a `generation`: a plan made on a
  dead connection is never sent (it is refused locally as "Prepare it again"). `shutdown` sends `shutdown`,
  closes stdin, waits for exit, then terminates. SIGPIPE is ignored.
- Environment: allowlist only (`HOME`, `TMPDIR`, `USER`, `LANG`, `LC_*`, `XDG_*`, a fixed `PATH`,
  `ABACUS_BD_DIR`), working directory `/`, stderr kept as a 4 KB tail and never parsed or logged.

## Writes

Every write is plan, confirm, apply, in core's words:

1. `plan.*` (or `--dry-run` on the fallback) returns core's plan lines, context, warnings, per-task items, what
   was skipped, the display argv, a single-use plan id and `plan_digest`.
2. A native sheet shows all of it, the exact commands the engine will run (one per task for a batch) and the
   exact request the app will send. Apply stays disabled until the end of the plan has scrolled into view.
3. Apply sends `apply {plan_id, expected_digest}` once. A plan object is single use in the client as well.

Verbs: create, edit (title, description), status, priority, assign, label add/remove, dependency add/remove,
comment, close, reopen, bulk of marked rows (at most 25; close, status, priority, label, assign), board post and
reply. Kanban drops are plans too (to Closed is a close, from Closed to Open is a reopen, others are refused in
words). Outcomes are never merged: applied, partly applied (per-task list), changed but not as asked, nothing
changed (with core's reason, `changed` says "review it again"), and result unknown (refresh only, no retry).
The app never builds a `bd` argv. Closing a review sheet tells the engine to forget the held plan.

## Screens

Work: Tasks (list or tree, filter, presets, sort, multi-select, marks, inspector with a Change menu), Kanban
(columns from `tasks.board`, drag is a gated move), Graph (a `Canvas` layout of the server's layers, edges,
chain, cycles and bottlenecks, with a VoiceOver list), History, Insights (counts, picks, blockers, charts), Search
(toolbar field, `in:tasks in:board ...` filters). Fleet: Board (post, reply), Agents (rate-limit gauges per
harness, context bar, tokens-per-turn sparkline in Swift Charts, git counts, processes), Leases, Queues.
System: Doctor with first-run setup state (unfinished steps show their command; applying setup stays a command).
Non-connected domains show their reason and how to connect, not an error. A purple "Demo data" label shows on
demo data, where writes are not offered. Menus and shortcuts: Command-1 to Command-0 for sections, Command-N new
task, Option-Command-N new post, Shift-Command-F search, Command-R refresh, Command-Y history, Shift-Command-M mark,
Shift-Command-B change marked, Option-Command-T list or tree, Option-Command-I inspector. The sidebar section,
filters, selection and tree/list choice are restored per window (`SceneStorage`; no task text, no marks).

Text from the tool is untrusted: it passes through `Sanitize` (control, bidi, zero-width and other format
characters removed) and is shown with `Text(verbatim:)`: no markdown, links or web view. Spoken labels
(`A11y`) are built from the same sanitized text.

## Drift protection

`ContractTests` decode every vendored golden into its model, re-encode, and fail if a key present in the golden
is absent from the model. `ServeContractTests` do the same for the result of every serve method in the recorded
transcripts (real demo server output plus abacus's own handshake, plan/apply and unknown-outcome transcripts)
and fail when a serve result type has no recorded exchange. A golden with no model must be listed by name.

## Not done, and not verified (honest list)

- Never looked at: no window was opened (by rule), so there has been no visual review at any size, no
  dark/light check, no hands-on keyboard or VoiceOver pass, no check of drag and drop, the Canvas graph, Swift
  Charts rendering, inspector or toolbar layout, or the sheet's scroll-to-end gate in a real window. It compiles,
  the view models and pure helpers are tested, and `xcodebuild` links the app.
- Writes are covered by transcripts and fakes only. The demo server refuses every plan, and the rules forbid a
  real tracker, so no `plan.*` + `apply` ran against a live engine. `ConformanceTests` prove the read side, the
  handshake, cancel, restart, backpressure and shutdown against the real binary.
- The spawn fallback's argument forms for create, dependency, bulk and board were written from `--help` and
  the dry-run goldens, not run against a real tracker.
- No notification for what changed, so every `tasks.changed` is a full refetch of the visible screen.
- Setup cannot be applied (the server does not offer it) and `config set` is not offered: tracker folder and
  engine path are app settings. No filtering of Kanban cards by drag within a column (order is core's).
- Engine embedding is a copy step only: the helper is not signed or notarized, no Developer ID signing, no
  hardened-runtime exercise with an extracted tool, no universal build, no updater, no sandbox decision.
- No unread/attention badges beyond the mark count. Graph layout is core's layers, not an optimized drawing:
  edges may cross, and a very large whole graph is one big canvas.
