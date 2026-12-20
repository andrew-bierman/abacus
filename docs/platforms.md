# Platforms

| Platform | Support | How |
| --- | --- | --- |
| macOS, Apple silicon (arm64) | Supported | Release archive, Homebrew, the Mac app |
| macOS, Intel (x86_64) | Supported | Release archive, Homebrew, the Mac app (the disk image is universal) |
| Linux, amd64 | Supported | Release archive, installer |
| Linux, arm64 | Supported | Release archive, installer (the archive is run on a native arm64 runner before every release) |
| Windows | Through WSL2 only | Install the Linux release inside a WSL2 distribution (below) |
| Native Windows (`abacus.exe`) | Not supported, not shipped | See "Why not native Windows" |
| Mac App Store / TestFlight | Not supported, not shipped | See "Mac app distribution: Developer ID only" |

## Windows through WSL2

WSL2 runs the Linux release as it is, so everything Linux has works: the terminal cockpit, the CLI, every built-in tool,
Queues, Leases and the agent monitor.

1. In a WSL2 distribution (Ubuntu is what to try first), run the installer from a WSL shell, not from PowerShell:
   `curl -fsSL https://raw.githubusercontent.com/andrew-bierman/abacus/main/scripts/install.sh | bash`.
   It reads `uname`, so inside WSL2 it picks the Linux archive for the distribution's CPU (`x86_64` or `aarch64`),
   checks the sha256 and installs `~/.local/bin/abacus`. If the shell does not find it, the installer prints the PATH
   line to add.
2. Keep your projects and the abacus home on the Linux file system (under `~`, for example `~/code/project`), not under
   `/mnt/c`. abacus unpacks its tools into `~/.abacus/tools` and refuses to run a tool whose file or folder is
   world-writable, group-writable or owned by another user; an abacus home under `/mnt/c` (for example `ABACUS_HOME=/mnt/c/...`) is not supported: the default `/mnt/c` mount reports every
   file as mode 0777, which those checks refuse. The Linux home is also much faster for the tracker.
3. Run it in Windows Terminal (or any terminal attached to the distribution): `abacus`, `abacus doctor`, `abacus update`.
   `abacus update` replaces the Linux binary inside WSL2 and picks the Linux archive.

What it sees: only what runs inside that distribution. Coding agents running natively on Windows, or in another
distribution, are not listed, and their session files are not read.

Not tested on a real WSL2 machine by the project: the steps above follow from the installer (`scripts/install.sh`), the
sidecar checks (`internal/core/locate.go`) and the release archives, which are tested on Linux amd64 and arm64.

## Why not native Windows

`GOOS=windows go build ./cmd/abacus` succeeds (amd64 and arm64), and `GOOS=windows go build ./...` builds every package.
`go vet ./...` for Windows fails only in two test files that call `syscall.Mkfifo` and `syscall.Flock`
(`internal/bd/live_test.go`, `internal/core/embedded_review_test.go`). That is not a supported build, because:

- The seams that guard safety are no-ops there. The `_other.go` files under `internal/core` and `internal/bd` provide no
  cross-process locks (config writes, the tool unpack, the workspace repair, the tree lock), no process-group kill on
  cancel or timeout, and a tracker-trust check that refuses nothing (`UntrustedDir`). Another `abacus` running at the same
  time, or a stuck child, is not handled the way it is on Unix.
- File ownership cannot be read (`ownerUID` always answers "unknown"), so the sidecar-tool checks in `internal/core/locate.go`
  refuse ("ownership cannot be verified"): the safe failure, but it means the checks cannot pass.
- No tool set exists for it. `go build -tags embedtools` fails for Windows, `bundled-tools.json` pins four platforms, and
  the tools abacus coordinates (the tracker `bd` with its Dolt database, Queues, Leases, the Board CLI, `abtop`, Rex) are
  Unix-first and have no verified Windows build.
- Only the process list is read there, with an estimated load average.

Making it real would mean implementing locks, process groups and an ACL ownership check, finding or building Windows
tools, a zip packaging path, and running the whole suite on a Windows runner. None of that has a user waiting for it, so
the decision is recorded instead: **WSL2 is the Windows story**, and a native build would be reconsidered only with an
owner request and those four pieces (the Windows plan in `docs/design/2026-11-22-1900-plan-windows-support.md` lists
them). The roadmap's D6 and L1 items stay as that record.

## Mac app distribution: Developer ID only

The native Mac app (`apps/mac`) is formally scoped to **direct Developer ID distribution only**: a signed,
Apple-notarized universal `.dmg`, EdDSA-signed Sparkle updates (`appcast.xml`), and the Homebrew Cask
(`brew install --cask andrew-bierman/tap/abacus-app`). It is **not** shipped on the Mac App Store or TestFlight
(Roadmap `D5`, `L7`; [#337](https://github.com/andrew-bierman/abacus/issues/337)).

Four concrete blockers prevent Mac App Store / TestFlight distribution for the current architecture:

1. **Placeholder bundle identifier.** `apps/mac/project.yml` uses `local.abacus.mac` rather than a registered
   reverse-DNS App Store Connect identifier (`com.biermancollective.*`).
2. **Missing export compliance and privacy manifest.** `ITSAppUsesNonExemptEncryption` is absent from
   `apps/mac/Config/Info.plist`, and there is no `PrivacyInfo.xcprivacy`.
3. **Unsandboxed execution and Sparkle auto-updates.** The app is intentionally unsandboxed (no `.entitlements` or
   `com.apple.security.app-sandbox`) so it can execute the bundled `abacus` helper and pinned CLI tools against user
   project trackers, and it embeds Sparkle (`SUFeedURL` / `SUPublicEDKey`). Both are incompatible with Mac App Store
   and TestFlight rules.
4. **No App Store Connect pipeline or assets.** There is no MAS/TestFlight workflow, Apple Distribution / Mac
   Installer certificate setup, or App Store Connect listing metadata and screenshots.

Any future Mac App Store or TestFlight release would require a separate sandboxed Viewer flavor without Sparkle, as
analyzed in [docs/design/2026-12-20-thin-abacus.md](design/2026-12-20-thin-abacus.md).
