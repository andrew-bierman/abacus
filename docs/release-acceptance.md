# Local release demo acceptance

On Linux amd64, point this opt-in test at an existing trusted Abacus release
archive and its `SHA256SUMS`. It verifies the checksum entry for that archive
before extracting the binary, checks `status --demo --json` for `demo: true`,
and waits for the Board fixture to render in a private PTY before sending `q`
and checking for exit status 0. Both commands use an isolated home and XDG
directories. The TUI has a ten-second deadline.

From the repository root, set the paths to your local artifacts. The test uses
`sha256sum`, `tar`, `stty`, `timeout`, and util-linux `script`.

```sh
mkdir -p "$HOME/.cache/abacus-release-acceptance/tmp"
TMPDIR="$HOME/.cache/abacus-release-acceptance/tmp" \
  ABACUS_RELEASE_ARCHIVE=/path/to/out/abacus_VERSION_linux_amd64.tar.gz \
  ABACUS_RELEASE_SHA256SUMS=/path/to/out/SHA256SUMS \
  go test ./internal/release -run '^TestPackagedDemo$' -count=1 -v
```

The default Go suite skips this test when both environment variables are unset.
The check uses demo fixtures and reads an existing archive from disk.

## linux/arm64 archive

The release workflow checks `abacus_VERSION_linux_arm64.tar.gz` on a native arm
runner (`ubuntu-24.04-arm`) before publishing: it runs `version` and
`doctor --json` from an isolated HOME and requires every built-in tool to be
verified. A failed check blocks the release. To reproduce on an arm64 Linux box,
from a directory holding the archive:

```sh
VERSION=0.11.0
work="$(mktemp -d)"; mkdir -p "$work/home"
tar -xzf "abacus_${VERSION}_linux_arm64.tar.gz" -C "$work"
bin="$(find "$work" -type f -name abacus -perm -u+x | head -n1)"
export HOME="$work/home" XDG_STATE_HOME="$work/state" XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data"
"$bin" version | grep -qF "$VERSION" && uname -m
"$bin" doctor --json > "$work/doctor.json" || true
jq -e '[.. | objects | select(has("verified") and has("total") and has("embedded"))][0]
       | .embedded == true and .total >= 5 and .verified == .total and ((.unusable // []) | length == 0)' \
  "$work/doctor.json"
```

The amd64 opt-in test above is unchanged.

## darwin/arm64 archive

The release workflow runs this headless check in the native arm64
`sign-macos` job after signing and verification and before uploading the signed
archives. It selects `signed/abacus_<version>_darwin_arm64.tar.gz` from the same
run and computes a checksum file for that exact archive. The publish job
generates the release's final `SHA256SUMS` later.

The helper verifies the checksum and extracts the archive into temporary
storage. It runs `<archive-stem>/abacus` from a private working directory with
a private home and XDG config, data, state, and cache directories.

- `abacus version` must exit with code 0. Its first line must be exactly
  `abacus <version>`, with the version taken from the archive name.
- `abacus status --demo --json` must exit with code 0 and print one UTF-8
  JSON object whose top-level `demo` field is the boolean `true`.
- `abacus doctor --json` must report all bundled tools verified. With
  `--signed`, `codesign --verify --strict` must also pass. The helper prints
  the `spctl --assess` result for information.

A failed check fails `sign-macos` and blocks publication. The workflow skips
signing and this check when macOS signing secrets are absent.

To reproduce from the repository root on Apple silicon, use a published
signed release and download both files from the same tag. The helper needs
`shasum`, `tar`, `python3`, and `jq`, plus `codesign` and `spctl` in signed mode.

```sh
version=0.15.0
archive="abacus_${version}_darwin_arm64.tar.gz"
download=$(mktemp -d)
test "$(uname -m)" = arm64 &&
  gh release download "v$version" -R andrew-bierman/abacus \
    -p "$archive" -p SHA256SUMS -D "$download" &&
  scripts/release-acceptance-macos.sh "$download/$archive" "$download/SHA256SUMS" --signed
```

## Sparkle delta updates (Mac app)

The release's `appcast` job builds `Abacus<new>-<old>.delta` files from the last three earlier releases (see "The Mac app's
update feed" in docs/development.md); `publish` sums them in `SHA256SUMS`, attests them with the dmg and `appcast.xml`, and
attaches them. Check a published release `vX.Y.Z` (replace `OLD` with an earlier release that should have a delta):

1. Feed and assets: `gh release download vX.Y.Z -R andrew-bierman/abacus -p appcast.xml -p '*.delta' -p 'Abacus-X.Y.Z-universal.dmg' -p SHA256SUMS -D "$d"`,
   then `scripts/verify-appcast.sh "$d/appcast.xml" X.Y.Z --assets "$d" --check-urls`. Expect `appcast ok: ... N deltas (from ...)` with
   N up to 3 and no warning; a `no delta updates` warning means every update to this release is a full download (look for the
   `no Sparkle deltas` annotation on the release run for why).
2. Checksums and provenance: `(cd "$d" && shasum -a 256 -c --ignore-missing SHA256SUMS)` covers the dmg and every delta;
   `gh attestation verify "$d"/Abacus<X.Y.Z>-OLD.delta -R andrew-bierman/abacus` for each delta, the dmg and `appcast.xml`.
3. Apply, on a Mac, from the old release's image: mount `Abacus-OLD-universal.dmg` and `Abacus-X.Y.Z-universal.dmg` read-only, copy
   the old `Abacus.app` out, and run `BinaryDelta apply OLD.app NEW.app "$d"/Abacus<X.Y.Z>-OLD.delta` (from the pinned Sparkle
   package, `apps/mac/.build/artifacts/sparkle/Sparkle/bin`). Expect `diff -r` against the new image's app to be empty,
   `codesign --verify --deep --strict` to pass and `spctl -a -t exec -vv` to say `accepted` with the Developer ID origin.
4. Sparkle verifies each delta's signature and the applied result against the app's `SUPublicEDKey`, and falls back to the full
   image if either fails, so a bad delta costs bandwidth, not an update.

Measured with the real 0.21.5 and 0.21.6 images: the delta is 464,862 bytes and applying it reproduces 0.21.6 exactly
(`docs/design/2026-12-09-smaller-mac-downloads.md`).

## Clean-Mac acceptance of the Mac app (0.18.0 arm64 `.dmg`), 2026-12-07

Run on the Mac mini (macOS 27.0.1, arm64) with an empty `HOME`, to see the released app as a first-time user does. The GUI was driven only on the mini, never on a working laptop.

Repeat it like this (replace the version):

1. Download the release asset and its `SHA256SUMS`, then check the sum: `gh release download v0.18.0 -p 'Abacus-0.18.0-arm64.dmg' -p SHA256SUMS && shasum -a 256 -c --ignore-missing SHA256SUMS`.
2. Gatekeeper and notarization: `spctl -a -t open --context context:primary-signature -v Abacus-0.18.0-arm64.dmg` (expect `accepted`, `source=Notarized Developer ID`), `xcrun stapler validate Abacus-0.18.0-arm64.dmg` (expect `The validate action worked!`), `codesign -dvv Abacus-0.18.0-arm64.dmg` (expect `Notarization Ticket=stapled`).
3. `hdiutil attach` the image and copy `Abacus.app` to `~/Applications`. Run the same `spctl -a -t exec -vv` and `codesign --verify --deep --strict` on the app.
4. Make an empty home and fake projects with the real `bd` (`bd init` in each of a few folders under `$HOME/Code`, then `bd create` a few tasks).
5. Launch with the home isolated: `open -n --env HOME=$H --env XDG_CONFIG_HOME=$H/.config --env XDG_DATA_HOME=$H/.local/share --env XDG_STATE_HOME=$H/.local/state ~/Applications/Abacus.app`.
6. Capture the window, not the screen: `screencapture -x -o -l <window id>`. Take the screenshots for the welcome screen, each tab, Settings, Updates and demo data.
7. Quit the app and stop any `dolt` or `bd` servers the fake projects started (`pgrep -f "$H"`).

### What was seen

- The `.dmg` checksum matched `SHA256SUMS`. `spctl` said `accepted`, `source=Notarized Developer ID`, origin `Developer ID Application: Bierman Collective LLC (666HGMV2LU)`. `stapler validate` worked and `codesign` reported `Notarization Ticket=stapled`.
- The released app's welcome screen with a clean home and projects present offered to create a workspace instead of finding the projects that already had trackers. That was a real bug and was fixed in #204 (Welcome is now global-first).
- With the fixed build on the same clean home, the welcome screen showed the found-projects list and the none-found choices, saving the folder opened All workspaces with every project, and the Doctor label no longer wrapped. The first-run footer wrongly said the tracker could not be checked; that is fixed too.

### What was not seen

- Input could not be driven on the mini because it has no Accessibility permission for the automation helper, so clicks and keystrokes did nothing. The tab-by-tab tour (Board, Tasks, Leases, Queues, Agents), Settings, Updates and the review sheet were therefore not seen in the released app. Window captures taken during the tour all showed the welcome screen and were discarded.
- To see a screen without clicking, the app now takes `--section <tab>` and `--all-workspaces` launch arguments; use them for steps 5 and 6 when Accessibility is unavailable. Grant Accessibility on the mini once and the full tour can be repeated.
- The universal `.dmg` that replaces the arm64 one from 0.19.0 was not opened on an Intel Mac.

## Intel Mac first-launch acceptance (0.21.6 universal DMG), 2026-12-10

Intel first-launch acceptance is open. No authorized Intel Mac with a clean GUI
test account or operator results were available for this attempt. The checksum
check below ran on the Linux x86_64 implementation host.

Selected [v0.21.6](https://github.com/andrew-bierman/abacus/releases/tag/v0.21.6), the current published
release with a signed universal image on the date above.
[Universal DMG](https://github.com/andrew-bierman/abacus/releases/download/v0.21.6/Abacus-0.21.6-universal.dmg) ·
[SHA256SUMS](https://github.com/andrew-bierman/abacus/releases/download/v0.21.6/SHA256SUMS)

| Check | Result |
| --- | --- |
| Intel host and OS | Pending. CPU architecture, CPU model, and supported macOS version require the Intel test host. |
| Same-release image checksum | Passed on Linux. `SHA256SUMS` contains one exact entry and `shasum -a 256 -c --ignore-missing SHA256SUMS` returned `Abacus-0.21.6-universal.dmg: OK`. Repeat on the Intel host. |
| DMG Gatekeeper assessment and stapled ticket | Skipped. `spctl` and `xcrun stapler` require the macOS test host. |
| Read-only mount, app copy, and strict deep signature verification | Skipped. These require the macOS test host and passing Gatekeeper and stapled ticket checks. |
| First visible window in the clean account with isolated HOME and XDG directories | Skipped. Welcome or the demo still needs to be observed on the Intel host after the installed app passes signature verification. |
| Installed app version and bundled `abacus version` | Pending. Both versions must match `0.21.6`, and the helper must exit with status 0 in the isolated environment. No installed version or helper output was observed. |
| Quit app and detach image | Skipped. The run never started the app or mounted the image. |

Intel host confirmation, package acceptance, and first launch (REQ-001 through
REQ-003) remain open. M1 also requires green applicable CI and the merged
evidence PR URL and merge SHA (REQ-005).

## M2 Mac accessibility acceptance (0.21.6 universal DMG), 2026-12-12

**Readiness remains open.** The released image matched its published checksum on
Linux x86_64. Mac package verification and the interactive tour require an
authorized isolated graphical Mac session with working keyboard input and
VoiceOver.

This run used [Abacus v0.21.6](https://github.com/andrew-bierman/abacus/releases/tag/v0.21.6).
[Universal DMG](https://github.com/andrew-bierman/abacus/releases/download/v0.21.6/Abacus-0.21.6-universal.dmg) ·
[Same-release SHA256SUMS](https://github.com/andrew-bierman/abacus/releases/download/v0.21.6/SHA256SUMS)

| Setup check | Result |
| --- | --- |
| Published image checksum | Pass on Linux. The manifest had one entry for `Abacus-0.21.6-universal.dmg` and `shasum -a 256 -c DMG.SHA256` returned `OK`. SHA-256: `5e2b1b5bdc6ef8b317a8b9f8cf9ad6b00da803557c676caee1cd782435dc8be3`. |
| Mac test session | Blocked. The Rex connection to Andrew’s Mac mini timed out. The worker had no other authorized isolated Mac session with keyboard and VoiceOver access. |
| macOS version, native hardware architecture, and Rosetta status | Pending Mac preflight. |
| Image Gatekeeper assessment, stapled ticket, and signature details | Blocked. `spctl`, `xcrun stapler validate`, and `codesign -dvv` require the Mac test session. |
| Read-only mount, app copy, Gatekeeper, and strict deep signature verification | Blocked. These checks require a Mac and successful image verification. |
| Installed app and bundled helper versions | Blocked pending installation and verification. |
| Disk-backed test profile, clean Welcome state, and fixtures | The download and checksum check used disk-backed Linux scratch. The isolated Mac home, XDG directories, app preferences, window and engine state, empty helper override, and disposable fixtures await setup. |
| Keyboard navigation and VoiceOver input and activation | Blocked pending a working graphical session. No Mac input settings or control announcements were observed. |

### Navigation and review matrix

All 32 combinations are blocked at session preflight. The routes identify the
checks that still need an interactive run. Focus order and visibility,
keyboard activation, VoiceOver names and states, and entry and exit results
are unobserved throughout.

| View | Route or representative action | Light keyboard | Dark keyboard | Light VoiceOver | Dark VoiceOver |
| --- | --- | --- | --- | --- | --- |
| Welcome | From clean first-run state, inspect the project or empty-state choices, then activate Try demo data and verify that the demo opens. | Blocked | Blocked | Blocked | Blocked |
| Board | Read a demo thread and reach New Post or Reply. | Blocked | Blocked | Blocked | Blocked |
| Tasks | Select a task and use a filter or open the inspector. | Blocked | Blocked | Blocked | Blocked |
| Leases | Traverse rows and read the resource, state, and holder. | Blocked | Blocked | Blocked | Blocked |
| Queues | Read a queue item, run state, or attention message. | Blocked | Blocked | Blocked | Blocked |
| Agents | Select an agent and read its state and inspector. | Blocked | Blocked | Blocked | Blocked |
| Settings | Reach General and Diagnostics and operate a representative control. | Blocked | Blocked | Blocked | Blocked |
| Review sheet | Read the plan, reach the end, confirm or cancel, and check where focus returns. | Blocked | Blocked | Blocked | Blocked |

### Apply gate

For each applicable route, the keyboard and VoiceOver checks in both
appearances are blocked by the same session preflight. Each check needs a
fresh eligible plan with the end initially offscreen. The session still needs
to establish the Apply state before and after reaching the end and verify the
result against the selected fixture.

| Origin | Review action | Apply before reaching the end | Apply after reaching the end | Fixture result |
| --- | --- | --- | --- | --- |
| Welcome | Review Show all of them using isolated discovered projects. | Blocked | Blocked | Pending verification of the isolated project roots and fixture task records. |
| Board | Review a new post or reply in demo. | Blocked | Blocked | Pending verification of demo refusal and unchanged demo data. |
| Tasks | Review a change or New Task in a single disposable tracker. | Blocked | Blocked | Pending verification of the intended fixture-only change. |
| Settings | Review a harmless setting such as the lease holder name. | Blocked | Blocked | Pending verification of demo refusal or the isolated setting change. |
| Leases, Queues, Agents | Read-only routes in v0.21.6. | Inapplicable | Inapplicable | Inapplicable |

### M2 closeout

The earlier Clean Mac acceptance documents the prior input-permission blocker.
This run did not reach an interactive check or retest. [Clean Mac input record](#clean-mac-acceptance-of-the-mac-app-0180-arm64-dmg-2026-12-07)

Package and tour acceptance, applicable PR checks, and the canonical merged
evidence PR URL and merge SHA are pending.
