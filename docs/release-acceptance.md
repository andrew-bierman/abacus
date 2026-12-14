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

## Linux packages

Use the [release build prerequisites](development.md#building-from-source),
including the Bun version pinned in `bundled-tools.json`, plus Docker and `jq`.
From the repository root on Linux, install the same nFPM version as the release
workflow and build into fresh directories.

```bash
scratch=$(mktemp -d)
export GOBIN="$scratch/bin"
export PATH="$GOBIN:$PATH"
go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.48.0

for version in 1.2.3 1.2.3-rc.1; do
  assets="$scratch/$version"
  ABACUS_PUBLIC_DOWNLOADS=1 scripts/package-release.sh "v$version" --linux-packages --out "$assets" || exit 1
  (cd "$assets" && sha256sum -c SHA256SUMS) || exit 1
done
```

For each candidate, run the following checks on the matching native Linux
hosts. Copy the candidate's asset directory to the arm64 host if needed and
set `version` and `assets` there. Docker must have access to `debian:13-slim`
and `fedora:44` for the selected architecture.

```bash
scripts/verify-linux-packages.sh "$version" amd64 "$assets"
scripts/verify-linux-packages.sh "$version" arm64 "$assets"
```

The verifier checks the package headers and licenses, compares each packaged
executable's SHA-256 with its matching archive, and installs each package in a
clean container. It confirms `abacus` is on PATH and reports the exact candidate
version. Repeat for the stable and prerelease assets. The hosted release workflow
runs both architectures on native runners and checks the assembled release
assets against the final `SHA256SUMS` before publication.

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

## M2 Mac keyboard and VoiceOver acceptance, 2026-12-13 UTC

**Blocked at Mac session preflight.** The roadmap baseline is
[v0.21.6](https://github.com/andrew-bierman/abacus/releases/tag/v0.21.6). This
attempt selected [v0.22.0](https://github.com/andrew-bierman/abacus/releases/tag/v0.22.0),
listed as the latest stable release at the time and published on 2026-12-12 at
00:09:22 UTC. The release notes describe a signed, notarized, stapled universal
image with a matching engine.
[Abacus-0.22.0-universal.dmg](https://github.com/andrew-bierman/abacus/releases/download/v0.22.0/Abacus-0.22.0-universal.dmg) ·
[SHA256SUMS](https://github.com/andrew-bierman/abacus/releases/download/v0.22.0/SHA256SUMS)

### Package and input preflight

| Check | Status | Observation |
| --- | --- | --- |
| Exact DMG digest | pass | On Linux x86_64 with disk-backed scratch, `shasum -a 256 -c --ignore-missing SHA256SUMS` returned `Abacus-0.22.0-universal.dmg: OK`. The single manifest entry and GitHub asset metadata both gave `2ef971dfd73b55ef6d419e895ea6a6a7f4e16f6a7c95b76f1f95a425ed070358`. |
| Mac package trust | blocked | Gatekeeper, Developer ID, stapled ticket, read-only mount, and installed app signature checks await access to the Mac. |
| Installed app and bundled engine | blocked | Installation and the two version receipts await the Mac. |
| Mac environment | blocked | The session did not open. The Mac's current OS version, build, and architecture are unverified. |
| Input and appearance | blocked | Rex refused the worker connection before the isolated account, keyboard input and settings, light and dark appearance, or VoiceOver settings and audible speech could be verified. [Blocker and retest](#launch-blocker-and-retest) |
| Scratch state | blocked | The attempt ended before Mac launch, fresh Welcome state, isolated HOME, XDG directories and TMPDIR, or scratch-only fixture checks. |

### Navigation results

Each blocked cell indicates an unobserved interaction. Focus order, visibility,
destination, and primary action behavior need observation. VoiceOver trials
also need the spoken names, roles, and states.

| Surface and intended interaction | Keyboard light | Keyboard dark | VoiceOver light | VoiceOver dark |
| --- | --- | --- | --- | --- |
| Welcome — Fresh first run, checklist, project choice, and entry into the app | blocked | blocked | blocked | blocked |
| Board — Channels, a recent thread, New Post and Reply | blocked | blocked | blocked | blocked |
| Tasks — Filter, selection, inspector and Change menu | blocked | blocked | blocked | blocked |
| Leases — Row, resource, state and holder | blocked | blocked | blocked | blocked |
| Queues — Runs, status or empty state | blocked | blocked | blocked | blocked |
| Agents — Table, selection and inspector | blocked | blocked | blocked | blocked |
| Settings — General, Diagnostics and harmless scratch setting | blocked | blocked | blocked | blocked |
| Review sheet — Summary, Details, Apply availability and dismissal focus | blocked | blocked | blocked | blocked |

### Review gates and fixture readback

Each blocked cell covers Summary and Details where exposed, the disabled Apply
state, reaching the review end and observing enabled Apply, and using Cancel
and Apply on independent fresh plans. The M2 plan identifies Leases, Queues,
and Agents as read-only. Applicability and any additional entry points still
need confirmation in the selected release.

| Planned entry point | Keyboard light | Keyboard dark | VoiceOver light | VoiceOver dark | Readback |
| --- | --- | --- | --- | --- | --- |
| Welcome — Scratch folder or disposable project setup | blocked | blocked | blocked | blocked | No scratch workspace configuration baseline or readback. |
| Board — Demo New Post | blocked | blocked | blocked | blocked | No demo refusal, Cancel, or unchanged-record readback. |
| Board — Demo Reply, where available | blocked | blocked | blocked | blocked | No demo refusal, Cancel, or unchanged-thread readback. |
| Tasks — Create or edit a disposable task | blocked | blocked | blocked | blocked | No fixture baseline, unchanged-after-Cancel readback, or expected-delta readback. |
| Settings — Change a harmless scratch setting | blocked | blocked | blocked | blocked | No scratch setting baseline, unchanged-after-Cancel readback, or expected-delta readback. |

### Launch blocker and retest

The acceptance worker expected Rex to open an authorized isolated Mac test
session. Rex exited 4 and reported `forbidden: tagged tailscale nodes are not the node owner identity`
before the session opened. This blocked all eight navigation surfaces and all
listed review entry points for both keyboard and VoiceOver in light and dark.
The earlier Clean-Mac attempt separately observed an Accessibility permission
blocker for its input helper. The December 13 attempt ended before it could
check that permission. [Earlier input blocker](#what-was-not-seen)

Retest the Rex preflight from the acceptance worker and verify keyboard delivery
and audible VoiceOver in the isolated test account. Repeat the pending Mac
package and installed version checks, then rerun all blocked combinations in
both appearances. Use fresh first-run state for each Welcome trial and capture
the before and after fixture readbacks for Cancel and Apply. Record the exact
supported signed tag, asset, digest, installed build, and outcomes beside this
attempt. A passing retest is still pending.

The attempt ended before any Mac install, launch, mount, fixture, service, or
account change. The worker cleaned the Linux download and scratch files after
checksum verification.

### Release-owner handoff

Publish the evidence change through build-basic. On the evidence PR, verify
`ci / test`, `ci / govulncheck`, and `ci / mac-changes` pass. The change filter
skips `ci / mac` for this documentation-only diff. If the diff later includes a
Mac-triggering path, verify `ci / mac` as well. [CI workflow](../.github/workflows/ci.yml)

Keep M2 open until the applicable Mac checks have passing observations, the
launch and input blockers have passing retests, and the release owner records
the merged evidence PR URL and merge SHA in the M2 work record.
