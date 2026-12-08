#!/usr/bin/env bash
# Make the Sparkle appcast for one release: sign the notarized disk image with the EdDSA key and write appcast.xml.
#
#   scripts/make-appcast.sh VERSION DMG OUT_FILE
#
# Needs macOS (generate_appcast mounts the image to read the app's version and minimum macOS) and:
#   SPARKLE_BIN               directory holding Sparkle's generate_appcast (the one from the pinned Sparkle package:
#                             apps/mac/.build/artifacts/sparkle/Sparkle/bin after `swift package resolve`)
#   SPARKLE_ED_PRIVATE_KEY    the EdDSA private key (the SPARKLE_ED_PRIVATE_KEY Actions secret). Read from the
#                             environment only, handed to generate_appcast on stdin; never printed or written to disk.
# The feed holds one entry: the release being made. Sparkle only needs the newest, and the stable URL
# releases/latest/download/appcast.xml always serves the latest release's file. The release notes are that
# version's CHANGELOG.md section (scripts/release-notes-html.sh), embedded in the entry. The image is the update
# archive: it is already signed, notarized and stapled, so one file serves people and the updater, and the signature
# covers exactly the bytes that are attested and listed in SHA256SUMS. The result is checked by scripts/verify-appcast.sh.
set -euo pipefail
die() { echo "make-appcast: $*" >&2; exit 1; }
[ "$#" = 3 ] || die "usage: $0 VERSION DMG OUT_FILE"
version="$1"; dmg="$2"; out="$3"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "bad version '$version'"
[ "$(basename "$dmg")" = "Abacus-$version-universal.dmg" ] || die "expected Abacus-$version-universal.dmg, got $(basename "$dmg")"
[ -f "$dmg" ] || die "$dmg does not exist"
[ -n "${SPARKLE_ED_PRIVATE_KEY:-}" ] || die "SPARKLE_ED_PRIVATE_KEY is not set"
gen="${SPARKLE_BIN:?SPARKLE_BIN is not set}/generate_appcast"
[ -x "$gen" ] || die "no generate_appcast in $SPARKLE_BIN"
here="$(cd "$(dirname "$0")" && pwd)"
[ ! -e "$out" ] || die "$out already exists"

work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-appcast.XXXXXX")"
trap 'rm -rf "$work"' EXIT
cp "$dmg" "$work/"
"$here/release-notes-html.sh" "$version" > "$work/Abacus-$version-universal.html"
printf '%s' "$SPARKLE_ED_PRIVATE_KEY" | "$gen" --ed-key-file - --embed-release-notes --disable-signing-warning \
  --download-url-prefix "https://github.com/andrew-bierman/abacus/releases/download/v$version/" \
  -o "$work/appcast.xml" "$work" >&2
mv "$work/appcast.xml" "$out"
"$here/verify-appcast.sh" "$out" "$version"
