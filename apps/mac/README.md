# Abacus for Mac (apps/mac)

**See every agent, every task, every repo. One window.** 🧮

A native macOS client for Abacus. Hand-rolled SwiftUI,
system controls only (plus Swift Charts), no web view. It is a front end over the abacus engine: reads, live
refresh and writes all go through core, which keeps sorting, filtering, blocked/ready and the write gate.

Lives in the abacus monorepo (`apps/mac`). Phase 1 was the spawn-per-call client; phase 2 (this) talks to one
long-lived `abacus serve --stdio` (docs/serve-protocol.md) and keeps the spawn runner as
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
| `Tests/AbacusKitTests/Fixtures` | `contract/` and `testdata/` goldens, `schema/`, and `serve/` transcripts, copied from core by `apps/mac/scripts/sync-fixtures.sh` and checked by `make check-mac-fixtures`. `serve/demo-reads.golden` is recorded from the real demo server by `apps/mac/scripts/record-demo-transcript.py` |
| `project.yml` | XcodeGen spec for the `.app` (`AbacusMacApp.xcodeproj` is generated and committed, so building needs no XcodeGen) |

## Build and test (headless)

Nothing here opens a window, takes focus or touches a tracker, hub or board.

Run from the repository root:

```sh
make build-dev           # bin/abacus (conformance tests and the embedded helper)
make mac-test            # swift test (Swift Testing) in apps/mac
make mac-build           # unsigned headless build, bin/abacus embedded at Abacus.app/Contents/Helpers/abacus
# -> apps/mac/build/DerivedData/Build/Products/Debug/Abacus.app
make check-mac-fixtures  # copied core fixtures still equal core (no Xcode needed)

# refresh the copied fixtures after changing core goldens, schemas or serve transcripts
apps/mac/scripts/sync-fixtures.sh

# regenerate the Xcode project after editing project.yml (needs xcodegen), from apps/mac
xcodegen generate

# re-record the demo transcript (real binary, --demo, empty temporary HOME)
apps/mac/scripts/record-demo-transcript.py bin/abacus > apps/mac/Tests/AbacusKitTests/Fixtures/serve/demo-reads.golden
```

`ConformanceTests` run the REAL `abacus serve --stdio --demo` (an isolated temporary HOME, demo data only).
The binary is `$ABACUS_BIN` or `bin/abacus` at the repository root (`make mac-test` sets it); the suite is skipped when neither exists.
`ABACUS_SMOKE_BIN=/path/to/abacus swift test --filter SmokeTests` (in `apps/mac`) additionally runs the old spawn-path smoke test.

To verify task creation through the native backend against a real, disposable Beads tracker, run this with
an engine that has Beads embedded (for example, an engine built with `make build`) from the repository root:

```sh
ABACUS_LIVE_TEST_BIN="$PWD/bin/abacus" scripts/with-isolated-env.sh \
  bash -c 'cd apps/mac && swift test --filter LiveTrackerTests'
```

The test creates its own temporary HOME and XDG directories, sets up Beads inside that workspace, and checks
that planning leaves it empty, applying creates exactly one task, and reusing the same plan creates no duplicate.
The test requires the explicit engine path and is skipped in default CI.

To start the built app on demo data (not done by any test here): `Abacus.app/Contents/MacOS/Abacus --demo`, or set
`ABACUS_MAC_DEMO=1`, or turn on Settings > Use demo data.

The app finds abacus at `Contents/Helpers/abacus` inside the bundle, or at the path set in Settings. It never
searches `PATH`, and a wrong configured path is an error, not a fallback. The tracker folder (Settings) becomes
`ABACUS_BD_DIR` for the child; no global config is written.

## Menu bar

The Doctor symbol sits beside two counts, stale leases on the left and runs needing attention on the right.
A dash means the report is unavailable. Open the menu to see the labels and go directly to Doctor,
Leases or Queues. Closing the last window leaves the menu active. Pass `--menu-bar-only` to launch without
a window. Use Quit Abacus to stop the app.

The menu reads the shared reports once and refreshes them on `tasks.changed` and `agents.changed` notifications
or a reconnect. A burst shares one refresh, and Doctor keeps the sidebar's 30-second rate limit. The menu
doesn't poll when idle. An older engine without notifications supplies only the initial and manual reads.

## Changing the app icon

The icon is generated from the project artwork (`apps/mac/Icon/source.png`, project artwork under the project's license unless stated). To change it: replace `apps/mac/Icon/source.png`, run `scripts/make-app-icon.sh` (needs python3 with Pillow, numpy and scipy; no window is opened), look at `apps/mac/Icon/AppIcon-1024.png`, and commit the source and everything the script wrote (`Icon/AppIcon-1024.png`, `Icon/AppIcon.icns`, `Resources/Assets.xcassets/AppIcon.appiconset`). The build picks the icon up through `ASSETCATALOG_COMPILER_APPICON_NAME` in `project.yml`; the cask and the disk image need nothing else.

## Release candidate

From the repository root, build and verify a candidate on the Mac architecture it will run on. Use Go,
Node and the Board CLI's pinned Bun version as for the CLI release build.

```sh
ABACUS_PUBLIC_DOWNLOADS=1 scripts/with-isolated-env.sh \
  apps/mac/scripts/package-native.sh 1.2.3 /path/to/scratch-output
apps/mac/scripts/verify-native.sh /path/to/scratch-output/Abacus.app 1.2.3
```

The app includes the versioned engine and all five pinned tools. The verifier uses an empty HOME and
checks the architectures, app and engine versions, demo status and built-in tool health.

The **Native Mac candidate** workflow builds separately on Apple silicon and Intel. Its optional
signing run uses the existing release credentials. It signs the helper and app before creating the
disk image, then signs, notarizes and staples the image. It verifies the exact image and its
quarantined app copy before writing the image checksum.

The release workflow's `mac-app` job does the same on every release with signing secrets, and builds a universal app (arm64 and
x86_64, so it runs on Intel Macs too): the Swift code is built for both, and the helper is the two engines the release ships
(`darwin/arm64` and `darwin/amd64`) joined with `lipo`, each slice byte-identical to its archive's engine
(`ABACUS_ARCHIVE_DIR`, `ABACUS_EXPECT_UNIVERSAL=1` in `verify-native.sh`, which also runs the x86_64 slice under Rosetta when
it is installed). It signs, notarizes and staples the image, verifies it signs, notarizes and staples the image, verifies it (including `spctl -a -t exec` on a quarantined copy,
which must say Developer ID) and attaches `Abacus-<version>-universal.dmg` to the release (design:
`docs/design/2026-12-06-mac-dmg.md`). Install it with `brew install --cask andrew-bierman/tap/abacus-app`.

By default the workflow retains no downloads. With both `sign` and `retain` enabled, each successful
architecture job retains its verified DMG and matching `.sha256` receipt for three days. Signed-in
GitHub users with read access to this public repository can download them from the run’s **Artifacts**
section. After extracting an artifact, run `shasum -a 256 -c ./*.sha256` in the
extracted directory. The workflow creates no Git tag or GitHub Release.

Before distributing, open a quarantined copy from the verified disk image on a clean Mac and check
the actual window and first-launch experience. Sparkle updates are a separate release gate and need
an appcast and EdDSA signing configuration. Mac distribution is Developer ID + Notarization + Sparkle + Homebrew Cask only; Mac App Store / TestFlight is blocked by App Sandbox + Sparkle incompatibilities ([#337](https://github.com/andrew-bierman/abacus/issues/337)).

## How the engine is reached

- `AdaptiveBackend` shakes hands once: `initialize` carries the engine's whole `contract` (the `version --json`
  section), so there is no second process. A completed handshake whose `contract.serve` is not false selects
  `ServeBackend`; an engine with no `serve` command (the handshake fails) or `serve: false` selects the spawn
  `AbacusClient`. The status bar says which: "Live" or "Refreshes every 30 seconds".
- `ServeClient` (an actor): newline-delimited JSON-RPC 2.0 on the child's stdin/stdout. `initialize` is the gate:
  `protocol_version` must be 1 and `schema_version` not above what the app knows (else "update the app", the
  child is stopped, nothing else is sent). Methods missing from `capabilities.methods` are unavailable without
  being sent. Request ids are integers; every request carries `deadline_ms`; the client gives the server three
  more seconds, then sends `$/cancelRequest` and fails the read with a timeout. Cancelling the calling task
  cancels the request. A write (apply) is never cancelled by its caller; if the engine does not answer it is
  `unknown outcome`. At most `max_in_flight` (8) requests are outstanding: the rest wait in the client (the server
  also queues up to `max_queued`, 32, first in first out). A `busy` answer (nothing ran) is asked again after
  `retry_after_ms`, doubling, at most four times, for reads and for `apply`. Responses match by id in any order.
- Notifications (`tasks.changed`, `workspace.changed`, `agents.changed`, `engine.degraded`; topics `tasks`,
  `workspace`, `agents`, asked for only when the engine lists them) arrive on an `AsyncStream` (newest 64 kept)
  with `kind`, `fingerprint` and `changed_ids`. `AppModel` coalesces a burst (ids add up, a `full` notice absorbs
  them) and ignores screens that show nothing from that topic. On `kind: ids` a list, board, graph or insight
  screen is still read whole (core owns sorting, filtering and membership), but the open task's detail and a
  task's history are read again only when that task is among the ids; a task that is gone leaves the selection
  and the marks. On `full` everything visible is refetched.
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
4. The sheet counts down to `expires_at`; at zero (or on an `expired` answer, or when the engine stayed `busy`)
   nothing was written and a "Re-plan" button prepares the same change again, from the top of the gate.

Demo data works the same way end to end: the engine returns demo-flagged plans, the sheet shows a "Demo data"
banner, and Apply ends in the honest refused state ("demo data cannot be changed", nothing written).

Verbs: create, edit (title, description), status, priority, assign, label add/remove, dependency add/remove,
comment, close, reopen, bulk of marked rows (at most 25; close, status, priority, label, assign), board post and
reply, plus the engine's first-run `setup` steps and four settings (name, board address, tracker folder, agent
command; Settings in the sidebar), each through the same sheet. The agent command carries an explicit danger
notice, in the editor and in the review, because it is a program the engine runs. Kanban drops are plans too (to Closed is a close, from Closed to Open is a reopen, others are refused in
words). Outcomes are never merged: applied, partly applied (per-task list), changed but not as asked, nothing
changed (with core's reason, `changed` says "review it again"), and result unknown (refresh only, no retry).
The app never builds a `bd` argv. Closing a review sheet tells the engine to forget the held plan.

## Screens

First run: until the engine reports a workspace (or while it does not answer) the window shows a welcome screen instead of the tabs (`Onboarding`, `WelcomeView`): a checklist from the engine's `setup.state` and Doctor overview, and, until a project folder is saved (`roots`), a Projects panel: the trackers found read only in the usual project folders (`workspaces` with `suggest`), listed with one button, Show all of them, or, when none are found, Choose the folder that holds your projects; both save `roots` through the usual review sheet. Open just one project pins one tracker (`tracker_dir`, also through review). The app never plans the engine's workspace step and never creates a tracker (a half-made one from an earlier version is still repaired). Try demo data, Read the guide and Skip for now remain. Every review sheet leads with one plain sentence of what changes; the commands and `apply plan_... expected_digest ...` sit in a collapsed Details section. Not shown on demo data.

Work: Tasks (list or tree, filter, presets, sort, multi-select, marks, inspector with a Change menu), Kanban
(columns from `tasks.board`, drag is a gated move), Graph (a `Canvas` layout of the server's layers, edges,
chain, cycles and bottlenecks, with a VoiceOver list), History, Insights (counts, picks, blockers, charts), Search
(toolbar field, `in:tasks in:board ...` filters). Fleet: Board (post, reply), Agents (rate-limit gauges per
harness, context bar, tokens-per-turn sparkline in Swift Charts, git counts, processes), Leases, Queues.
System: Settings (first-run steps with a "Set up..." button where the engine offers one, and the
engine's own settings; the app-only tracker folder is gone, the engine's `tracker_dir` replaces it). Health is not a sidebar row: it is a status item at the foot of the sidebar, a health dot and "N need attention" from the engine's overview (read at launch, on live changes and every 30 seconds), and it opens Settings > Doctor (also Help > Doctor, Shift-Command-D). Settings has two pages, General and Doctor, chosen with a segmented control above the page; Doctor has Run checks again, Copy report (plain text, for support), each area's checks with an icon and a word, and the built-in components (tools and versions) in a collapsed disclosure. `--section=doctor` opens it for screenshots (`--section=settings --settings-page=diagnostics` also works), and a window saved on the old Doctor screen restores to it.
Non-connected domains show their reason and how to connect, not an error. A purple "Demo data" label shows on
demo data, where changes can be reviewed but not applied. Menus and shortcuts (one table, `Shortcuts`, tested against the system's): Command-1 to Command-0 for sections,
Shift-Command-0 for Settings, Command-N new
window, Shift-Command-N new task, Option-Command-N new post, Shift-Command-F search, Command-R refresh, Command-Y history, Shift-Command-M mark,
Shift-Command-B change marked, Option-Command-L list or tree, Option-Command-I inspector. The sidebar section,
filters, project, scope, inspector, selection and tree/list choice are restored per window (`SceneStorage`; no task text, no marks).

Window width: 700 is the least (`Layout.windowMinWidth`). From 960 (`Layout.twoPaneMinWidth`) the sidebar and the inspector can both be open. Below it the inspector starts closed, opening it hides the sidebar, and asking for the sidebar closes it; the choice made in a wide window is kept (`PaneFit.swift`). Tables leave out their lower-priority columns and the toolbar overflows. `WINDOW_PICTURES=DIR swift test --filter WindowPictures` draws every screen at 700, 900 and 1240 off screen.

Windows: File > New Window (Command-N) opens another window with its own section, selection, filters and inspector; the system's
Window > Merge All Windows makes them tabs. "Open in New Window" is in the context menu of a task row, a sidebar row and the project
filter. The title is the section, with the project as the subtitle when the window is filtered to one. All windows share one engine
and one set of reports (`EngineStore`: the single reader of the engine's events, the Board, Leases, Queues, Agents, Doctor, setup,
settings and project reads); each window is an `AppModel` over it with the reads that depend on its own view. A changed setting
or the demo switch replaces the engine for every window and keeps their views. Closing the last window leaves the app running, as before.
Design: `docs/design/2026-12-09-mac-multi-window.md`.

Text from the tool is untrusted: it passes through `Sanitize` (control, bidi, zero-width and other format
characters removed) and is shown with `Text(verbatim:)`: no markdown, links or web view. Spoken labels
(`A11y`) are built from the same sanitized text.

## Localization and previews

Every literal key of a view is in `Resources/Localizable.xcstrings`, compiled into the app target (SwiftUI looks
keys up in the app's own bundle). `LocalizationTests` read the view sources and fail if a key is missing or stale,
if a widget is built from a raw `String`, or if `Text(verbatim:)` holds words. After an intended change:
`UPDATE_STRINGS=1 swift test --filter LocalizationTests`. Every screen, the confirm sheet, an expired plan and the
app Settings have a light and a dark `#Preview` (`Previews.swift`, debug only, over the recorded demo transcript);
`PreviewTests` fail if a screen has none.

## Drift protection

`ContractTests` decode every vendored golden into its model, re-encode, and fail if a key present in the golden
is absent from the model. `ServeContractTests` do the same for the result of every serve method in the recorded
transcripts (real demo server output plus abacus's own handshake, plan/apply and unknown-outcome transcripts)
and fail when a serve result type has no recorded exchange. A golden with no model must be listed by name.

## Updates

Sparkle 2 updates the app in place (design: `docs/design/2026-12-07-mac-updates.md`). A quiet check runs at launch and about
daily; when a version exists the sidebar shows "Update available" (and the app menu "Update Available..."), and Check for
Updates (Shift-Command-U) is in the app menu. Both open Sparkle's sheet with the version's CHANGELOG notes, Install and
Relaunch, Skip This Version and Remind Me Later. Settings > Updates shows the app and engine versions, last checked, Check Now
and two toggles: check automatically (on) and download and install automatically (off). An update waits to relaunch while a
change is being applied or a review is open. Each release's feed also lists delta updates from the previous three releases (a
few MB instead of the whole image; Sparkle picks the one for the installed version and falls back to the full image). The engine inside the app is the app's own version, so updating the app updates
it; `abacus update` refuses for that copy. The cask declares `auto_updates true`.

Code: `UpdateModel` and its views (`Sources/AbacusUI/Updates.swift`, tested without Sparkle) and `SparkleUpdater`
(`Sources/AbacusMac`, the only file that imports it). The feed URL and public key live in `project.yml` (`Config/Info.plist`
is generated from it). A build without a feed (`swift run`) disables the controls. Release side: `docs/development.md`.

## Not done, and not verified (honest list)

- Updates: the sheet, the indicator and an install were never run (no window by rule, and an end-to-end update needs two
  published releases). The state model, the relaunch hold, the Info.plist keys, the appcast and the signing order are tested.
- Never looked at: no window was opened (by rule), so there has been no visual review at any size, no
  dark/light check, no hands-on keyboard or VoiceOver pass, no check of drag and drop, the Canvas graph, Swift
  Charts rendering, inspector or toolbar layout, or the sheet's scroll-to-end gate in a real window. It compiles,
  the view models and pure helpers are tested, and `xcodebuild` links the app.
- The opt-in `LiveTrackerTests` exercise workspace setup and task creation against a disposable tracker.
  Other task and Board writes use transcripts, fakes and demo refusal in the Swift suites.
  `ConformanceTests` cover reads, handshake, cancellation, restart, backpressure and shutdown against the real binary.
- The spawn fallback's argument forms for create, dependency, bulk and board were written from `--help` and
  the dry-run goldens, not run against a real tracker.
- Notifications: `changed_ids` narrows only the per-task reads. Lists, boards and graphs are read whole because
  the app must not re-implement core's filter and sort; core has no "changes since fingerprint" read.
- Demo answers setup and settings changes with demo plans that apply refuses, so those two sheets are covered
  by transcripts and tests, not by a live end-to-end run. Only `actor`, `board_url`,
  `tracker_dir` and `agent_command` are editable; `lambe_config` and `search_history` are not offered. A
  `board_url` is checked only for an http(s) scheme.
- Localization: catalog keys come from a source scanner with `%@` for every placeholder; Xcode's own extraction
  should replace them with exact `%lld`/`%@` before anyone translates. Strings that are plain Swift values (spoken
  `A11y` labels, enum labels such as agent and lease states, `AbacusError.userMessage`, the flow's result
  messages) are not in the catalog yet. Only English exists.
- The countdown uses this Mac's clock against the engine's `expires_at`; a badly skewed clock would show a wrong
  countdown (the engine stays the authority on `expired`).
- The native app has no published release yet (the first `.dmg` ships with the release after this change). The candidate workflow produces separate Apple silicon and
  Intel builds. Signed disk image acceptance, clean-Mac launch, and updater verification are release gates.
- No unread/attention badges beyond the mark count. Graph layout is core's layers, not an optimized drawing:
  edges may cross, and a very large whole graph is one big canvas.
