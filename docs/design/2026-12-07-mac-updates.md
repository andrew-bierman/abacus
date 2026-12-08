---
title: Mac app self-update (Sparkle) - Design
type: plan
date: 2026-12-07
execution: apps/mac (SparkleUpdater, UpdateModel), release.yml job `appcast`
status: built; first update is possible from the second release that carries it
---

# Mac app self-update

Owner request: the app prompts for an update and installs it in place, without ever getting in the way of work.
Sparkle 2 does the checking, download, signature check, window and install; Abacus adds only the quiet parts.

## Decisions

1. **Never interrupt.** Scheduled checks (at launch unless one ran in the last six hours, then about daily) open no window.
   `SPUStandardUserDriverDelegate` hands scheduled updates to the app (`standardUserDriverShouldHandleShowingScheduledUpdate`
   returns false), which shows "Update available" at the foot of the sidebar and "Update Available..." in the app menu.
   Clicking either opens Sparkle's own sheet: release notes, Install and Relaunch, Skip This Version, Remind Me Later.
2. **Release notes are the real CHANGELOG section** of that version (`scripts/release-notes-html.sh`), embedded in the appcast
   entry. A version without a section gets one plain line.
3. **Defaults.** Automatic checks on, with no permission prompt (`SUEnableAutomaticChecks` true), disclosed in Settings:
   "Abacus checks GitHub for new versions; nothing else is sent." Automatic download and install is an opt-in toggle, off by
   default. Stable channel only (no `allowedChannels`). Settings > Updates: app and engine version, last checked, Check Now,
   the two toggles.
4. **Safe relaunch.** `shouldPostponeRelaunchForUpdate` holds the relaunch while a change is being applied or the review
   sheet is open (`WriteFlow.updateWait`), says why in the indicator and Settings, and releases it when the window is clear.
   Agents run as their own processes and leases live in the tracker, so an update affects neither; Settings says so.
5. **Honest outcomes.** A manual check ends with "You're up to date (0.17.0)" or "Couldn't reach GitHub. Try again later."
   Scheduled checks fail silently. A bad signature or archive says the update could not be verified and nothing changed; Sparkle
   never installs it.
6. **Parity (separate change, after the config schema PR).** `abacus update --check` stays the CLI path. A one-line hint in
   the TUI footer, behind `update_check` (default on; `ABACUS_UPDATE_CHECK=0` turns it off; never in demo, CI or without a
   terminal). A Homebrew install is told to `brew upgrade abacus`. The engine inside the app refuses `abacus update` and says
   it updates with the app.

## Feed and archive

`appcast.xml` is a release asset, read at `https://github.com/andrew-bierman/abacus/releases/latest/download/appcast.xml`
(GitHub's "latest" skips pre-releases, which ship without the app anyway). It holds one entry, the release being made: Sparkle
only needs the newest.

The update archive is the notarized, stapled **.dmg**, not a zip: it is already the artifact people download, so there is one
file to build, sign, attest and list in `SHA256SUMS`, and the EdDSA signature covers exactly those bytes. A zip would be a
second artifact to notarize and publish. The cost is that Sparkle mounts the image to install, which is fine because the app
is not sandboxed.

Versions: `CFBundleVersion` and `CFBundleShortVersionString` are both the release's `X.Y.Z` (`package-native.sh` passes
`MARKETING_VERSION` and `CURRENT_PROJECT_VERSION`; `verify-native.sh` checks them). Sparkle compares dotted numbers one
component at a time, so every release is newer than the last (0.9.0 < 0.10.0). `verify-appcast.sh --newer-than` checks it.

## Keys and signing

The EdDSA keypair was made with Sparkle's `generate_keys` (account `abacus`, kept in the maintainer's login keychain as the
backup). The public key is `SUPublicEDKey` in `apps/mac/project.yml`; the private key is the Actions secret
`SPARKLE_ED_PRIVATE_KEY`, used only by the `appcast` job. Losing it means shipping a new public key in a release that people
install by hand, so keep the keychain copy.

Sandbox: the app has no entitlements, so Sparkle's sandbox exceptions and XPC setup are not needed. Hardened runtime stays on.
`scripts/sign-macos.sh` signs Sparkle's nested code (XPC services, `Updater.app`, `Autoupdate`, the framework) inside out
before the app, then the app and the image.

## When the app was replaced while it runs

The cask has `auto_updates true`, but `brew upgrade --cask abacus-app` still replaces `/Applications/Abacus.app` on disk. The
running process keeps its old executable, and Sparkle's installer launch then fails there: the log shows `Failed to create
authorization reference: -60008` (`errAuthorizationInternal`; a fresh process gets 0), `Failed to submit installer job`, and the
sheet reads "An error occurred while launching the installer. Please try again later." (`SUInstallationError`, 4005).
`SparkleUpdater` therefore (1) compares the `CFBundleVersion` of the bundle on disk with the running version at launch, on
activation and before every check, and shows "Relaunch to finish" (sidebar and Settings) instead of offering an update; (2) runs
`AuthorizationCreate` before Sparkle starts an install and, if it fails, throws a plain-language error instead of Sparkle's;
(3) maps installer errors (4004, 4005, 4008, 4012) to one calm message with Try Again, Download from GitHub and Copy Details,
plus the `brew upgrade --cask abacus-app` command when a Homebrew Caskroom entry exists. Copy Details holds versions, macOS,
path, whether Homebrew installed it, and the raw error, for a bug report.

## Not covered

First updates: 0.17.0 and earlier have no updater, so the first Sparkle release is installed by hand (or brew) once. A real
end-to-end update needs two published releases. Delta updates, a beta channel, Intel.
