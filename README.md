# abacus-mac

A native macOS client for abacus (the fleet cockpit for Beads-powered agent fleets). Hand-rolled SwiftUI,
system controls only, no web view. It is a front end over abacus's `--json` contract (`schema_version` 1):
it spawns the abacus CLI once per call and renders what core returns. Sorting, filtering, blocked/ready and
the write gate all stay in core.

Local repository, not pushed anywhere. This is phase 1 of `docs/design/2026-11-24-plan-native-clients.md`
in the abacus repo.

## Layout

| Path | What |
|---|---|
| `Sources/AbacusKit` | Library, no UI: Codable models of `docs/schema/v1`, `CLIRunner` (scrubbed env, deadline, output bound, binary lookup), error-code mapping, `AbacusClient` (typed async reads and the plan/apply write flow), text sanitizer |
| `Sources/AbacusUI` | SwiftUI views and `@Observable` view models (`AppModel`, `Loader`, `WriteFlow`) |
| `Sources/AbacusMac` | Thin `@main` app shell |
| `Tests/AbacusKitTests` | Contract tests against vendored goldens, client and runner tests |
| `Tests/AbacusUITests` | View-model tests with a scripted fake runner |
| `Tests/AbacusKitTests/Fixtures` | Goldens and schemas copied from abacus by `scripts/vendor-contract.sh` (commit recorded in `ABACUS_COMMIT`, hashes in `SHA256SUMS`) |
| `project.yml` | XcodeGen spec for the `.app` (`AbacusMacApp.xcodeproj` is generated and committed) |

## Build and test (headless)

```sh
# unit tests (Swift Testing; 58 tests)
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

# refresh the vendored contract from a local abacus checkout (read-only)
scripts/vendor-contract.sh ~/Code/abacus

# optional smoke test against a real abacus binary (isolated HOME, read-only commands)
ABACUS_SMOKE_BIN=/path/to/abacus swift test --filter SmokeTests
```

The app finds abacus at `Contents/Helpers/abacus` inside the bundle, or at the path set in Settings. It never
searches `PATH`, and a wrong configured path is an error, not a fallback. The tracker folder (Settings) becomes
`ABACUS_BD_DIR` for each spawned process; no global config is written.

## How it follows the contract

- Every read runs `abacus ... --json` and decodes one `schema_version` 1 document. A higher version is shown as
  "update the app", never as partial data. A failing command's `error` document is mapped by its stable code
  (`docs/tool-contract.md`); unknown codes become `failed`. Unknown state/status values decode to `.unknown(raw)`.
- Writes: `--dry-run --json` returns core's plan lines, the real argv (display only) and `plan_digest`. A native
  sheet shows the plan and the exact command that will run (`abacus ... --yes --expect-digest DIGEST --json`);
  Apply stays disabled until the end of the plan has scrolled into view. Apply runs that command once. A plan is
  single use in the client. `changed` (digest mismatch) writes nothing. A timeout, crash, cancel or unreadable
  answer after launch is shown as "Result unknown", with a refresh and no retry. The app never builds a `bd`
  argv; task ids and words are validated before a command line is built.
- Environment for the child is an allowlist (`HOME`, `TMPDIR`, `USER`, `LANG`, `LC_*`, `XDG_*`, fixed `PATH`,
  `ABACUS_BD_DIR`); stdin is closed; deadline and 16 MB output bound kill the process.
- Text from the tool is untrusted: it passes through `Sanitize` (control, bidi, zero-width and other format
  characters removed) and is shown with `Text(verbatim:)`: no markdown, links or web view.

### Drift protection

`ContractTests` decode every vendored golden into its model, re-encode, and fail if a key present in the golden
is absent from the model ("a golden has a field the model lacks"). A second test fails if a golden exists that
is neither modeled nor listed as unmodeled, so a new golden cannot slip in.

## Screens

Sidebar: Board, Tasks, Leases, Queues, Agents, Doctor. Tasks: `Table` with toolbar search (a core `--query`,
sent on Return), preset and sort menus, inspector with the full task, and a Change menu (close, reopen, comment,
priority, status, assign, label). Agents has an inspector. Doctor shows the overview and per-module checks.
Command-R refreshes. Non-connected domains show their reason and how to connect, not an error.

## Not done (honest list)

- Never run or looked at: no window was opened, so there has been no visual review, dark/light check, keyboard
  navigation pass, VoiceOver pass or layout check at any size. Compiles and unit-tested only.
- Not run against a real tracker or demo data. Core has no `--demo` for reads (only `tui`, `agents`, `search`),
  so the only checks against live output are the optional smoke test (`version`, `config show`, one refused
  plan on a dev build with no tools) and the contract goldens.
- No models for Kanban, tree, graph, history or search (goldens listed as unmodeled in `ContractTests`), and no
  screens for them. No global search, no Status overview screen.
- Writes: single-task verbs only. No create, no dependency edits, no bulk (models exist for the bulk envelopes,
  no client flow), no board post/reply, no setup flow, no config set.
- No live refresh (manual Command-R and on sidebar change only); no fingerprint polling, no serve mode.
- Optional engine embedding is a copy step only: the helper is not signed or notarized, no Developer ID signing,
  no hardened-runtime exercise with an extracted tool, no universal build, no updater, no sandbox decision.
- The sidebar has no counts or badges; selection and Settings are not persisted beyond binary path and tracker.
- Models are hand-written; nothing checks them against `docs/schema/v1` beyond the golden key test (a schema
  field the demo goldens never exercise would not be caught).
- `ABACUS_BD_DIR` as the tracker selector follows the README; not exercised against a real tracker.
