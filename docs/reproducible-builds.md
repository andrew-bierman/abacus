# Reproducible builds

The release archives are reproducible: the same source commit and the same pinned tools give the same bytes, so
anyone can rebuild an archive and compare its sha256 with the one in `SHA256SUMS`.

## What makes it so

| Source of variation | Fixed by |
| --- | --- |
| Build paths | `go build -trimpath` |
| VCS stamp (revision, time, dirty flag) | `-buildvcs=false`; the version is stamped by `-ldflags -X main.version=VERSION` |
| Symbol and debug tables, linker build ID | `-ldflags "-s -w"`; Go derives the build ID from the content |
| cgo, host C toolchain | `CGO_ENABLED=0` |
| Time in the archive | `SOURCE_DATE_EPOCH` (default: the commit time of the checked-out source, which in a release is the tag commit); `scripts/package-release.sh` writes the archives with `internal/release/cmd/reprotar`: entries sorted by name, every mtime the epoch, no owner, no gzip name or time (bsdtar and GNU tar differ in all of these) |
| The built-in tools | Each is a pinned release file checked against its sha256 in `bundled-tools.json`; the Board CLI is compiled by bun from the committed lockfile and the verified bun runtime (also pinned). They are compressed by `internal/embedtools/packer` with a fixed encoder, so the same inputs give the same blobs |

What is not covered: the Go toolchain version (use the one in `go.mod`; a different compiler can emit different code),
and the signed macOS files. A macOS archive and the Mac app's disk image carry an Apple code signature and a notarization
ticket, which contain timestamps, so the signed darwin archives and `Abacus-VERSION-universal.dmg` cannot be rebuilt
byte for byte. Their unsigned inputs are reproducible: compare the unsigned darwin archive from the workflow run (the
`unsigned-archives` artifact) with your own build, or compare the Linux archives, which are not re-signed.

## Check it yourself

From a clean checkout of the release tag (the Go version from `go.mod`, plus `jq`, `bun` at the version in
`bundled-tools.json` and `npm`):

```sh
git checkout vX.Y.Z
ABACUS_PUBLIC_DOWNLOADS=1 scripts/package-release.sh X.Y.Z --platforms linux-amd64 --out "$HOME/.cache/abacus-repro/dist"
grep linux_amd64 "$HOME/.cache/abacus-repro/dist/SHA256SUMS"      # compare with the release's SHA256SUMS
```

`scripts/check-reproducible.sh VERSION DIST_DIR [PLATFORM]` automates the same comparison against a build you already made:
it exports `HEAD` with `git archive` into a scratch directory with a different path, builds the platform there with the same
`SOURCE_DATE_EPOCH` and compares the two sha256 values.

## What CI checks

The `build` job of the release workflow runs `scripts/check-reproducible.sh` for `linux/amd64` right after packaging: it
rebuilds that one archive from a copy of the source in another directory and fails the release if the sha256 differs. One
platform, on the runner that already built the archives, so it costs a few minutes of the existing job and no extra runner.
`internal/release` tests run the same check against fake tools, and check that the packaging step sets the epoch, that a
different epoch changes the archive and that a bad one is refused.

## Evidence

Built twice from the same commit with `scripts/package-release.sh` (all four platforms), in two different directories, with
a warm and with an empty Go build cache, on macOS arm64 with Go 1.26.11 and bun 1.4.4: the four archives, `SHA256SUMS`,
`EMBEDDED_TOOLS.md` and `tool-deps.json` were byte-identical.
