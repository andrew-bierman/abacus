---
title: Optional tool fetch (a slim build that downloads tools on demand) - Design
type: plan
date: 2026-12-10
execution: internal/core/embedded.go (resolver and extractor), internal/embedtools, bundled-tools.json, scripts/embed-tools.sh, scripts/package-release.sh, release.yml `mac-app` and `appcast`
status: design only, nothing built. Recommendation: no-go for changing the default; go for a CLI-only slim build after 0.22.0 if first-install size still matters.
---

# Optional tool fetch

Owner idea: a setup step where people install only the tools they care about, so the bundle is small.
This note measures what a slim build would weigh, sketches the smallest honest shape, and says when it is worth building.
It builds on [smaller Mac downloads](2026-12-09-smaller-mac-downloads.md), which already measured the size split, shipped
Sparkle deltas in 0.22.0, and rejected fetch-on-first-run as the default ("users install nothing, and the app works offline").

## Goals and non-goals

Goals
- A smaller first download for people who want one, without changing what a normal install does.
- Same trust as today: every tool byte is checked against a sha256 pinned in `bundled-tools.json` before it runs.
- Missing tools read as plain state ("not installed yet, Install"), never an error dump.

Non-goals
- Changing the default build, the default dmg or the Homebrew formula. Bundled stays the default.
- Arbitrary URLs, user-supplied tool sources, plugin-style tools, auto-update of tools outside an Abacus release.
- Telemetry of any kind. Mac App Store distribution (see the last section).
- Shrinking repeat updates: Sparkle deltas already make those a few MB (0.46 MB measured for a release that keeps its tools).

## Measured (this Mac, release flags `-trimpath -ldflags "-s -w"`, `CGO_ENABLED=0`, nothing released)

| Engine build (darwin) | arm64 | universal (lipo) | gzip -6 of the file |
|---|---|---|---|
| Today, all five tools embedded (0.21.6 shipped) | 107.1 MB | 215 MB | 87 MB (arm64) |
| Slim: no `embedtools` tag, no tools | 28.5 MB | 58.9 MB | 10.7 MB (arm64), 22.2 MB (universal) |
| Partial: lambe, beads-lease, abtop only (no bd, no board) | 37.7 MB | not built | 19.5 MB (arm64) |

The partial build is possible with no code change: `scripts/embed-tools.sh` writes `internal/embedtools/blobs/<platform>/`, and
`//go:embed all:blobs/...` embeds whatever is in the folder. I built it by copying the three small blobs plus `manifest.json` (it
compiles; the extractor would report the two missing blobs as unavailable, which a real partial build would replace with the
"not installed" state below). A real subset build needs the packer to write a manifest that lists only the chosen tools.

Would-be dmgs, an estimate, not a build. The tools are already zstd-compressed (about 78 MB per architecture: board 35.0, bd 33.2,
lambe 5.0, beads-lease 2.9, abtop 0.85) so a dmg does not shrink them again; the rest (Go code, app, Sparkle) compresses about 2.7 to 1.

| Mac dmg | Today (measured, UDZO) | Slim (estimate) | Partial: small three (estimate) |
|---|---|---|---|
| arm64 only | 97.0 MB | about 19 MB | about 28 MB |
| universal | 198.3 MB | about 42 MB | about 60 MB |

Estimate method: today's dmg minus the embedded tool blobs per architecture (97 - 78 = 19; 198 - 2 x 78 = 42). The gzip of the slim
engines above (10.7 / 22.2 MB) fits that, leaving 8 to 20 MB for the Swift app and Sparkle. Fetching adds what the user chooses back:
bd 33 MB and board 35 MB are the cost of the two big ones, per architecture actually used (one, not two). Real sizes need a real
slim dmg through `package-native.sh`; not run.

Honest reading: the bundle is 73% tools. Slim saves about 78 MB on Apple silicon and about 156 MB on a universal install, once. After that
Sparkle deltas already make updates small, so the saving is only the first install (and CI runners, containers, Homebrew bottles).

## Shape

Everything below is the same resolver the engine already has; fetch adds one more source behind it.

### Resolution order, unchanged except one rung

1. `ABACUS_*_BIN` / `*_path` setting (user's own).
2. Built-in copy in `$ABACUS_TOOLS_DIR/<content hash>/<name>` (embedded blob extracted, or a previously fetched copy: same folder).
3. Development sidecar / PATH, development builds only.

A slim build never falls back to a `bd` of another version on `PATH`, for the same reason as today: "never run a mismatched tool".

### CLI

```
abacus tools list                 # name, pinned version, state (built in, installed, not installed, your own), size
abacus tools fetch NAME [NAME...] # or --all; downloads, verifies, installs. Idempotent.
abacus tools remove NAME          # deletes the fetched copy (never a built-in or user-supplied one)
abacus tools verify               # re-hash every installed copy against the pin; says what to do on a mismatch
```

`list` and `verify` work in every build (in a full build everything reads "built in"). `fetch` and `remove` exist only in a slim
build; in a full build they say "this build already includes its tools" and exit 0.

Also: `abacus doctor` gets one row per missing tool: "Board needs its tool. Run `abacus tools fetch board` (33 MB)." In the Mac app,
Settings > Tools lists the same rows with an Install button and a size; no tool names appear in tab bodies, as today.

### Download

- Source: the upstream release asset URL already derivable from `bundled-tools.json` (`repo`, `tag_template`, `asset_template`,
  `assets[platform].asset`), HTTPS only, host allowlist `github.com` and its release CDN (`objects.githubusercontent.com`), redirects
  only inside the allowlist. No other URL is accepted from a setting, env var or the command line.
- Verify: sha256 of the downloaded archive must equal the pinned `assets[platform].sha256`. The upstream `checksums.txt`
  (`checksums_asset`) is fetched and compared as a second, independent line, but only the pin decides: a mismatch with either fails.
  Board is not an upstream binary (compiled with bun from an npm package), so it has no upstream asset to point at: either publish
  slim-tool assets from our own release (same sha256 pin, same attestation) or leave board out of fetch. Decision for the owner;
  the design assumes our own release assets for board and, if wanted, for all tools, so there is one host and one attestation story.
- Where it lands: extract the pinned `member` from the archive into a temp file in `$ABACUS_TOOLS_DIR/<content hash>/`, check length
  and sha256 of the extracted executable against the manifest (the same value the embedded blob is checked against, so the folder name
  means the same thing whether the bytes came from the binary or the network), fsync, rename. Same lock file, same 0700 owner-only
  folder, same refusal of symlinks, foreign owners and group/other-writable paths as `ensure`/`extract` in `internal/core/embedded.go`.
  The code that does this is shared, not copied: the extractor's "write verified bytes atomically" step takes an `io.Reader`.
- Atomic and TOCTOU: download to a temp file in the target folder (same filesystem), verify, then rename; the verified bytes are the
  bytes that run (open once, hash and exec the same file, no re-download after verify). The `.ok` marker and cheap re-verify on use
  already exist and stay.
- Quarantine: use the Go standard library HTTP client from the engine (not a browser, not `NSURLSession` with quarantine
  tagging): files written by a plain process do not get `com.apple.quarantine`, so Gatekeeper does not prompt. If the Mac app drives
  the download it asks the engine (`abacus tools fetch --json`), it does not use URLSession itself. The fetched executable is not
  notarized by us; it runs because it is exec'd by a Developer ID, hardened-runtime, non-sandboxed parent after we verified a pinned
  hash. Hardened Runtime with no `com.apple.security.cs.disable-library-validation` still allows `exec` of a separate unsigned-by-us
  Mach-O (an arm64 binary needs at least an ad-hoc signature; the upstream release binaries are signed or ad-hoc signed, to be
  checked per tool before this ships). Verify on a clean Mac before go.
- Offline, proxies, resume: offline gives "can't reach the download site; the tool stays not installed; try again when online".
  `HTTPS_PROXY`/`NO_PROXY` are honored by the standard client. Resume with an HTTP `Range` request into the temp file keyed by the
  expected sha256 (`<name>.part`), restarted from zero if the server ignores `Range` or the partial's prefix fails the final hash.
  Never resume across a changed pin.
- Disk full: the write fails, the temp file is removed, the message names the folder and the space needed.

### What each state reads like

| Where | Missing tool |
|---|---|
| Mac app tab | "Tasks need an extra download (33 MB). [Install]" in the tab body, one click; progress, then the tab fills in. |
| Mac Settings > Tools | Rows: name, size, state, Install / Remove; offline text above. |
| CLI | "Tasks need one more download (33 MB). Run: abacus tools fetch bd". Exit code 2 (needs setup), never a stack trace. |
| TUI | A line in the tab: "Needs a download. Press `f` to fetch (33 MB)." Press `o` is not used. |
| `abacus doctor` | A row per missing tool with the exact command as the suggested fix; JSON output carries `fix`. |

### Version pinning and upgrades

The new Abacus binary carries the new pins (the manifest is still compiled in; only the bytes are missing). Content-hashed folders
mean an old fetched `bd` is never found by a new Abacus: it looks for `<new hash>/bd`, finds nothing, and shows "not installed".
So a mismatched tool cannot run. After an upgrade the app shows the same Install button once per changed tool (an unchanged
tool keeps its hash and is already there). The existing `pruneOld` removes folders for old hashes. A policy question for the owner:
re-fetch automatically after an upgrade when the user had the tool before? Proposed: yes for a tool that was installed (the user
already opted in), as a visible, cancellable background download, never silent for a tool that was never installed.

### Distribution

| Option | Verdict |
|---|---|
| Separate slim dmg asset (`Abacus-<v>-slim.dmg`) | Smallest first step for Mac. One more build and notarization in `mac-app`, one more item in `SHA256SUMS`. A slim and a full install are different apps with the same bundle id, so they share the Sparkle feed only if the slim build has its own feed URL (`SUFeedURL` in its Info.plist) or its own appcast items with a flavor key; otherwise a slim user would be offered the full dmg. Needs its own feed: `appcast-slim.xml`. |
| Build flag only (`go build` without `-tags embedtools`) | Already exists; this is what Linux packagers and the 28.5 MB number are. Zero release work, no dmg. |
| Homebrew formula variant | `abacus` formula stays full; add `abacus-slim` only on request (formula names are cheap, a variant that conflicts with `abacus` needs `conflicts_with`). A cask `abacus-app@slim` is possible; not a second `abacus-app` cask with options (casks have none). |

The architecture split (arm64 dmg plus Intel dmg) in the earlier note composes: slim arm64 is about 19 MB, which makes it largely unnecessary
for Mac users on Apple silicon. If only one of the two is built, build the arm64 split first; it saves 100 MB for everyone with no
second flavor and no fetch machinery.

### Supply chain

- Pins live in git and are reviewed in the PR that changes them (`scripts/update-bundled-tools.sh`); the downloaded bytes must match
  the pin, so a compromised upstream release or CDN serves bytes that fail the check and nothing runs.
- Attestation: where upstream publishes GitHub artifact attestations (check `gh attestation verify` per repo), `abacus tools verify
  --attestation` could check them; offline verification needs the `gh` CLI or a bundled Sigstore verifier (`sigstore-go` is already in
  go.mod via dependabot, so a library path exists). Treat as a later hardening step, not the first release: the sha256 pin is the
  control, an attestation adds provenance.
- Our own release assets for slim fetch (the board case) are covered by the release provenance attestation we already publish.
- No arbitrary URLs, no redirects off the allowlist, no scripts executed from a download, no `curl | sh`. The archive is read with
  the same size and member-name limits the build uses (`scripts/lib/bundle.sh` logic ported), never extracted wholesale.
- Privacy: the only network traffic is the GET of the pinned asset from GitHub (GitHub sees the IP as with any download). No
  analytics, no "tool installed" ping, no phone-home; stated in `docs/privacy`-style text in the README.

### Failure modes and tests

Go tests with an `httptest` server standing in for the host (the allowlist is a field the test sets, production hard-codes it):
corrupt body (hash mismatch, nothing installed), truncated body (resume completes, or restarts if the prefix is wrong), server
ignores `Range`, 404 / 500 / redirect off the allowlist, slow server with context cancel, disk full (a failing `io.Writer`, the
existing `SetExtractWriterForTest` hook), a symlink or foreign-owned target folder (refused, same as extraction), two concurrent
fetches (one wins, lock), pin changed between start and finish, `checksums.txt` disagreeing with the pin. UI text is asserted on
the plain strings above, never an error type name. A Mac fixture covers the Settings > Tools rows (`make check-mac-fixtures`).

## Mac App Store

Not possible with this design, and fetch does not make an App Store build possible either: the App Store requires the sandbox,
forbids downloading and executing code that changes the app's features, and bundles must contain all executables signed with the
store's certificate. Abacus is Developer ID, Hardened Runtime, not sandboxed (no entitlements), distributed by dmg, Sparkle and the
cask, which is what makes runtime download and exec allowed at all. A store edition would be a different product (bundled tools only,
sandboxed, no subprocess exec outside the bundle).

## Docs touchpoints (when built)

`docs/built-in-tools.md` ("Nothing is fetched at run time" becomes "except `abacus tools fetch` in the slim build", plus where fetched
tools live), `docs/where-abacus-writes.md` (the tools folder gains `*.part` temp files, the lock, and the network access it makes),
README install section (a "Smaller download" paragraph and the slim dmg link), `docs/platforms.md`, `apps/mac/README.md`,
`docs/reproducible-builds.md` (slim build checks), CHANGELOG, `abacus doctor` docs.

## Effort and sequencing

After 0.22.0 ships and the deltas are proven in the wild; if repeat-update size is what users feel, this may never matter.

1. CLI only, slim build only (about 2 to 3 days): `tools list|fetch|remove|verify`, the shared atomic writer, allowlist and tests,
   `doctor` rows, a `make build-slim` target and a Linux/Homebrew-free `go build` doc. No Mac UI. Verifiable on the mini.
2. Mac Settings > Tools page plus tab-body install prompts (about 2 days): Swift reads `abacus tools list --json`, calls fetch.
3. Slim dmg, its own appcast feed, cask variant (about 2 days, and a notarization run).
4. Attestation verify, board as our own release asset, resume polish (about 2 days).

## Go / no-go

- Do not make slim the default and do not remove the bundled tools: first launch works offline with nothing to install.
- Apple silicon first-install size is 97 MB; the arm64-only dmg in the earlier note buys 100 MB for everyone with no new runtime
  surface. Do that before any fetch work if first-install size is the goal.
- Go for step 1 only when someone needs it (CI images, containers, Linux packagers, locked-down Macs): a CLI `abacus tools fetch`
  behind the slim build. It is small, testable offline with `httptest`, and does not touch the Mac app or the release.
- No-go on a Mac GUI flavor (steps 2 and 3) until step 1 has real users, because it costs a second dmg, a second appcast and a
  second support story for about 78 MB on a one-time download.

## Not verified

Sizes above are builds on this Mac; the dmg numbers are derived, not measured. Upstream attestations, per-tool signing of the
upstream executables under Hardened Runtime, and the quarantine behavior of a fetched binary on a clean Mac were not checked.
