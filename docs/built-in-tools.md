# Add-ons

abacus is a small binary. The tools it composes — bd (Beads), lambe, beads-lease,
the Vercel Board CLI and abtop — are **opt-in add-ons**, not built in. Nothing is
fetched at run time unless you ask for it, and no tool is required: with none
installed, abacus still works (demo data, local tasks, your own commands).

| Add-on | Version | License | Install |
| --- | --- | --- | --- |
| bd, [Beads](https://github.com/steveyegge/beads) | 1.3.4 | MIT | `abacus addon install bd` |
| [Lambe](https://github.com/andrew-bierman/lambe) | 0.25.2 | GPL-3.0 | `abacus addon install lambe` |
| [beads-lease](https://github.com/andrew-bierman/beads-lease) | 0.3.1 | MIT | `abacus addon install beads-lease` |
| Vercel Board CLI, [`@vercel/board`](https://github.com/vercel/board) | 0.54.0 | Apache-2.0 | `PATH` / `board_path` (no upstream release binary; see below) |
| [abtop](https://github.com/graykode/abtop) (optional: the Agents tab works without it) | 0.5.5 | MIT | `abacus addon install abtop` |

Pins (version, download URL, sha256) are compiled into abacus in
`internal/core/pins.go`. An install downloads the pinned asset, checks its
sha256, and stores it under `<ToolsDir>/addons/<name>/` (default
`$XDG_DATA_HOME/abacus/tools/addons/`). The same store, ownership/mode checks,
atomic writes and locking the old embedded extraction used are reused.

## Resolution order

First match wins, one resolver for all tools:

1. an explicit `ABACUS_BD_BIN`, `ABACUS_LAMBE_BIN`, `ABACUS_BEADSLEASE_BIN` or
   `ABACUS_BOARD_BIN` (or the matching `bd_path`, `lambe_path`,
   `beads_lease_path`, `board_path` setting; the variable wins) — you chose it,
   so abacus runs it as is, unverified;
2. an installed add-on (`abacus addon install <name>`);
3. a development build only: a sidecar folder next to the executable
   (`bundled/`, `../libexec/abacus`), then the `PATH`.

If the add-on copy cannot be set up, the tool is unavailable and Doctor says
why. A tool previously extracted by an older abacus under
`<ToolsDir>/<hash>/<name>` is reused only when its bytes hash to the
compiled-in extracted-binary hash for this platform; any other bytes are
ignored, not trusted.

## Commands

```sh
abacus addon list            # every add-on, installed or not
abacus addon install bd       # pinned, sha256-verified
abacus addon remove bd
```

In the terminal UI, Doctor's components view has an `i` key that installs the
first absent pinned add-on. The Mac app and web UI show the same add-on state
through `abacus serve` / `abacus doctor --json` (`overview.addons`).

## The Board CLI

`board` has no upstream release binary, so there is nothing to download and no
sha256 to check. Put `board` on your `PATH` (or set `ABACUS_BOARD_BIN` /
`board_path`), or run `npm install -g @vercel/board@0.54.0` (the pinned
version). `abacus addon install board` prints that command instead of
pretending to download. When it is absent, Board features say how to add it;
nothing else depends on it.

## Write your own

A program that meets the [tool contract](tool-contract.md) can replace a
known tool by config alone — no abacus code change. Set the matching
`*_path` setting (for example `bd_path`, or `ABACUS_BD_BIN`) to the program
and abacus runs it as a subprocess, exactly like bd or lambe. The example in
`examples/tools/hello-tool.sh` proves this for the bd-shaped tracker surface
(`version`, `status`, `list`, `doctor`): `TestExampleToolPlugsInByConfigThroughRealCommands`
configures it through `bd_path` only and drives the real `abacus doctor` and
`abacus tasks` commands.

Plainly, what config alone cannot express yet: there is no `[[tools]]`
entry and no way to register a brand-new tool name or a new domain. The
five known tools (`bd`, `lambe`, `beads-lease`, `board`, `abtop`) each have a
`*_path` key; a sixth tool, or a tool for a new domain, needs a code change
to add its key and its module. The fuller GitHub Issues proof is a later
PR.

## License policy

`docs/license-policy.json` lists the license ids abacus accepts and refuses, the
SPDX id of every Go module linked into `cmd/abacus`, and the add-ons with a
pending decision (`exceptions`). The gate is
`go test ./internal/release -run TestLicenseGate`. The release SBOM lists the
add-on pins (name, version, license, sha256 of each pinned download) via
`scripts/sbom-add-tools.sh` and `internal/release/cmd/pins`.

## How the binary is built

`make build` is a plain `go build -o bin/abacus ./cmd/abacus`. The release
workflow builds the four archives the same way; there is no embed step and no
bun. Each release archive carries `THIRD_PARTY_NOTICES.md`, the license texts of
the Go code linked into that platform's binary, generated from `go list -deps`
by `scripts/lib/golicenses.sh` (packaging fails on a module with no license
file). The `.deb` and `.rpm` install it, and the Mac app adds Sparkle's license
to it. `abacus licenses` lists the add-on pins.
