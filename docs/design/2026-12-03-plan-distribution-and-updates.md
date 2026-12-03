---
title: Distribution, Updates and Release Policy - Plan
type: plan
date: 2026-12-03
execution: none
status: proposal
---

# Distribution, Updates and Release Policy - Plan

Supports items N1 to N5, X1 to X4, M4 and L2 of the [roadmap](../ROADMAP.md). Docs only: nothing here is built. Evidence labels are
the roadmap's: **[code]**, **[doc]**, **[in progress]**, **[proposal]**, **[unverified]**.

## 1. What a release is today

- Four archives (darwin and linux, amd64 and arm64), `SHA256SUMS` and `EMBEDDED_TOOLS.md`, built by `scripts/package-release.sh` and
  published by `.github/workflows/release.yml` [code]. The workflow is idempotent and smoke-tests the linux/amd64 archive
  (`abacus version`, `abacus doctor`) before publishing [code, CHANGELOG 0.9.0].
- The user-local installer `scripts/install.sh` verifies the archive's checksum and installs `~/.local/bin/abacus` [code].
- The archives are unsigned; macOS users run `xattr -dr com.apple.quarantine` [doc, README].
- The release job's permissions are `contents` only [code]; no attestation, no SBOM [code].

## 2. Signing and notarization (N1)

**[in progress]** on `feat/macos-signing`. Steps, in the order the native clients plan gives them
([section 11](2026-11-24-plan-native-clients.md)):

1. Developer ID Application certificate; notarization with an App Store Connect API key stored as a CI secret. No secret in the repository.
2. Sign inside-out: every Mach-O explicitly (the abacus binary, then each extracted tool if it is shipped signed), hardened runtime, a timestamp. Avoid `codesign --deep`.
3. A bare CLI binary cannot be stapled; notarize a zip of the archive contents or a `.pkg`/`.dmg` container and verify with `spctl --assess` [unverified: which container for a tarball release].
4. Test on a clean account with the quarantine attribute set; a developer machine bypasses Gatekeeper.

Open, and the first thing to test: the embedded tools are unpacked at run time into a user folder. Files written by a running program carry no
quarantine attribute, so Gatekeeper is not expected to stop them, but each must still run on Apple silicon under the signed
parent [unverified].

## 3. Provenance and SBOM (N2, N3, X4)

- **Attestation.** Add a job with `id-token: write` and `attestations: write` that attests the archives and `SHA256SUMS` with GitHub's
  artifact attestations, so `gh attestation verify` works. Keep the permissions on that job only [proposal].
- **SBOM.** One SPDX or CycloneDX document per release combining the Go module list (`go.mod`) and `bundled-tools.json` (name,
  version, license, sha256). A check diffs the tool list against the manifest so the two cannot drift [proposal].
- **Reproducibility.** The Go build uses `-trimpath` and `CGO_ENABLED=0` [code]. Only the abacus binary can be made reproducible; the
  bundled tools are upstream release files and the Board CLI is compiled with bun [doc, built-in tools]. State that split in the docs rather than claim more.

## 4. Channels

| Channel | Item | Notes |
| --- | --- | --- |
| Direct archive and installer | today | the reference channel |
| Homebrew tap | X1 | formula pins the release archive sha256; bumped by the release workflow [proposal] |
| `.deb` and `.rpm` | X3 | attached to the release; no hosted repository until the owner wants one [proposal] |
| winget, scoop | L2 | only after Windows support exists |
| Mac `.dmg` | M1 | signed, notarized; direct download [proposal, matches native clients plan section 11] |

## 5. `abacus update` (X2)

Design rules [proposal]:

- Explicit only: no background check, no telemetry, no "new version available" request at start. The README promise "nothing is fetched at run time" stays true for every command except this one.
- Steps: read the latest release's `SHA256SUMS`, download the archive for this platform, verify the checksum, verify the attestation when `gh` is present or say that it was skipped, extract to a temp file in the install folder, check `abacus version`, rename over the old binary.
- Refuses when the binary is managed by a package manager (a brew or distro path) and prints that tool's upgrade command.
- `--dry-run` prints the current version, the target version and the URLs, and changes nothing. `--json` follows the contract.
- Failure leaves the old binary in place. A test serves a tampered archive from a local server and expects refusal.
- Release verification and rollback share one code path with `scripts/install.sh`; avoid two checksum implementations.

## 6. Cadence and the 1.0 contract (N5)

Today a release is cut when a batch of work is ready [code, CHANGELOG: ten versions in eleven days]. Proposed policy, for the owner to accept (decision D9):

- Monthly minor releases, patch releases for fixes only, until 1.0. A release needs a green `main`, the CHANGELOG section cut, and the macOS archive smoke test (N8).
- **Schema stability.** Within `schema_version` N: additive changes only (new optional fields, new closed-set values clients must tolerate, new methods). Never rename, retype or remove a key; the contract goldens and the Mac app's key-path drift test are the enforcement [doc, tool contract; apps/mac README].
- A breaking change bumps `schema_version`, ships the old and new together for one minor release, and is listed under "Changed" in the CHANGELOG.
- The serve protocol version follows the same rule independently (`protocol_version`, currently 1 [doc]).
- Security fixes are patch releases of the latest minor only, as `SECURITY.md` already says [doc].

## 7. Open questions

1. Which container carries a notarized CLI: a zip, a `.pkg` or a `.dmg`, given the archives are tarballs? (N1)
2. Does a Homebrew formula's download need the sha256 of a signed archive, and who updates it? (X1)
3. Is `gh` allowed as an optional dependency of `abacus update`, or must attestation verification be built in? (X2)
4. Does the owner want a hosted apt or rpm repository, or only attached packages? (X3)
