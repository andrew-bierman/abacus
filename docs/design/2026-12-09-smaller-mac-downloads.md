---
title: Smaller Mac app downloads - Design
type: plan
date: 2026-12-09
execution: release.yml jobs `mac-app` and `appcast`, scripts/sign-macos.sh, scripts/make-appcast.sh, scripts/verify-appcast.sh, tap sync_abacus_app.py
status: option 1 (Sparkle deltas) built in the release workflow; options 2 to 4 measured, not built (owner approved only the deltas).
---

# Smaller Mac app downloads

Every release makes Mac users download the whole 198 MB `Abacus-<v>-universal.dmg` again. This note records what the size is made
of, what each way of shrinking it buys, and what building the recommended parts would take.

## Measured (release 0.21.5 and 0.21.6 assets, downloaded and tested on this Mac, nothing released)

**The engine, `Contents/Helpers/abacus`.** Universal 215 MB; the arm64 slice (the same file as the Homebrew CLI) is 107.07 MB.
Found by locating each embedded zstd frame in the shipped arm64 binary (abtop, bd and board sizes match the build's own blobs byte
for byte):

| Part of the arm64 engine | Size | Share |
|---|---|---|
| board (Vercel Board CLI, bun-compiled, 90 MB before compression) | 35.0 MB | 33% |
| bd | 33.2 MB | 31% |
| abacus itself (Go code, pclntab, data) | 29.4 MB | 27% |
| lambe | 5.7 MB | 5% |
| beads-lease | 2.9 MB | 3% |
| abtop | 0.85 MB | 1% |

So 73% of the engine is the four pinned tools, already zstd-compressed (they do not shrink again in a dmg or tar.gz: the arm64 tar.gz
is 87 MB for 107 MB). The universal app is about 238 MB because everything is there twice (Intel adds ~108 MB).

**Disk image format**, same `Abacus.app` and `Applications` link, `hdiutil create` on this Mac (not the notarized image):

| Format | Universal app | arm64-only app (helper and app thinned) | Build time (universal / arm64) |
|---|---|---|---|
| UDZO (today) | 198.3 MB | 97.0 MB | 9 s / 7 s |
| UDBZ | 193.6 MB | 94.7 MB | 35 s / 23 s |
| ULFO | 196.0 MB | 95.8 MB | 8 s / 16 s |
| ULMO | 185.6 MB | 90.2 MB | 42 s / 25 s |

ULMO (LZMA) is 6.4 to 7% smaller than UDZO for under a minute more. Format changes nothing for Sparkle (it attaches any dmg with
`hdiutil`) or for macOS 15 (ULMO needs 10.15+), and Apple's notary service accepts compressed dmg formats. Not run: notarizing and
stapling an ULMO image. Worth about 7 MB on a 97 MB image; a first full download only, so it is the weakest of the options.

**Compressing the tools harder.** `bd` 144.5 MB: shipped 33.2 MB, `zstd -19` 29.2 MB. `board` 90.3 MB: shipped 35.0 MB, `zstd -19`
31.1 MB. About 8 MB less per architecture (about 8%) for 20 s of build time per tool and the same decompression speed. Small win; it
touches `scripts/embed-tools.sh` and the reproducibility checks, so it is not part of the recommendation.

**Sparkle delta, the real signed and notarized 0.21.5 app to the real 0.21.6 app** (the universal dmgs, mounted read-only):
`BinaryDelta create` takes 23 s and writes a **464,862 byte (0.46 MB) delta**, against a 198 MB download. `BinaryDelta apply` on
the 0.21.5 app reproduces the 0.21.6 app exactly (`diff -r` identical) and `codesign --verify --deep --strict` passes on the
result. The two releases share every embedded tool, so this is the best case. A release that bumps a pinned tool adds that tool's
compressed size (3 to 35 MB) plus the engine diff.

## Options

1. **Sparkle deltas** (largest win for repeat users, about 10 releases a week). `generate_appcast` builds deltas from the older
   archives it is given (`--maximum-deltas`, default 5) and signs each with the EdDSA key. Sparkle picks the delta whose from-version
   is the installed one and falls back to the full download if it fails to apply or verify.
2. **Apple silicon dmg plus an optional Intel dmg.** First download 198 MB becomes about 97 MB (UDZO), 90 MB (ULMO). Costs: two app
   builds, two appcast items, a cask with two urls, and a decision about existing Intel installs (below).
3. **ULMO**: about 7% off whatever the dmg is. Cheap (one word in `scripts/sign-macos.sh`).
4. Tools compressed at zstd -19: about 8% off each engine. Not recommended now.
5. Not shipping the tools in the app and fetching them on first run: rejected, users install nothing and the app works offline.

## How routing would work (option 2)

Sparkle 2.10.1 supports `<sparkle:hardwareRequirements>arm64</sparkle:hardwareRequirements>`; `arm64` is the only value it knows
(`SUAppcastElementHardwareRequirementARM64`). An item with it is dropped on Intel and kept on Apple silicon. When two items have the
same version Sparkle takes the first one in the feed (`bestItemFromAppcastItems`, "if two items are equal, we must select the first
matching one"). So one feed carries, for each release, in this order:

1. the arm64 item (`Abacus-<v>-arm64.dmg`, `hardwareRequirements` arm64, deltas for the last 3 arm64 builds);
2. the Intel item (`Abacus-<v>-x86_64.dmg`, no requirement).

Apple silicon sees both and takes the first (arm64). Intel drops the first and takes the second, so an Intel Mac, including an
existing universal install, is never offered the arm64-only build and keeps updating. The ordering is read from the Sparkle source
and the filter happens before the pick; it was not run against a live Sparkle yet (the check to do: a local feed, loopback only, on
the Mac mini). `generate_appcast` merges archives of one version into one item, so the second item is written by our own
`make-appcast.sh` rather than by `generate_appcast`. How Sparkle detects arm64 for a process running under Rosetta was not checked (it matters only if the updater itself is translated, which
the Apple silicon build never is). An Intel user who is manually pointed at the arm64 dmg gets an
app that will not start; the readme and release notes say which file is which.

Homebrew: `cask "abacus-app"` becomes `arch arm: "arm64", intel: "x86_64"`, `version`, `sha256 arm: ..., intel: ...`, and the url
uses `Abacus-#{version}-#{arch}.dmg`. The tap's `sync_abacus_app.py` and its tests read both checksums from `SHA256SUMS`
(both dmgs are listed there). The CLI formula does not change.

## Pipeline changes (not made)

- `apps/mac/scripts/package-native.sh`: a mode for one architecture from the shipped archive (`ABACUS_ARCHIVE` already embeds one
  archive; it picks the app architecture from the runner, so it needs an explicit `ABACUS_APP_ARCH`; x86_64 is cross-built on the arm64
  runner exactly as the universal build builds its Intel half today).
- `release.yml` `mac-app`: a two-entry matrix (arm64, x86_64) with its own sign and notarize run each (two notarizations, about
  the same time each as today's one), artifacts `signed-mac-dmg-<arch>`. `verify-native.sh` already checks each dmg; its
  universal expectation becomes a per-architecture one.
- `release.yml` `appcast`: download the last three releases' dmgs from GitHub (the arm64 ones, and for the first release the
  universal ones as the from-side) into a directory with the new dmg, run `generate_appcast --maximum-deltas 3`, append the Intel
  item, upload `Abacus-<v>-arm64.dmg`, `Abacus-<v>-x86_64.dmg`, the `.delta` files and `appcast.xml`.
- `publish`: expect exactly two dmgs, put the deltas in `SHA256SUMS` and the provenance attestation (they are release assets
  too), update the notes banner, keep `Abacus-<v>-universal.dmg` out of new releases.
- `scripts/verify-appcast.sh` and `internal/release/appcast_test.go` (fixtures): two items in the right order, the arm64
  requirement only on the first, each url is its own dmg, each delta lists from-versions of existing releases, every
  `edSignature` is present and every `length` equals the asset size; `workflow_test.go` names to match.
- Docs and places that name the universal dmg: README, apps/mac/README.md, docs/platforms.md, docs/development.md,
  docs/release-acceptance.md, docs/reproducible-builds.md, CHANGELOG; the tap.

## Risks

- **First release after the change is a full download** for everyone: an installed universal app cannot take a delta to a thin
  app (the binaries change layout). Deltas start working from the second release.
- **An Intel user on a universal install** must stay on the feed with an Intel item. If the Intel item is ever missing from
  a release, Intel users silently stop seeing updates (they are never offered the wrong build, only no build). The verify script
  must fail the release in that case.
- Two notarizations and two dmgs per release: more Actions minutes (roughly one more macOS job, 20 to 30 min) and one more
  thing that can fail. Deltas add about a minute plus downloading three old dmgs (97 MB each once thin; the first run pulls the
  198 MB universal ones).
- A bad delta is not dangerous: Sparkle verifies the delta signature and the result, and falls back to the full dmg.
- A release that changes tool versions has a bigger delta (still smaller than the full download).
- `generate_appcast` and mixed architectures: do not point it at both dmgs for one version (it would merge them). The Intel item is
  written separately.

## Rollback

All of it is in release-time files plus the tap. Revert the PR and the next release is universal again; the appcast of the
reverted release has no requirement items, which every Sparkle version accepts. The deltas are extra assets, so ignoring them is
harmless. The tap change reverts the same way.

## Recommendation and effort

Do option 1 first: the one real thing (0.46 MB for the common update) for the least change, no routing risk, and every user,
Intel included, benefits from the second release on. About a day: appcast job, assets, verify script, tests, docs.
Do option 2 only if the 97 MB first download matters; it is a second day (matrix, cask, routing check on the mini, tap).
ULMO is a one-line follow-up once a real notarization run proves it. If the owner says go, the first release carrying this is a normal
tag; it will be a full download for everyone.
