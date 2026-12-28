# Abacus roadmap

Reviewed 2026-12-10 against `origin/main` at [`011878bb`](https://github.com/andrew-bierman/abacus/commit/011878bbbea1d90df5f20522ca55e3b8b59f1946).
The [next go-live slice](#31-next-go-live-slice) includes evidence through [PR #304](https://github.com/andrew-bierman/abacus/pull/304) following the published [v0.21.6 release](https://github.com/andrew-bierman/abacus/releases/tag/v0.21.6).
Sections 2 and 3 retain the 0.14-era inventory. The [README](../README.md) and [guides](README.md) describe current behavior.

Every item carries an evidence label, the same way the [native clients plan](design/2026-11-24-plan-native-clients.md) does:

| Label | Meaning |
| --- | --- |
| **[code]** | exists in this repository, read while writing this document |
| **[doc]** | stated in a repository document, not re-run here |
| **[in progress]** | work the owner has started that is not on `main` yet |
| **[proposal]** | does not exist; a suggestion |
| **[unverified]** | could not be checked here; check before relying on it |

Sizes: **S** is one or two small pull requests, **M** is a few pull requests in one area, **L** is a multi-week project that needs
its own plan first.

## 1. Vision and principles

Abacus is one cockpit for the coding agents on a machine and the work they share: tasks, leases, queues, a message board and the
agents themselves, in a terminal, in a native Mac app and as a typed JSON contract that any client can use. It reads a lot, writes
little, and never surprises you.

The product rules. Each one is already enforced somewhere in the repository, so every roadmap item has to keep it true.

| Rule | What it means | Where it is held |
| --- | --- | --- |
| Install nothing | One binary carries its pinned, checksum-verified tools; nothing is fetched at run time | [built-in tools](built-in-tools.md) |
| One contract | Core produces typed `schema_version` 1 reports; the TUI, the CLI and the Mac app render them and add no logic | [tool contract](tool-contract.md), [schema](schema/v1) |
| Plan, confirm, apply, audit | A change is planned, shown exactly, applied once, and audited; an audit failure blocks the write | [tool contract](tool-contract.md), [serve protocol](serve-protocol.md) |
| Read-only by default | Reads run on every start; a write needs a keypress or `--yes` and has a `--dry-run` | [tool contract](tool-contract.md) |
| No tool names in the UI | Tabs are Board, Tasks, Leases, Queues, Agents; Doctor is a header indicator and panel; tool names appear only in Doctor, docs and error text | [CHANGELOG 0.9.0](../CHANGELOG.md), `internal/app/wording_test.go` |

## 2. Where we are (0.14.0)

Fifteen releases in two weeks (`0.1.0` on 2026-11-22 through `0.14.0` on 2026-12-07; the `0.3.0` section was never tagged and shipped in `0.4.0`). The [CHANGELOG](../CHANGELOG.md) is the source for
every row.

| Domain | Shipped | Evidence | Not there yet |
| --- | --- | --- | --- |
| Board | Channels and threads; post and reply through the write gate; threads in global search. Runs on the bundled Vercel Board CLI 0.54.0, compiled with bun | [code] 0.5.0, [built-in tools](built-in-tools.md) | Anything beyond post and reply; the Board inspector handoff has no Mac equivalent |
| Tasks | List, tree, detail, Kanban, dependency graph, insights, history; filter and query language; saved filters; marks and bulk (up to 25); create, update, close, reopen, label, assign, priority, dependency add and remove, comment | [code] 0.4.0 to 0.7.0, [tasks plan](design/2026-11-23-feat-tasks-workspace-plan.md) | Delete and undo (deliberately), import and export, timeline, a tracker other than `bd` |
| Leases | Held, stale and free; detail; drill-in below 100 columns | [code] 0.1.0, 0.9.0 | Any write; there is no lease verb in `abacus --help` |
| Queues | Runs, queue, attention, history from the bundled Lambe | [code] 0.1.0 | Any write; `lambe status -json` (lambe#51) gates the tracker fallback [doc, TUI redesign plan] |
| Agents | Claude Code, Codex, OpenCode, pi, Gemini CLI, aider, Copilot CLI, Qwen Code, Grok (process only), Hermes; context gauge, token sparkline, rate limits, ports, git counts, host strip | [code] 0.6.0, 0.8.0, [agents](agents.md) | Hook receiver (design only), cost, rate-limit forecast |
| Doctor | Provider checks; header indicator on every tab; `D` opens the panel; `preparing` state on first run | [code] 0.9.0 | Fix-it actions beyond `setup` |
| Monitor | `abacus monitor`, a btop-style live view; `--once`, `--theme auto\|basic\|mono` | [code] 0.8.0 | none planned |
| Serve protocol | `abacus serve --stdio`, JSON-RPC 2.0, handshake, `plan.*` and `apply`, notifications, `tasks.since`, cancellation, limits | [code] 0.6.0 to 0.8.0, [serve protocol](serve-protocol.md) | `snapshot_id`, `domain.changed`, workspace-action writes [doc, native clients plan section 9] |
| Contract | JSON Schemas for every report (29 files in `docs/schema/v1`), contract goldens, closed error codes, `--expect-digest` plan tokens, `--demo` and `--tracker`, stability policy (`docs/tool-contract.md#contract-stability-policy`, `docs/stability-policy.md`) | [code] 0.5.0 to 0.7.0, [tool contract](tool-contract.md#contract-stability-policy), [stability policy](stability-policy.md) | none |
| Mac app | SwiftUI app in `apps/mac`: every read screen, every write verb through a native confirm sheet, live refresh over serve with a spawn fallback, Doctor status item, setup and settings sheets, VoiceOver labels, localization catalog (English only); `Abacus-<version>-arm64.dmg` (signed, notarized and stapled, M1) added to the release workflow in PR #144 (takes effect with the next release) | [code] 0.8.0, 0.14.0, [apps/mac/README](../apps/mac/README.md) | Clean-Mac visual/accessibility check; writes covered by transcripts, not a live engine [doc, README "Not done"] |
| Installer and release | Four archives (darwin and linux, amd64 and arm64), `SHA256SUMS`, user-local installer that verifies the checksum, `abacus update` with `SHA256SUMS` (`0.13.0`, PR #139) and build provenance attestation verification (X2, `[code, unreleased]`), idempotent release workflow with native `linux/arm64` runner, macOS Developer ID signing + Apple notarization (N1), build provenance attestations (N2, `0.14.0`), merged SPDX SBOM (`0.14.0` Go modules, PR #142; `bundled-tools.json` + tool-deps merge N3, `[code, unreleased]`), Rex alignment (PRs #145–#146), plus CI license gate (N4, `docs/license-policy.json`) | [code] 0.7.0, 0.9.0, 0.11.0–0.14.0, `scripts/install.sh`, `.github/workflows/release.yml` | Homebrew tap (X1), Windows (WSL2 only, D6) |
| In-house graph engine | Insights, bottlenecks, longest chain, cycles, tracks computed in `internal/graph`; exact bottlenecks to 1,000 issues, centrality skipped above 50,000; the `bv` dependency is gone | [code] 0.10.0, [tool contract "Graph engine"](tool-contract.md) | Measured budgets for 20k+ tasks (see N7) |
| Community | `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md` (private reporting), issue forms, PR template, `CODEOWNERS`, Dependabot for Go modules and Actions | [code] | Good-first-issue labels; see N9 |

Two statements in older docs are stale and are corrected here rather than rewritten, because `docs/design/` is a historical record:

- The native clients plan's front matter says "C7-C8 do not exist", but its body says `--tracker` and the `contract` section of
  `version --json` (C7, C8) shipped. What is still missing is the `via` field in the audit entry (the second half of C7), typed
  workspace actions (the second half of C6) and `snapshot_id` (C5). The Mac app work left is therefore distribution, not contract.
- The Windows plan lists four non-unix fallbacks. There are now nine files with a `_other.go` suffix under `internal/`
  (`config_lock`, `embedded_lock`, `owner`, `procgroup`, `repair_lock`, `trackertrust`, `treelock` in `internal/core`, `live` in `internal/bd`, `identity` in
  `internal/lambe`). Re-inventory them before sizing Windows (item N6).

## 3. Now

The 0.14-era priorities focused on trustworthy downloads, licensing and supply-chain checks. [Section 3.1](#31-next-go-live-slice) records their disposition and the current release gates.

| ID | Outcome (user terms) | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| N1 | A Mac user downloads the archive and runs `abacus` with no `xattr` step. **[shipped in 0.12.1]**: macOS release archives are signed with Developer ID and notarized by Apple (`scripts/sign-macos.sh`, `.github/actions/sign-and-notarize`) | The README tells every Mac user to clear quarantine by hand, which is the worst first minute a security-minded user can have | M | Owner: Developer ID account (D1) | Extracted tools must stay runnable under hardened runtime; credentials must never enter the repository | On a clean Mac, a downloaded archive passes `codesign --verify --strict`, `spctl --assess` and `xcrun stapler validate`, and `abacus doctor` runs without a Gatekeeper prompt. The README quarantine note is deleted | [distribution stub](design/2026-12-03-plan-distribution-and-updates.md) |
| N2 | Anyone can prove a release came from this repository's workflow. **[shipped in 0.14.0]**: the publish job attests every archive, `SHA256SUMS` and the SBOM (`.github/workflows/release.yml`, takes effect with the next release); verify with `gh attestation verify abacus_VERSION_linux_amd64.tar.gz -R andrew-bierman/abacus` | Today the only integrity signal is `SHA256SUMS` published next to the archives, so it proves nothing if the release is replaced | S | none | Attestation needs `id-token` and `attestations` permissions in the release workflow, which currently has `contents` only [code]; keep them on that one job | `gh attestation verify abacus_VERSION_linux_amd64.tar.gz --repo andrew-bierman/abacus` succeeds for every archive of the next release; the doc says how to run it | stub |
| N3 | A downloadable SBOM per release. **[code, unreleased]**: each release carries `abacus_VERSION_sbom.spdx.json` (SPDX from `anchore/sbom-action`, PR #142 / 0.14.0, plus the bundled tools merged by `scripts/sbom-add-tools.sh`; `internal/release/sbom_test.go` diffs it against `bundled-tools.json`) | Users and scanners can see exactly what is inside, including the pinned tools | S | none | Two inventories exist (Go modules and `bundled-tools.json`); the SBOM must merge them or it is half true | Release assets include one SPDX or CycloneDX file listing every Go module and every bundled tool with its version, license and sha256; a CI step diffs it against `bundled-tools.json` | stub |
| N4 | The release cannot ship a dependency whose license conflicts with GPL-3.0-or-later. **[shipped in 0.12.0]**: CI license gate is live (`docs/license-policy.json`, `internal/release`) | Abacus links third-party Go code and embeds five tools; the 0.10.0 removal of the `bv` dependency (PR #116) shows what a dependency problem found late costs: an engine rewrite and a differential test | S | none | False positives on dual-licensed modules; an allowlist that nobody maintains | CI fails on a fixture module with a disallowed license (a test proves the gate can fail), passes on `main`, and compares `go.mod` and `bundled-tools.json` `license` fields with `THIRD_PARTY_NOTICES.md` | none |
| N5 | A written schema-stability and release-cadence policy. **[doc, unreleased]**: published in `docs/tool-contract.md#contract-stability-policy` and `docs/stability-policy.md` | Clients need to know what may change before 1.0, and the maintainer needs a rule for when to cut a release | S | none | A policy that is not tested decays | **[doc, unreleased]** `docs/tool-contract.md#contract-stability-policy` and `docs/stability-policy.md`, linked from the docs index, README and CONTRIBUTING; PR template checklist added. `docs/` has the policy; the existing contract tests are named as the enforcement and pass; a PR that changes a golden key outside the additive rules fails review by checklist (add to the PR template) | stub |
| N6 | Non-unix builds refuse unsafe actions instead of failing open | `owner_other.go` reports "unknown", so the sidecar owner check passes on a non-unix build [doc, Windows plan] | S | none | Refusing breaks a Windows build that works today by accident; there are no users on it yet | A `GOOS=windows` test shows each `_other.go` seam either implements its guarantee or refuses with a plain message; Doctor says so | [Windows plan](design/2026-11-22-1900-plan-windows-support.md) |
| N7 | Abacus stays fast on a big tracker, and a regression is caught in CI | The graph engine documents bounds at 1,000 and 50,000 issues, but no budget exists for list, tree, search or a TUI frame at 20,000 tasks; one search-performance flake already needed its own fix branch (`fix/search-perf-test-flake`) | M | none | Wall-clock budgets flake on shared runners; use allocation counts and generous ratios, not absolute times | A generated 20,000-task fixture; `go test -bench` budgets for list, tree, search, insights and one TUI frame; CI fails when a benchmark exceeds its budget by 2x on three runs | none |
| N8 | The packaged-archive acceptance test runs on a Mac archive too. **[done in the release-gaps PR]**: `scripts/release-acceptance-macos.sh --signed` runs in the `sign-macos` job before publish, on the runner that job already uses | `docs/release-acceptance.md` covers linux amd64 only; the macOS archives are never run before publishing | S | N1 for the signed case | macOS runner minutes are the costly ones [doc, ci.yml] | The release workflow runs `abacus version` and `status --demo --json` from the darwin-arm64 archive before publishing | [release acceptance](release-acceptance.md) |
| N9 | Good-first-issues and a Discussions or SUPPORT route | The community files exist; there is no visible way in for a new contributor | S | none | Maintenance load on one person | At least five open issues labelled `good first issue`, each with files named and an acceptance check; `SUPPORT.md` or the issue-form `config.yml` points to where questions go | [doc, unreleased] `SUPPORT.md`, Discussions enabled; five issue drafts in `docs/good-first-issues.md` (not yet opened) |

### 3.1 Next go-live slice

The next pre-1.0 readiness slice covers the supported CLI, TUI and the shipping Mac app in `apps/mac`. GitHub listed no open
[milestone](https://github.com/andrew-bierman/abacus/milestones) on 2026-12-10. The v0.21.6 release published four CLI archives,
checksums, an SPDX SBOM, a universal Mac disk image and an appcast. The [tagged release run](https://github.com/andrew-bierman/abacus/actions/runs/48449947814)
records successful signing, notarization and provenance steps. The read-only [SwiftUI prototype](https://github.com/andrew-bierman/abacus/pull/278)
is outside this slice.

[PR #282](https://github.com/andrew-bierman/abacus/pull/282) added the N7 filtering allocation checks to Go CI.
The Mac checks can proceed independently on suitable isolated hosts. Linux checksum checks passed, but
[the Intel attempt](release-acceptance.md#intel-mac-first-launch-acceptance-0216-universal-dmg-2026-12-10)
lacked an Intel Mac. The [keyboard and VoiceOver run](release-acceptance.md#m2-mac-keyboard-and-voiceover-acceptance-2026-12-13-utc)
and [task write](https://github.com/andrew-bierman/abacus/pull/294) also stopped at preflight.
Record each result before clearing its release gate.

| Order | ID | Status | Prerequisite | Evidence |
| --- | --- | --- | --- | --- |
| 1 | N7 | **[code]** Go CI enforces the [20,000-task filtering budgets](scale.md#filtering-allocation-budgets-in-go-ci). | Go CI runner | [The check](../scripts/check-filter-allocs.sh) measures allocations per operation for the task-view filter and TUI filter keystroke against separate ceilings. |
| 2 | M1 | Intel first launch of a published universal image is still **[unverified]**. | Authorized clean Intel Mac and signed release image | Check the published checksum, Gatekeeper approval, stapled ticket and app signature. Launch the app on Intel and confirm that the embedded engine reports the matching version. Record the result in [release acceptance](release-acceptance.md). |
| 3 | M2 | Keyboard and VoiceOver navigation in the released app is still **[unverified]**. | Authorized isolated Mac with interactive accessibility access | Run Welcome, all five tabs, Settings and the review sheet in light and dark. Record keyboard and VoiceOver results by screen and link any release-blocking findings in [release acceptance](release-acceptance.md). |
| 4 | M3 | A real task write from the released app's review sheet through the engine and back into the UI is still **[unverified]**. | Authorized isolated Mac and disposable Beads tracker | Run `LiveTrackerTests`, then create one task through the published app. Match the preview target, persisted task, audit record and next UI read in [release acceptance](release-acceptance.md). |
| 5 | M4 | An installed app completing a signed Sparkle update is still **[unverified]**. **[doc]** Offline delta reconstruction is recorded in the [Sparkle acceptance procedure](release-acceptance.md#sparkle-delta-updates-mac-app). | Authorized isolated Mac and older signed direct-download build | Check the feed and asset checksum, update through the installed app and record before and after app and engine versions. Confirm signature validation and a successful full-image fallback for a feed without an applicable delta. |

| Historical queue | Roadmap IDs | Disposition |
| --- | --- | --- |
| `aba-zdyk` | N3 | **[code]** The [distribution changes](https://github.com/andrew-bierman/abacus/pull/206) merged and v0.21.6 publishes an SPDX SBOM with the bundled tools. |
| `aba-im51` | N5, X2 | **[doc]** The [stability policy](stability-policy.md) is published. **[code]** [PR #288](https://github.com/andrew-bierman/abacus/pull/288) enforces provenance and release tag checks in the updater. |
| `aba-8mir` | N6 | **[doc]** [Platform support](platforms.md) sets Windows scope at WSL2. [PR #289](https://github.com/andrew-bierman/abacus/pull/289) requires platform safeguards and reports their availability in Doctor. |
| `aba-obuq` | Q2, Q3 | **[code]** [Parser fuzz targets and the CI vulnerability scan](https://github.com/andrew-bierman/abacus/pull/250) merged. The 1.0 checklist still asks for coverage of every untrusted-input parser. |
| `aba-54ju` | N8 | **[code]** [PR #291](https://github.com/andrew-bierman/abacus/pull/291) enforces packaged macOS arm64 release acceptance. M1 tracks the Mac app on Intel. |

The historical bead IDs above and the former open IDs `aba-nxm`, `aba-n12a`, `aba-0qnb`, `aba-1f7t` and `aba-r1rg` were
**[unverified]** in the live Abacus rig store on 2026-12-10.

## 4. Next

Roughly the next quarter. Theme: reach more users and give the Mac app a release.

### 4.1 Distribution and install

| ID | Outcome | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| X1 | `brew install abacus` works on macOS and Linux | The channel Mac and Linux developers expect; a formula installs a binary with no quarantine flag, so it does not need N1, but should still verify the sha256 [unverified] | S | A tap repository under `andrew-bierman` (D2); release asset names stay stable | A second place to update each release; automate the formula bump from the release workflow | `brew install andrew-bierman/tap/abacus && abacus version` prints the released version on a clean macOS and a clean Linux container; `brew audit --strict` passes | stub |
| X2 | `abacus update` upgrades in place and verifies the checksum. **[checksum shipped in 0.13.0]**: `abacus update` verifies `SHA256SUMS` and replaces the binary atomically (PR #139); **[attestation verification shipped in the release-gaps PR, verified/tested]**: `abacus update` also verifies the build provenance attestation (Sigstore bundle from the GitHub attestations API, pinned to this repo's release workflow at the release tag; `gh attestation verify` as the fallback when the API cannot answer; `--checksum-only` for releases before 0.14.0, with `--checksum-only` mismatch and malformed attestation JSON tests passing) | The README says "run the installer again", which needs `curl` and `bash`; users on a tap or a package manager should not run it at all | M | N2 (verify attestation as well as checksum); X1 (detect a brew-managed install and refuse, pointing to brew) | The only command that touches the network on purpose, so it must be explicit: no background check, no telemetry. Replacing a running binary; a failed download must leave the old one working | Against a local release server fixture: a tampered archive is refused and the old binary still runs; a good one replaces atomically; `--dry-run` prints the version and URL only; a brew-managed path is refused with advice | stub |
| X3 | `.deb` and `.rpm` packages for Linux | Distro users and CI images | S to M | nfpm or similar; owner decision whether to host a repository (D3) | An apt repository is an operations commitment; start with attached packages only | `dpkg -i` and `rpm -i` on clean containers give a working `abacus version`; the package contains the same sha256 as the archive | stub |
| X4 | Reproducible release builds. **[done in the release-gaps PR]**: whole archives, not only the binary: built twice in different directories they were byte-identical, including the bun-compiled Board CLI; the release workflow rebuilds linux/amd64 and compares; signed macOS files cannot reproduce (`docs/reproducible-builds.md`) | Anyone can rebuild an archive and compare hashes; pairs with N2 | M | N2 | The five bundled tools come from upstream binaries (pinned by sha256); the board CLI is compiled with bun at build time [doc, built-in tools], which did reproduce | Two independent builds of the abacus binary from the same tag give the same sha256 (`-trimpath` is already used [code]); the document lists which parts are not reproducible and why | none |

### 4.2 Mac app

The contract is ready; the work is shipping it. See the stale-status note in section 2.

| ID | Outcome | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| M1 | The Mac app is in the release as a signed, notarized `.dmg` with the abacus helper inside. **[shipped in 0.14.0]**: release job `mac-app` builds signed, notarized and stapled `Abacus-<version>-arm64.dmg` (Apple silicon, PR #144), cask `abacus-app` in the tap; takes effect with the next release; the clean-Mac check below is still open | The README says the app has "no bundled release yet"; the plan promises "one download, no setup" | M | N1, D1, D4 (app name and repo) | The helper unpacks about 250 MB of tools on first run [doc, native clients plan]; each extracted tool must run under hardened runtime, the biggest unknown | Clean Mac, quarantined download: the app opens, shows the `preparing` state, then the demo, with no Gatekeeper dialog; `codesign --verify --deep --strict` passes on the bundle | [native clients plan](design/2026-11-24-plan-native-clients.md) section 11, [mac dmg design](design/2026-12-06-mac-dmg.md) |
| M2 | A visual and accessibility review of every screen | The app README states no window was ever opened by the tests: no light and dark check, no VoiceOver pass, no review of drag, the graph `Canvas` or the confirm sheet's scroll gate | M | none (a person with a Mac) | Findings may reorder everything below | A checklist per screen at three window sizes in light and dark, run with VoiceOver on; every finding is an issue; the README "Not done" list shrinks accordingly | none |
| M3 | One write verified end to end against a disposable tracker | Opt-in [`LiveTrackerTests`](../apps/mac/README.md#build-and-test-headless) cover task creation through the backend. The published-app write still needs evidence. | S | M2 helps | Use a disposable tracker and isolated configuration | Follow the [M3 release gate in §3.1](#31-next-go-live-slice) | none |
| M4 | Updates arrive without a manual download | A Mac app that cannot update is abandoned within a month | M | M1; D5 (Sparkle or manual) | Sparkle adds the app's first network call and an EdDSA key to guard; the plan requires that call to be explicit and only to the release host [doc, native clients plan section 11] | An older signed build offers the next build, verifies its signature, and a build with a bad signature is refused | stub |
| M5 | A menu bar item shows health and what needs attention without opening the window | Agents and queues need glancing, not opening | M | M1 | Always-on polling cost; keep to the existing `agents.changed` and `tasks.changed` notifications | A menu bar extra shows the Doctor dot and counts of stale leases and attention runs; with the window closed, CPU stays near zero for ten minutes (measured) | none |
| M6 | Audit entries say where a write came from (`via`) | The only half of C7 still open; matters once two front ends write | S | none | Additive field | An audit line from the Mac app carries `via: mac`, from the CLI `via: cli`; a golden covers it | native clients plan section 9 |
| M7 | Focus a terminal from the app (workspace actions) | The Mac app can show where an item lives but cannot go there | M | A typed verb in core (second half of C6) | Runs a command on a keypress, so it needs the same gate as every other action | A plan lists the one validated step; apply focuses the pane; no raw argv crosses the boundary | native clients plan |

### 4.3 TUI

| ID | Outcome | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| T1 | Mouse support: click a tab, a row, a column heading; wheel scrolls | Nothing in `internal/tui` enables a mouse today [code, grep] | M | none | Bubble Tea mouse mode steals terminal text selection; keep it opt-in (`--mouse`, or a setting) | Golden tests for click-to-select at 100x32 and 60x24; with the setting off, selection behaves as before | none |
| T2 | User themes (named palettes, a high-contrast one) | Today `auto`, `basic` and `mono` exist for the monitor, and one semantic theme file for the TUI [code, `internal/tui/theme.go`] | M | none | Every color is already backed by a word or glyph so a bad theme cannot hide meaning; keep that guard test green | A theme file changes the palette in the TUI and monitor; the existing "color is additive" tests pass under every shipped theme | none |
| T3 | An accessibility review of the TUI | `NO_COLOR`, glyph redundancy and width-bounded layouts exist; nothing says it was ever tried with a screen reader or a reduced-motion preference | S | none | Terminal screen readers vary; document what was tried and on which terminal | Written results for two screen readers or a stated reason why not; a `--plain` or `ABACUS_PLAIN` mode if the review calls for one | none |
| T4 | Per-view help and a discoverable key list | The `?` overlay exists [code]; each view could show only its own keys first | S | none | Duplicated key tables drift; generate from the key registry | A test fails if a registered key is missing from its view's help | none |
| T5 | Saved filters for Kanban and Board, and cross-session pinning | Saved filters exist for the Tasks list only (`ctrl+s`, `ctrl+o`) [code, docs/tui.md] | S | none | More state files; keep them bounded like the existing ones (`savedfilters_test.go`) | A filter saved on Kanban survives a restart and appears in the picker | none |

### 4.4 Agents

| ID | Outcome | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| A1 | One more harness at a time, only after its file format is verified | The agents doc sets the rule: add a reader when a harness's format is verified. Grok is process-only because its layout is not documented | S each | A real install of the harness to read from | A reader written from third-party guesses lies about state | Each new harness gets a row in the support table, a fixture from an invented session, and the drift test in `harnesses_test.go` passes | [agents](agents.md) |
| A2 | The hook receiver: harness hooks give `source: hook` states, the strongest evidence | Inferred states are shown with `~`; a hook is an announcement, not a guess | L | Plan first; Claude Code and Codex hook formats verified | It edits another tool's settings file. Only through `abacus setup` with the diff shown, the usual gate, an audit entry and a one-entry undo; a file in the state dir at mode 0600, size-capped | The design in [agents.md "Later"](agents.md) becomes a plan doc; then a fixture hook run produces a `hook` state in the report with no change to any harness config until confirmed | agents.md "Later: a hook receiver" |
| A3 | Token cost per agent and per day, as an estimate | Tokens are already read for Claude Code, Codex, OpenCode and pi [code]; cost is what people ask next | M | A price table | Prices change and differ by plan; show tokens always and cost only as an estimate with its source and date; never invent a price for an unknown model | A report field `cost_estimate` that is absent, never zero, when the model has no listed price; the price table has a test for staleness (date in file) | none |
| A4 | A rate-limit forecast ("at this pace the 5 hour window runs out at 14:20") | Rate-limit gauges and reset times exist [code]; the forecast is the useful number | S to M | A3 not needed | A wrong forecast is worse than none; require a minimum sample and say "unknown" otherwise | Unit tests over recorded token series produce the expected time and refuse with fewer than N samples | none |

### 4.5 Tasks

| ID | Outcome | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| K1 | Export the task list as JSON, CSV or Markdown | Reading is already free: the snapshot is one `bd export` [doc, tasks plan KTD1] | S | none | CSV injection (cells beginning with `=`); sanitize at the one door | `abacus tasks export --format csv` on the demo matches a golden and neutralizes a hostile title | none |
| K2 | Bulk by query, with a preview and a cap | Bulk today needs explicit ids, at most 25 | M | none | A broad query could touch the whole tracker; the plan must show the count and refuse above a cap without a flag | A query matching 40 tasks is refused with the count; with the explicit flag it plans in batches of 25 and audits each | tool contract |
| K3 | Dependency editing that shows the cycle before you confirm | `dep add` and `remove` exist; the TUI checks the blocker against the whole tracker before planning [code, docs/tui.md] | S | none | Graph engine bounds above 50,000 issues | The plan screen names the cycle the new edge would create, and refuses it | none |
| K4 | Timeline and burndown views | People ask "are we on track" | M | A verified source of closed-at timestamps in the export [unverified] | If the export lacks them, this needs `history` reads per task and can be slow at 20k tasks | A report over the demo tracker with a golden; at 20,000 tasks it stays inside the N7 budget | none |
| G1 | Global view: every workspace's tasks in one list, and abacus config at project and global level | Beads trackers are per repository; the owner wants one cumulative view and the same two levels for abacus and its tools | L | none | Reading outside the chosen folders; ids colliding across trackers; a repo's own config widening a scan | `abacus tasks list --all --root DIR` over several throwaway trackers shows every task with `workspace:id`; `config set --project` is refused for global-only keys | [plan](design/2026-12-07-plan-global-view.md) |

### 4.6 Board and queues

| ID | Outcome | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| B1 | Board credentials in the Mac app through the Keychain | A Finder-launched app has no shell environment, so a `BOARD_TOKEN` cannot reach it [doc, native clients plan section 2.3 and 8] | M | M1 | Secrets must never appear in logs, argv or audit | A token stored in the Keychain reaches the helper through a pipe or a file descriptor; a test greps logs and audit for it and finds nothing | native clients plan section 8 |
| B2 | Queue actions (retry, cancel) behind the gate | Queues are read-only; the attention list is where users want to act | L | Lambe exposes a verb for it [unverified]; plan first | Starts or stops agent runs, the highest-impact write in the product | Not accepted until a plan doc names the verbs, the guard against a changed run, and a fake-Lambe test for each | none |
| B3 | Lease actions (release a stale lease) behind the gate | Stale leases are shown and cannot be cleared from the cockpit | M | beads-lease exposes a verb [unverified] | A wrong release steals work from a live agent; require the stale proof in the plan | Plan shows holder, expiry, and last heartbeat; apply refuses if the lease changed | none |

### 4.7 Quality, security, observability, docs

| ID | Outcome | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Q1 | One threat-model document | The pieces exist: [built-in tools](built-in-tools.md) has a "Threat model, honestly" section and `SECURITY.md` lists scope, but nothing covers serve, the write gate, session-file readers and the Mac app together | S | none | Overclaiming; keep the "same user is out of scope" honesty | A single doc with assets, trust boundaries, attacker types and what is explicitly out of scope; `SECURITY.md` links it | [doc, unreleased] `docs/threat-model.md` |
| Q2 | Fuzzing the parsers that read untrusted input | One fuzz target exists (`FuzzSnippetAround`) [code]. Untrusted text enters through serve lines, the query language, the `bd` export, and the Claude, Codex, Gemini, Copilot and Qwen session readers | M | none | Fuzz minutes on hosted CI; run short targets per PR and long ones on a schedule, or locally | Native Go fuzz targets for serve line framing, query parse, export parse and each session reader, each with a checked-in seed corpus; a scheduled run files nothing silently | none |
| Q3 | Vulnerability scanning in CI | Dependabot opens bumps; nothing checks for known vulnerabilities in the built binary | S | none | Noise; fail only on reachable findings | `govulncheck` runs in the test job or on a schedule; a seeded vulnerable version fails it in a throwaway branch | [code, unreleased] weekly workflow plus release dry run, `SECURITY.md`; the seeded-failure check is not done |
| Q4 | A dependency policy | Weekly Go bumps capped at three open PRs, monthly Actions bumps pinned by SHA [code]; the rule for adding a dependency, and for the bundled tools, is not written down | S | N4 | Policy theatre | A short doc: who may add a dependency, license rule from N4, how pins are refreshed (`scripts/update-bundled-tools.sh`) | [doc, unreleased] `docs/dependency-policy.md` |
| Q5 | A flaky-test policy | There is evidence of flakes (`fix/search-perf-test-flake`) and of macOS runner cost | S | none | none | Written rule: a flake is quarantined within a day with an issue, never retried silently, and a test that was quarantined twice is rewritten or deleted | [doc, unreleased] `CONTRIBUTING.md`, "Flaky tests" |
| Q6 | CI cost visibility | The Mac job is path-filtered and Turborepo caches locally; there is no number for minutes per pull request | S | none | none | A weekly figure (from the Actions usage API) in the maintainer notes, and a budget line in the release checklist | none |
| O1 | Optional OpenTelemetry export of Abacus's own behavior (never of task content) | Anyone running Abacus as a long-lived `serve` process wants to see request rates and errors | M | Q1 first, because it is a privacy surface | Telemetry is off by default and sends nothing unless configured; spans carry method names and durations only, never task text, argv, or paths | With no endpoint set, a network trace shows zero connections; with one set, a fake collector receives method, duration and code, and a test greps the payload for demo task titles and finds none | none |
| O2 | `serve` health and counters over the existing protocol | A client cannot ask "how busy are you" today beyond `busy` answers and `engine.degraded` | S | none | Additive method; protocol version stays 1 | A `stats` method returns in-flight, queued and rejected counts; added to the schema drift tests and the Mac app's transcripts | [serve protocol](serve-protocol.md) |
| W1 | A landing page on GitHub Pages | The README is the only front door | S | none | A second place to keep in step; build it from `docs/` and the README images | The page builds in CI from the repository, links the install commands (Homebrew CLI/cask, Amber plugin) and the demo, validates HTML/assets/links with no third-party scripts | [code] `docs/site/`, `scripts/build-pages.sh`, `scripts/check-pages.py`, `.github/workflows/pages.yml`, `make check-pages`; live at <https://andrew-bierman.github.io/abacus/> (#347) |
| W2 | A demo gallery: recorded terminal sessions | The README has still images from `make screenshots` (termshot, 0.9.0) [code]; motion shows the TUI better | S | none | Recordings go stale; generate them from `--demo` with a script, like the screenshots | `make recordings` regenerates every clip from demo data in an isolated HOME; a CI job fails if a clip references a key that no longer exists | none |

## 5. Later

Real options, deliberately not scheduled. Each needs the owner to want it first.

| ID | Outcome | Why it matters | Size | Depends on | Risks | Acceptance check | Plan |
| --- | --- | --- | --- | --- | --- | --- | --- |
| L1 | Windows: a native `abacus.exe` for the TUI, CLI and Mac-free clients | Many agent users are on Windows; WSL already runs the Linux archive, so "supported" may be met by documenting WSL (the plan's open question 1) | L | N6; D6 (is Windows a goal); upstream `windows-amd64` assets for `bd`, Lambe, beads-lease, the Board CLI and abtop; none is pinned today (`bundled-tools.json` has four platforms) | Lambe supervises agents, so its platform story decides whether Queues can exist on Windows at all; the TUI library's behavior on conhost versus Windows Terminal is unverified | Doctor, setup and the TUI run on a real Windows terminal in CI on `windows-latest`; the zip passes the packaged-demo test | Windows plan |
| L2 | winget and scoop manifests | Windows install channels | S | L1 | Hosting a bucket | `winget install` and `scoop install` give a working `abacus version` on a clean Windows | stub |
| L3 | A web portal: read-only first (`abacus web`, loopback, bearer token), writes last | Gives Linux and Windows users a GUI without a toolkit; the one UI that every platform already has | L | Tasks plan W1 to W3 [doc]; Q1; a security review before any write | A browser is the largest attack surface the product would have; no write route until W3 and only through the same single-use gate with a CSRF header | W1 serves the CLI's JSON on `127.0.0.1` only, refuses without the token, and has a test that no route accepts a write | [tasks plan "Web portal"](design/2026-11-23-feat-tasks-workspace-plan.md) |
| L4 | A native Linux client (GTK or Qt) over the same schema | The alternative to L3 for Linux | L | D7 (web or native) | Maturity of Swift on GTK is unverified [doc, native clients plan section 10]; only one of L3 and L4 is worth doing first | Decided in a plan doc before any code | native clients plan section 10 |
| L5 | A tracker other than Beads: read-only importers first (GitHub Issues, Linear), a native file tracker last | Today every Tasks view is built on `bd --readonly export` | L | D8; a provider seam in `internal/core` that does not leak bd shapes | Doubles the contract surface; every write verb has a bd allowlist today | A plan doc answers which trackers, read-only or not, and what happens to the 25-task bulk guard; no code before it | none |
| L6 | Task import (create many tasks from a file) | Pairs with K1 | M | K1, K2 | Goes through the bulk gate; cap of 25 stays | Importing a 60-line file produces three audited batches and a skipped-lines report | none |
| L7 | Mac app on the Mac App Store | Reach | L | D5 | The App Sandbox forbids running the extracted helper tools and arbitrary file access to trackers [doc, native clients plan section 8] and Sparkle self-updates; tracked in [#337](https://github.com/andrew-bierman/abacus/issues/337) | A plan proves the helper can run sandboxed without Sparkle, or #337 is closed as Developer ID only | [doc] [platforms.md#mac-app-distribution-developer-id-only](platforms.md#mac-app-distribution-developer-id-only) (scoped to Developer ID only; [#337](https://github.com/andrew-bierman/abacus/issues/337)) |
| L8 | iOS or iPad companion | Check on agents from a phone | L | L3 or a hosted relay | Needs a network path, which Abacus refuses by design today | Closed unless the owner reverses the no-network-port rule | none |

## 6. Not doing

Each item is either an existing documented decision or a proposed one marked as such.

| Not doing | Why | Evidence |
| --- | --- | --- |
| Delete or undo for tasks | `bd` has no undo; `close` with a reason retires a task | [tasks plan Q3](design/2026-11-23-feat-tasks-workspace-plan.md) [doc], native clients plan non-goals |
| A fully routed whole-graph drawing | Stops being legible between 60 and 120 columns once edges cross | tasks plan Q2 [doc] |
| A derived "Blocked" Kanban column | A card move must write something; the column is the stored status | tasks plan Q4 [doc] |
| Serving on a non-loopback address; any network port for `serve` | The protocol is stdio only; a port is attack surface | native clients plan non-goals [doc], [serve protocol](serve-protocol.md) |
| FFI between Swift and Go; a web view or Electron shell; a cross-platform GUI toolkit | One contract over a pipe is simpler to verify | native clients plan non-goals [doc] |
| Running a harness's `command` from the Agents tab | Abacus shows the line to copy; it never runs it | [agents.md](agents.md) [doc] |
| Editing any harness configuration without a plan, diff, confirm and undo | The hook receiver (A2) is allowed only through that path | agents.md "Later" [doc] |
| Telemetry that is on by default, or any background network call | Breaks "nothing is fetched at run time" | built-in tools [doc]; proposal for the policy |
| A silent or background updater | Same | proposal |
| A second Agents-like domain | Two reports for the same agents would disagree | agents.md "Why one Agents domain" [doc] |
| Showing tool names in tab bodies | Wording rule | 0.9.0 [code] |

## Known gaps (0.16.0)

Product gaps found while shipping 0.12 to 0.16, stated plainly. "Unverified" means shipped on tests, CI and reading code, never seen working end to end.

| # | Gap | Kind | Severity |
| --- | --- | --- | --- |
| G2 | ~~The Mac app's 0.16.0 layouts and first-run welcome have not been seen on a clean Mac, and the `.dmg` has not been opened on one~~ Closed 2026-12-07 for what could be seen: the 0.18.0 `.dmg` was opened on a clean Mac (checksum, Gatekeeper `accepted` as Notarized Developer ID, stapled ticket), and its first-run welcome was seen offering to create a workspace where projects already had trackers, which was fixed ([#204](https://github.com/andrew-bierman/abacus/pull/204)). Steps and findings: [release acceptance](release-acceptance.md). Residual: the tab-by-tab tour, Settings, Updates and the review sheet were not seen in the released app (no Accessibility on the test Mac), and the universal `.dmg` has not been opened on an Intel Mac | verified | high |
| G3 | ~~The all-workspaces view has only run on throwaway trackers and demo data; scale beyond about 200 trackers is unmeasured~~ Closed 2026-12-07: measured at 50, 200 and 1,000 real trackers; the 200-tracker cap and the 2 minute all-or-nothing read are gone; warm reads of 1,000 take under 2 s, a first read is resumable ([scale](scale.md)). Residual: no first read on an idle machine was timed; server-mode trackers have no change fingerprint | verified | high |
| G4 | ~~Rex tab status (OSC 7501) never seen; `rex -S` and `ssh://` untested~~ Closed 2026-12-07: blocked and working seen from the real binary on Rex 0.1.0-preview.25 and 1.0.1, drawn by Rex.app (see `docs/tool-contract.md`, "Program status"); `-S` to a remote host and the layout on it verified. Residual: `idle` only from a hand-written sequence; `rex layout` prints an empty `plan_digest` | verified | medium |
| G7 | ~~The Mac app has no setup step to pick a folder of projects and no workspace column in All workspaces; users set `roots` by command~~ Closed 2026-12-07: the Welcome finds projects and saves `roots` through a plain-language review sheet, Settings has a Projects row ([#204](https://github.com/andrew-bierman/abacus/pull/204)); All workspaces has a Project column, a Project picker and project on Board cards ([#207](https://github.com/andrew-bierman/abacus/pull/207)). Seen on a clean Mac with real `bd` projects; the picker and the review sheet could not be clicked there (no Accessibility), so filtering is covered by a unit test and the sheet by tests | verified | medium |
| G12 | ~~bd, Board, abtop have no verified project/global scope support or machine-wide listing~~ Closed: every row run against the real tools, Queues now merges every live daemon ([scope matrix](design/2026-12-09-subtool-scope-matrix.md#verified-2026-12-07-every-row-run-two-throwaway-projects)) | verified | medium |

**Closed.** G5 (TUI mouse unit-tested only): `TestTUIMouseInARealTerminal` (`cmd/abacus/tui_pty_test.go`) runs the built `abacus tui --demo` in tmux on a private socket, sends real SGR mouse reports (tab click, wheel, row click, heading click) and reads the screen back; it found and fixed a real bug (row and heading clicks in the ASCII theme). G6 (no TUI first-run screen or demo switch): the first-run screen (`internal/tui/welcome.go`, `:welcome`) and the in-app demo switch (`ctrl+d`, `:demo`, `:live`; `internal/tui/session.go`), with goldens and tests; see `docs/tui.md` "First run".

Closed (release-gaps PR): **G8** the SBOM lists every module compiled into the Go tools and every package in the Board CLI's lockfile (`scripts/tool-deps.sh`, `docs/built-in-tools.md`; abtop, a Rust binary with no readable build info, is listed as a tool only). **G9** archives are reproducible (`docs/reproducible-builds.md`, checked in the release workflow); the Mac app is universal (`Abacus-<version>-universal.dmg`, Intel included); Windows is decided in `docs/platforms.md`: WSL2, not a native build. **G10** `abacus update` verifies the build attestation (`--checksum-only` for releases before 0.14.0). **G11** the macOS acceptance script runs in the `sign-macos` job before publish (`docs/release-acceptance.md`). Evidence is in the PR and the CHANGELOG entry; the first release with the universal app and the new checks is the next one.

## 7. Decisions needed from the owner

**Decided 2026-12-04:** D2 to D12 take the recommendation in the right-hand column. Distribution is a Homebrew tap (X1) plus the existing `curl | bash` installer; D13 is deprioritized by the owner (below). D1 is settled by the signing work (v0.12.1).

| # | Decision | Blocks | Recommendation |
| --- | --- | --- | --- |
| D1 | Apple Developer account, identity, who holds the certificates | N1, M1, M4 | Use the existing membership if there is one; keep the key off CI where possible; use an App Store Connect API key for notarization |
| D2 | Create `andrew-bierman/homebrew-tap`? | X1 | Yes; a formula first, a cask when the `.dmg` exists |
| D3 | Will you host an apt or rpm repository, or only attach packages to releases? | X3 | Attach packages only |
| D4 | App name and repository for the Mac app, and whether it stays public in this monorepo | M1 | Keep it in `apps/mac`; read the name from the brand constant |
| D5 | Update channel for the Mac app (Sparkle or manual) and direct download versus the App Store | M4, L7 | Direct download, Sparkle, no App Store |
| D6 | Is Windows a goal, native or WSL-only? | L1, L2, N6 scope | Document WSL now; decide native after N6 and an upstream check. **Decided in the release-gaps PR: WSL2 only**; see `docs/platforms.md` |
| D7 | Linux GUI: web portal or native? | L3, L4 | Web portal, read-only, after Q1 |
| D8 | Is a tracker other than Beads wanted? | L5 | Not before 1.0 |
| D9 | Release cadence: time-based or when-ready | N5 | Monthly minor, patch as needed, until 1.0 |
| D10 | Is the license policy "GPL-3.0-or-later compatible only", and are weak-copyleft and Apache-2.0 tools (the Board CLI) accepted? | N4 | Compatible only; the allowlist is the file the CI reads |
| D11 | Telemetry: allowed as an opt-in export (O1) at all? | O1 | Yes, opt-in, no task content |
| D12 | First public Mac release: read-only or with writes | M1 | With writes; the confirm sheet and the gate are already built [code] |
| D13 | The Board CLI is compiled with bun, whose JavaScript engine is LGPL; a hosted asset is the source of a pinned tool. The assessment asked for a legal reading and none is recorded | N4 | **Deprioritized by owner, 2026-12-08: no legal reading needed now; revisit only if a distributor or user asks.** The facts stay in `built-in-tools.md` [doc, board bundling assessment \"Owner decisions needed\"] |

## 8. 1.0 checklist

Abacus is pre-1.0: minor versions may change behavior [CHANGELOG]. 1.0 means a promise, so each line below is testable.

- [ ] **Contract.** **[doc]** The [stability policy](stability-policy.md) is published (N5). Verify the additive-only history across at least two releases and check schema and golden coverage for every report and serve method. The policy requires a version bump and one release of overlap for removals.
- [ ] **Distribution.** **[code]** The v0.21.6 release run signed and notarized the macOS archives (N1), generated provenance (N2) and published the merged SPDX SBOM (N3). The updater checks the checksum and attestation (X2). **[doc]** The [Homebrew formula and cask](../README.md#install) are documented (X1). Record clean Homebrew installs on macOS and Linux and verify each archive against its published provenance.
- [ ] **Safety.** **[doc]** The [threat model](threat-model.md) is published (Q1). **[code]** Parser fuzz targets exist, and `govulncheck` runs in CI (Q2, Q3). Confirm fuzz coverage for every untrusted-input parser and capture the green scan for the release candidate. Windows scope is WSL2 (D6).
- [ ] **Licensing.** The license gate is in CI and green (N4 — shipped in `0.12.0`); `THIRD_PARTY_NOTICES.md` matches the binary; D10 answered.
- [ ] **Quality.** **[code]** The release workflow runs the signed macOS CLI archive smoke test (N8), and [contributing guidance](../CONTRIBUTING.md#flaky-tests) covers flaky tests (Q5). CI enforces the [N7 allocation budget in §3.1](#31-next-go-live-slice).
- [ ] **Mac app.** **[code]** A signed universal disk image and Sparkle appcast are published. **[unverified]** Record clean Intel first launch (M1), the interactive accessibility tour (M2), a real write through the review sheet (M3) and an installed-app update (M4). Otherwise label the app beta and exclude it from the 1.0 promise.
- [ ] **Docs.** README, `docs/` and the landing page agree (W1); every command in `abacus --help` has a documented JSON shape or says it has none.
- [ ] **Community.** Good-first-issues exist (N9); the security reporting path has been exercised once with a test report.
- [ ] **Cadence.** At least three consecutive releases cut on the policy's schedule with no hot-fix patch.
- [x] **Decision on Windows.** **[doc]** [WSL2 is the Windows route](platforms.md) (D6).

## 9. How this roadmap was checked

Facts came from the README, the CHANGELOG (0.1.0 to 0.14.0), every file in `docs/` and `docs/design/`, `apps/mac/README.md`,
`bundled-tools.json`, `.github/`, the `internal/` package list, `abacus --help`, and `grep` for TODO, FIXME, fuzz targets and mouse handling.
`GOOS=windows go build ./cmd/abacus` with `CGO_ENABLED=0` still succeeds. Nothing was run against a real tracker, hub or board, and no
Mac window was opened. Every link and path in this file was checked by a script before the pull request was opened.
