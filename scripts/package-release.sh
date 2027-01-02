#!/usr/bin/env bash
# Build the release archives: one abacus binary per platform, with its license and notices.
#
#   scripts/package-release.sh VERSION [--platforms "darwin-arm64 linux-amd64"] [--out DIR]
#
# For each platform it builds abacus with `go build` (no tools are bundled: add-ons are
# installed on demand with `abacus addon install`, pinned and sha256-verified) and lays
# the archive out as
#   abacus_VERSION_OS_ARCH/{abacus, LICENSE, THIRD_PARTY_NOTICES.md}
# THIRD_PARTY_NOTICES.md holds the license texts of the Go code linked into that platform's
# binary (scripts/lib/golicenses.sh); the build fails when a linked module has no license file.
# Archives are built in a work directory and moved into DIR only after every platform
# succeeded, so DIR never holds a partial release. Nothing is published, tagged or
# uploaded; the maintainer does that with the files left in DIR.
#
# Environment: SOURCE_DATE_EPOCH (default: the commit time of the source; see
# docs/reproducible-builds.md) and, for tests, ABACUS_PACKAGE_PREBUILT_BIN (an existing
# binary to use instead of running go build).
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="$root/dist"
platforms="darwin-amd64 darwin-arm64 linux-amd64 linux-arm64"
# shellcheck source=lib/golicenses.sh
source "$root/scripts/lib/golicenses.sh"

[ $# -ge 1 ] || { echo "usage: $0 VERSION [--platforms \"darwin-arm64 ...\"] [--out DIR]" >&2; exit 2; }
version="${1#v}"; shift
while [ $# -gt 0 ]; do
  case "$1" in
    --platforms) platforms="${2:?}"; shift 2 ;;
    --out) out="${2:?}"; shift 2 ;;
    *) echo "unknown argument $1" >&2; exit 2 ;;
  esac
done
[[ "$version" =~ ^[0-9A-Za-z][0-9A-Za-z._-]*$ ]] || { echo "bad version '$version'" >&2; exit 2; }
need() { command -v "$1" >/dev/null 2>&1 || { echo "need $1" >&2; exit 1; }; }
need go
need tar
# sha256_of prints a file's sha256: GNU sha256sum on Linux, BSD shasum on macOS.
sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	else
		echo "need sha256sum or shasum" >&2; exit 1
	fi
}
# Reproducible builds (docs/reproducible-builds.md): every timestamp is SOURCE_DATE_EPOCH,
# by default the commit time of the checked-out source (the tag commit in a release).
if [ -z "${SOURCE_DATE_EPOCH:-}" ]; then
  SOURCE_DATE_EPOCH="$(git -C "$root" log -1 --format=%ct 2>/dev/null)" \
    || { echo "SOURCE_DATE_EPOCH is not set and the source has no git commit to take it from" >&2; exit 1; }
fi
[[ "$SOURCE_DATE_EPOCH" =~ ^[0-9]+$ ]] || { echo "SOURCE_DATE_EPOCH must be seconds since 1970, not '$SOURCE_DATE_EPOCH'" >&2; exit 1; }

mkdir -p "$out"
rm -f "$out/SHA256SUMS" # a stale file must never describe a different build
tmp_root="${TMPDIR:-$HOME/.cache/abacus-addons/tmp}"
mkdir -p "$tmp_root" # a fresh build server has no such folder
work="$(mktemp -d "$tmp_root/abacus-package.XXXXXX")"
trap 'rm -rf "$work"' EXIT
mkdir "$work/out"

for p in $platforms; do
  case "$p" in
    darwin-amd64|darwin-arm64|linux-amd64|linux-arm64) ;;
    *) echo "unknown platform $p (want darwin-amd64, darwin-arm64, linux-amd64 or linux-arm64)" >&2; exit 1 ;;
  esac
  os="${p%-*}"; arch="${p#*-}"
  name="abacus_${version}_${os}_${arch}"
  stage="$work/$name"
  mkdir -p "$stage"
  echo "== $name"
  if [ -n "${ABACUS_PACKAGE_PREBUILT_BIN:-}" ]; then
    cp "$ABACUS_PACKAGE_PREBUILT_BIN" "$stage/abacus"
  else
    # -trimpath and -buildvcs=false keep the checkout path and VCS state out of the binary;
    # -s -w drops the symbol and DWARF tables; cgo is off. The one input that varies is
    # the version, which is the tag.
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -C "$root" -trimpath -buildvcs=false \
      -ldflags "-s -w -X main.version=$version" -o "$stage/abacus" ./cmd/abacus
  fi
  cp "$root/LICENSE" "$stage/"
  go_notices "$root" "$os" "$arch" >"$stage/THIRD_PARTY_NOTICES.md" ||
    { echo "cannot write the third-party notices for $p" >&2; exit 1; }
  chmod 0644 "$stage/LICENSE" "$stage/THIRD_PARTY_NOTICES.md"
  chmod 0755 "$stage/abacus"
  find "$stage" -type d -exec chmod 0755 {} +
  echo "   abacus binary: $(wc -c <"$stage/abacus" | tr -d ' ') bytes"
  # Sorted entries, every mtime SOURCE_DATE_EPOCH, no owner, no gzip name or time
  # (bsdtar and GNU tar differ).
  go run -C "$root" ./internal/release/cmd/reprotar -epoch "$SOURCE_DATE_EPOCH" -o "$work/out/$name.tar.gz" -C "$work" "$name"
  rm -rf "$stage"
done

( cd "$work/out" && for p in $platforms; do f="abacus_${version}_${p%-*}_${p#*-}.tar.gz"; echo "$(sha256_of "$f")  $f"; done >SHA256SUMS )
for f in "$work"/out/*; do mv -f "$f" "$out/"; done
for p in $platforms; do f="abacus_${version}_${p%-*}_${p#*-}.tar.gz"; echo "   $(du -h "$out/$f" | cut -f1)  $out/$f"; done
echo "wrote $out/SHA256SUMS"
