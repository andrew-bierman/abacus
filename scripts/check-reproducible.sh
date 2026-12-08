#!/usr/bin/env bash
# Rebuild one release archive from a copy of the source in a different directory and require the same sha256.
#
#   scripts/check-reproducible.sh VERSION DIST_DIR [PLATFORM]     (PLATFORM defaults to linux-amd64)
#
# DIST_DIR holds the archive scripts/package-release.sh already wrote. This exports HEAD with `git archive` into a
# scratch directory (so the checkout path, VCS state and build cache cannot matter), builds the same platform there
# with the same SOURCE_DATE_EPOCH (the commit time of HEAD) and compares the two archives byte for byte by sha256.
# The pinned tools come from the same download cache (ABACUS_BUNDLE_CACHE, default .cache/bundle; every download is
# checked against its pin), the Board CLI is built again. Exit 1 and both hashes if they differ. docs/reproducible-builds.md.
set -euo pipefail
die() { echo "check-reproducible: $*" >&2; exit 1; }
[ $# -ge 2 ] && [ $# -le 3 ] || die "usage: $0 VERSION DIST_DIR [PLATFORM]"
version="${1#v}"; dist="$2"; platform="${3:-linux-amd64}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
name="abacus_${version}_${platform%-*}_${platform#*-}.tar.gz"
[ -f "$dist/$name" ] || die "$dist/$name does not exist (run scripts/package-release.sh first)"
sha() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

epoch="$(git -C "$root" log -1 --format=%ct)"
work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-repro.XXXXXX")"
trap 'rm -rf "$work"' EXIT
mkdir "$work/a-different-directory"
git -C "$root" archive HEAD | tar -x -C "$work/a-different-directory"
export ABACUS_BUNDLE_CACHE="${ABACUS_BUNDLE_CACHE:-$root/.cache/bundle}"
SOURCE_DATE_EPOCH="$epoch" "$work/a-different-directory/scripts/package-release.sh" "$version" --platforms "$platform" --out "$work/dist"

first="$(sha "$dist/$name")"; second="$(sha "$work/dist/$name")"
if [ "$first" != "$second" ]; then
  echo "NOT reproducible: $name" >&2
  echo "  built in $root: $first" >&2
  echo "  rebuilt in a different directory: $second" >&2
  exit 1
fi
echo "reproducible: $name $first"
