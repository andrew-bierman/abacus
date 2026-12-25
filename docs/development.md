# Development

Start with the [isolated test commands in Contributing](../CONTRIBUTING.md#test-isolation-rules). Use them for focused tests and builds too. Tests use fake Lambe, HTTP, Rex, and sidecar providers. The Beads integration tests use `bd` against a temporary project and skip if it is unavailable.

- The Agents domain reads the process list and the session folders of Claude Code and Codex. Tests never do:
  `app.Env.Agents` is nil unless `DefaultEnv` sets it, every source is injected, and the `internal/agents`
  tests make reaching for the real ones panic.
- Building needs Go 1.26.11 or newer (`go.mod` names it). Go's default `GOTOOLCHAIN=auto` downloads that
  toolchain for you the first time you build (it needs network access); offline, or with
  `GOTOOLCHAIN=local`, install it first: `mise use go@1.26.11`. CI and
  the release workflow read the version from `go.mod`.

## Turborepo

`turbo.json` and three thin `package.json` files let [Turborepo](https://turborepo.com) run the repository's
checks with a local cache. The Makefile stays the only implementation: every package script is one `make` call.
Go-only contributors never need Node: `make check` does the same checks, uncached. Pinned versions: Turborepo
2.11.11 (the newest stable release at least two weeks old when adopted), Bun 1.4.4 (`packageManager`, the same
version the Board CLI build pins) and Node 24.22.1 (`.node-version`). Local cache only: `remoteCache` is disabled
in `turbo.json`, so nothing is sent to a hosted service; run `turbo telemetry disable` (or set
`TURBO_TELEMETRY_DISABLED=1`) to turn off anonymous usage telemetry.

| Package | Directory | Tasks (each calls `make`) |
|---|---|---|
| `@abacus/core` | `packages/core` (the Go module is at the repository root) | `fmt`, `vet`, `lint`, `test`, `build` (dev binary), `build:release`, `check:embedtools`, `check` |
| `@abacus/mac` | `apps/mac` | `check:fixtures`, `test:mac`, `build:mac`, `check:mac` |
| `@abacus/board-cli` | `scripts/board` | `check:lock` (the pinned lockfile still installs; changes nothing) |

```sh
bun install --ignore-scripts      # Turborepo only; bun never runs the Board CLI's install scripts
bun run check                     # turbo run check (portable, no Xcode)
bun run check:mac                 # needs macOS and Xcode
npx turbo run test --filter=@abacus/core
npx turbo run check --affected    # only packages changed against the base branch
npx turbo run check --force       # ignore cached results and run everything
```

Task graph: `check` depends on `fmt`, `vet`, `lint`, `test`, `check:embedtools`, `@abacus/mac#check:fixtures` and
`@abacus/board-cli#check:lock`. `check:mac` depends on `test:mac` and `build:mac`; both depend on a fresh
`@abacus/core#build` (bin/abacus), and `test:mac` also on `check:fixtures`.

What is cached, and why that is correct:

- `fmt`, `vet`, `lint`, `test`, `check:fixtures`, `check:lock` and `test:mac` cache their pass/fail and log, keyed
  by the files that task reads (declared as `inputs`, with `$TURBO_ROOT$` for files outside the package
  directory). `test` is keyed by nearly the whole Go side (everything but `apps/`), because the tests read docs,
  schemas, goldens and the changelog. It runs `go test -count=1` in a temporary HOME and XDG_* through
  `scripts/with-isolated-env.sh`, so Go's own result cache never hides a run turbo decided to make, and turbo's cache
  is the only one. `test:mac` reruns when core's Go sources change, because its conformance tests replay the real
  `bin/abacus`.
- `build` caches `bin/abacus` as an output and restores it on a hit.
- Not cached: `build:release` (`make build` fetches pinned tools and needs `gh`), `build:mac` (xcodebuild is
  incremental on its own and its output is a large app bundle) and `check:embedtools` (its inputs are git-ignored
  blobs; it usually just reports a skip).
- Cache keys do not include machine state: strict env mode passes only what `globalPassThroughEnv` lists
  (Go, mise and Xcode variables), and pass-through variables are not part of the hash. They also do not include
  the Go or Xcode version (`go.mod` is an input; a toolchain change is not): use `--force` after upgrading one.
- A test that depends on something outside the declared inputs (for example the real `bd` being installed) can be
  served from cache after that thing changes; use `--force`.

## Contract goldens and schemas

`go test ./internal/cli -update-golden` rewrites the `--json` goldens (`internal/cli/testdata`, the
`contract/` folder); `go test ./internal/core -update-schema` rewrites `docs/schema/v1` from the Go
types. Review the diff either way: a key may be added, never renamed or removed, within
`schema_version` 1. See `docs/tool-contract.md`, "Schemas and fixtures for clients".

## README screenshots

`make screenshots` (`scripts/screenshots.sh`) rewrites every PNG in `docs/images/`. It builds a throwaway
dev binary and drives it on the built-in demo data only (`--demo`), in a temporary HOME and `XDG_*`
with a clean environment (no `NO_COLOR`), a fixed terminal size and a fixed truecolor theme, inside a
detached tmux session on its own socket. Frames are captured with their ANSI colors and rendered by
[termshot](https://github.com/homeport/termshot) (`brew install termshot`; tmux is also needed).
Because nothing but invented fixtures is ever read, no real path, user name, host or e-mail can end up in a
picture; still look at the diff images before committing. Files are shrunk with `pngquant` when it is
installed, otherwise with Pillow (1800 px wide, 256 colors); with neither they are left as termshot made
them. Keep `docs/images` under about 3 MB. Not part of `make check` or CI (it needs termshot and a tty-less
tmux). The header health indicator does not appear in demo mode, so it is described in the README, not pictured.

## Building from source

```
make build-dev               # go build -o bin/abacus ./cmd/abacus: quick, no tools built in
make build                   # bin/abacus with every tool inside (needs gh, npm, bun)
./bin/abacus doctor          # check built-in tools and provider connections
```

`make build` fetches and verifies the pinned tools into `.cache/` and `internal/embedtools/blobs/`
(both git-ignored), so `make build-dev` and `go test ./...` need none of that.

The tagged build is checked too: `make check` runs gofmt, vet, shellcheck and the tests, then
`scripts/check-embedtools.sh`, which (when `internal/embedtools/blobs/<os>-<arch>/` exists, that is
after `make build`) runs `go vet -tags embedtools ./...`, builds `-tags embedtools` for every platform
that has blobs, and runs `go test -tags embedtools` for the core, embedtools and board packages.
Without blobs it says so and skips (hosted CI does this). The unit tests describe a development build
(each package's `TestMain` sets the tool set to none) and use fake tool sets, so they pass with or
without the tag. `ABACUS_REAL_SIZE=1 go test ./internal/core -run RealSize -v` runs a 100 MB blob
through the real extraction path and logs its timings.

Merging a new `CHANGELOG.md` version section to `main` tags and publishes it (`auto-release.yml`; see CONTRIBUTING.md, "Releasing"). You can also
push an annotated tag with `git tag -a vX.Y.Z -m "abacus vX.Y.Z" && git push origin vX.Y.Z` to build, verify, and
publish the release. To publish manually, dispatch the workflow at the
existing tag that matches the version input. The tag gives the build attestation the identity that
`abacus update` expects.

```sh
gh workflow run release.yml --ref vX.Y.Z -f version=X.Y.Z -f publish=true
```

With `publish=false` (the default for a manual run), you can run a dry run from a branch. The workflow skips
tags with an existing GitHub release.

Note: the two `signalZero` bodies under `internal/lambe` are kept separate on purpose; they port
Lambe's own process-liveness logic per platform, and merging them would drift from it.

## Signing and notarizing a release

Without this, the macOS archives ship unsigned and the release notes say so (a browser download then needs
`xattr -dr com.apple.quarantine <folder>`). With it, the `release` workflow signs `abacus` with the Developer ID
Application certificate (hardened runtime, secure timestamp) and has Apple notarize it, so Gatekeeper accepts a
downloaded archive with no extra step. Only `abacus` is in the archive as a program: the built-in tools are
compressed inside it and are extracted at run time (no quarantine flag, each already ad-hoc signed), so they need
no signing and hardened runtime needs no entitlements (checked with a signed build: `abacus doctor` and
`abacus tui --demo` run). A command-line binary cannot be stapled, so there is no ticket in the archive;
Gatekeeper checks the notarization online on first run.

**One-time owner steps** (all outside the repo; nothing secret is ever committed):

1. Create an App Store Connect API key: App Store Connect, Users and Access, Integrations, Team Keys, add a key
   with the Developer role. Download the `.p8` once. Note the Key ID and the Issuer ID.
2. Export the certificate: Keychain Access, My Certificates, "Developer ID Application: ...", right-click, Export
   as `.p12` with a password.
3. Set the five repository secrets (all five or none; with only some the release run fails on purpose):

   ```sh
   base64 -i DeveloperID.p12 | gh secret set MACOS_CERT_P12_BASE64 --repo andrew-bierman/abacus
   gh secret set MACOS_CERT_PASSWORD --repo andrew-bierman/abacus          # prompts for the .p12 password
   gh secret set MACOS_NOTARY_KEY_ID --repo andrew-bierman/abacus          # prompts for the Key ID
   gh secret set MACOS_NOTARY_ISSUER --repo andrew-bierman/abacus          # prompts for the Issuer ID
   base64 -i AuthKey_XXXXXXXXXX.p8 | gh secret set MACOS_NOTARY_KEY_P8_BASE64 --repo andrew-bierman/abacus
   ```

4. Prove it with a dry run: `gh workflow run release.yml --ref main -f version=0.0.0-ci`. The `sign-macos`
   job must pass; `publish` builds `SHA256SUMS` but does not publish.

**Trying it on your Mac** (`make sign-macos-local`): builds darwin/arm64 from the working tree in a scratch
directory, signs it with the Developer ID in your login keychain, and prints `codesign` and `spctl` results. It
skips notarization unless a notarytool profile is stored:

```sh
xcrun notarytool store-credentials abacus --key AuthKey_XXXXXXXXXX.p8 --key-id <KEY_ID> --issuer <ISSUER_ID>
# or with an app-specific password from appleid.apple.com:
xcrun notarytool store-credentials abacus --apple-id <APPLE_ID> --team-id 666HGMV2LU
NOTARY_KEYCHAIN_PROFILE=abacus make sign-macos-local   # spctl must then say "accepted, source=Notarized Developer ID"
```

`scripts/sign-macos.sh PATH` is the one script every path uses. PATH is an archive directory, an `.app` bundle or a
single file; only an `.app`, `.pkg` or `.dmg` is stapled. Its header lists its environment: `CODESIGN_IDENTITY`, and
one notary mode, first complete one wins (a half-set mode fails closed): `NOTARY_KEYCHAIN_PROFILE`, then
`NOTARY_KEY_ID`/`NOTARY_ISSUER`/`NOTARY_KEY_PATH`, then `APPLE_ID`/`APPLE_APP_PASSWORD`/`APPLE_TEAM_ID` (the password
is handed to `notarytool` as `@env:APPLE_APP_PASSWORD`, so it is on no command line). The certificate expires
2027-12-21: renew it and replace the certificate secret before then.

### Using it from another repository

`.github/actions/sign-and-notarize` wraps the script: it imports the certificate into a temporary keychain with a
random masked password, signs and notarizes each path, and deletes the keychain and key files in an `always()`
step. Secrets are inputs, passed only through the step environment. Pin it by commit SHA, not a tag or branch:

```yaml
jobs:
  release:
    runs-on: macos-latest
    environment: release            # protected environment: required reviewers hold the secrets
    steps:
      - uses: actions/checkout@<sha>
      - run: ./build-app.sh         # produces Fantasma.app
      - uses: andrew-bierman/abacus/.github/actions/sign-and-notarize@<full commit sha>
        with:
          paths: Fantasma.app
          cert-p12-base64: ${{ secrets.DEVELOPER_ID_P12_BASE64 }}
          cert-password: ${{ secrets.DEVELOPER_ID_P12_PASSWORD }}
          apple-id: ${{ secrets.APPLE_NOTARY_APPLE_ID }}
          apple-password: ${{ secrets.APPLE_NOTARY_PASSWORD }}
          team-id: 666HGMV2LU
```

Inputs: `paths` (one per line), `cert-p12-base64`, `cert-password`, then either `apple-id`/`apple-password`/`team-id`
or `key-id`/`issuer`/`key-p8-base64`, and `skip-notarize`. A half-set group or missing secrets stops the step with
the names that are missing. A repo that wants an unsigned fallback when it has no secrets tests for them itself (see
the `signing` step in `release.yml`). Abacus's own `sign-macos` job uses this same action, and accepts both secret
names: `MACOS_CERT_P12_BASE64` or `DEVELOPER_ID_P12_BASE64`, `MACOS_CERT_PASSWORD` or `DEVELOPER_ID_P12_PASSWORD`,
`MACOS_NOTARY_APPLE_ID` or `APPLE_NOTARY_APPLE_ID`, `MACOS_NOTARY_PASSWORD` or `APPLE_NOTARY_PASSWORD`, and
`APPLE_TEAM_ID` (default `666HGMV2LU`), plus the API-key names `MACOS_NOTARY_KEY_ID`, `MACOS_NOTARY_ISSUER` and
`MACOS_NOTARY_KEY_P8_BASE64`.

### Setting the secrets from one credentials file

`scripts/set-secrets.sh [--dry-run] OWNER/REPO [...]` reads `~/.config/apple-release/credentials.env` and sets the
repo secrets with `gh secret set` (values on stdin, never printed). It refuses a file that is not mode 0600, and
`--dry-run` lists secret names only. The file is parsed, not sourced:

```sh
# ~/.config/apple-release/credentials.env  (chmod 600)
P12_PATH=/path/to/DeveloperID.p12
P12_PASSWORD=...
# notarize with an Apple ID ...
APPLE_ID=you@example.com
APPLE_APP_PASSWORD=xxxx-xxxx-xxxx-xxxx
APPLE_TEAM_ID=666HGMV2LU
# ... or with an App Store Connect API key (use one group)
#NOTARY_KEY_ID=...
#NOTARY_ISSUER=...
#NOTARY_KEY_PATH=/path/to/AuthKey_XXXXXXXXXX.p8
```

It sets `DEVELOPER_ID_P12_BASE64`, `DEVELOPER_ID_P12_PASSWORD`, and either `APPLE_NOTARY_APPLE_ID`,
`APPLE_NOTARY_PASSWORD`, `APPLE_TEAM_ID` or `MACOS_NOTARY_KEY_ID`, `MACOS_NOTARY_ISSUER`, `MACOS_NOTARY_KEY_P8_BASE64`.

**Locally**, the same script signs anything on your Mac: `NOTARY_KEYCHAIN_PROFILE=abacus scripts/sign-macos.sh
dist/Thing.app`, or export `APPLE_ID`, `APPLE_APP_PASSWORD` and `APPLE_TEAM_ID` for the session.

**Security notes.** Pin the action by full commit SHA: it runs with your certificate and notary credentials, so a
moving tag is a supply-chain hole. Keep the secrets in a protected environment with required reviewers and restrict
the signing job to tags or `main`. Pull requests from forks get no secrets by design, so the signing step fails
there (or the repo's unsigned fallback runs); never use `pull_request_target` to work around that. The script and
action never print a secret value; the keychain password and credentials are masked and removed at the end of the job.

### The Mac app's update feed (Sparkle)

The release's `appcast` job (after `mac-app`) signs the notarized `Abacus-<version>-universal.dmg` with the Sparkle EdDSA key
and writes `appcast.xml` (`scripts/make-appcast.sh`, then `scripts/verify-appcast.sh`); `publish` attaches and attests it.
The app reads it at `releases/latest/download/appcast.xml`. The entry's release notes are that version's `CHANGELOG.md`
section, so write the section before tagging.

**Delta updates.** The same job also builds Sparkle deltas: it downloads the disk images of the last three earlier releases from
their GitHub releases (`Abacus-<old>-universal.dmg`, the notarized, stapled images users installed) and `generate_appcast`
writes `Abacus<new>-<old>.delta` for each, signed with the same key and listed in the entry under `<sparkle:deltas>` with
`sparkle:deltaFrom`, `length` and `sparkle:edSignature`. The full image stays in the entry as the fallback. `publish` lists the
deltas in `SHA256SUMS`, attests them and attaches them to the release. An installed app of version V downloads the delta whose
`deltaFrom` is V (about 0.5 MB when only the app changed; a few MB more when a pinned tool changed) and falls back to the
full image if the delta fails to apply or verify. So the feed of release N can only offer deltas from releases older than N:
users on the previous releases get a delta on the very next update, and users more than three releases behind download the
full image. Deltas are a bonus and never block a release: if an earlier image is missing, cannot be read, or `generate_appcast`
fails with them, the job warns (a `no Sparkle deltas` annotation on the run, and `verify-appcast.sh` prints the same when the
entry has none) and publishes the feed with the full image only. To check by hand, from the files that will ship:
`scripts/verify-appcast.sh appcast.xml X.Y.Z --assets DIR --releases RELEASES.txt` (every delta present, signed, older, a real
release, and its length equal to the file size) and, after publishing, `--check-urls` (every url answers; `publish` runs it).

- **Secret:** `SPARKLE_ED_PRIVATE_KEY` (the exported private key, 44 characters). Only the `appcast` job uses it; a release
  with the app fails there without it. Set it from a file or stdin, never on a command line:
  `gh secret set SPARKLE_ED_PRIVATE_KEY --repo OWNER/REPO < key-file`.
- **Public key:** `SUPublicEDKey` in `apps/mac/project.yml` (and so in the app's Info.plist).
- **Making or recovering the keys:** from `apps/mac`, after `swift package resolve`, run
  `.build/artifacts/sparkle/Sparkle/bin/generate_keys --account abacus` (it keeps the private key in the login keychain, the
  backup; `-p` prints the public key; `-x FILE` exports the private key). Changing the key means a release people must
  install by hand, because older apps only accept updates signed by the key they carry.
- **Trying it locally** (no GUI, no network): build an ad-hoc signed app, put it in a `.dmg` named `Abacus-X.Y.Z-universal.dmg`,
  and run `SPARKLE_BIN=apps/mac/.build/artifacts/sparkle/Sparkle/bin SPARKLE_ED_PRIVATE_KEY=... scripts/make-appcast.sh X.Y.Z
  IMAGE OUT.xml`. `generate_appcast` refuses an unsigned app and signs only when the key matches the app's `SUPublicEDKey`,
  and `verify-appcast.sh` fails an entry with no signature. Add `PREVIOUS_DMG_DIR=DIR` (earlier images named the same way) to
  build deltas as well.
- **Testing an update end to end** needs two published releases (the first with Sparkle, then a newer one): install the older
  app on a Mac, run Check for Updates, and confirm the sheet shows the CHANGELOG notes and the app restarts on the new
  version. Design and decisions: [docs/design/2026-12-07-mac-updates.md](design/2026-12-07-mac-updates.md).

## Agent & Planning Workflow Learnings

When planning, queueing, or landing changes in automated or multi-agent workflows on this repository:

1. **Verify `origin/main` before authoring or branching.** Run `git fetch origin main` and compare against local `main` before writing roadmaps, plans, or creating branches so work is never based on a stale local ref.
2. **Use clean worktrees and explicit staging.** Branch from `origin/main` into a dedicated worktree (for example under `~/.cache/abacus-worktrees/`) and stage only intended files (`git add <path>`). Never run `git add -A` in a rig checkout that may contain untracked workflow artifacts or local state.
3. **Require all four shipping gates on `gasgrid-auto` beads.** Every queued implementation bead must pass: (a) isolated repo checks, (b) commit, push, and PR creation, (c) CI green and PR merge, and (d) temporary worktree cleanup.
4. **Check open beads before filing new work.** Inspect existing open beads (such as `aba-nxm`) before creating new issues so in-flight or queued work is referenced rather than duplicated or disturbed.
5. **Isolate test environments off `/tmp`.** Run `gofmt -l .`, `go vet ./...`, `shellcheck -x -P SCRIPTDIR scripts/*.sh scripts/lib/*.sh`, `go test ./...`, and `scripts/check-embedtools.sh` with `HOME`, `XDG_*`, and `TMPDIR` rooted under `~/.cache/abacus-tests` rather than `/tmp`.
6. **Cross-check `CHANGELOG.md` and recent merged PRs on `origin/main`.** Do not rely solely on `docs/ROADMAP.md` when scoping follow-up work; check `CHANGELOG.md` and recent merged PRs so partially shipped items (such as PR #142 Go-module SPDX SBOM or PR #139 `abacus update` SHA-256 verification) are scoped to their exact remaining delta.
