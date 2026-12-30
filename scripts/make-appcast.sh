#!/usr/bin/env bash
# Make the Sparkle appcast for one release: sign the notarized disk image with the EdDSA key and write appcast.xml.
#
#   scripts/make-appcast.sh VERSION DMG OUT_FILE
#
# Optional, for delta updates (small downloads):
#   PREVIOUS_DMG_DIR          a directory holding the Abacus-X.Y.Z-universal.dmg files of earlier releases. The newest three
#                             older than VERSION get a delta each (generate_appcast writes them, signs them with the same key
#                             and lists them under <sparkle:deltas>); they are copied next to OUT_FILE and must be published
#                             with it. A previous image that cannot be mounted or whose app has another version is skipped with a
#                             warning, and if delta generation fails altogether the feed is written with the full image only
#                             (a warning, never a failed release: every update is then a full download, the same as before deltas).
#   DELTA_TIMEOUT_SECONDS     how long delta generation may take before it is stopped and the feed is written with the
#                             full image only (default 600). A delta across a large gap in versions is slow and saves
#                             little: 0.22.4 to 0.101.4 took over 8 minutes for a 140 MB delta of a 205 MB image.
#   RELEASES_FILE             passed to verify-appcast.sh --releases: the versions that exist as releases.
#
# Needs macOS (generate_appcast mounts the image to read the app's version and minimum macOS) and:
#   SPARKLE_BIN               directory holding Sparkle's generate_appcast (the one from the pinned Sparkle package:
#                             apps/mac/.build/artifacts/sparkle/Sparkle/bin after `swift package resolve`)
#   SPARKLE_ED_PRIVATE_KEY    the EdDSA private key (the SPARKLE_ED_PRIVATE_KEY Actions secret). Read from the
#                             environment only, handed to generate_appcast on stdin; never printed or written to disk.
# A delta is computed from the old app to the new app, both taken from the notarized, stapled disk images that ship (Sparkle
# patches the installed bundle, whose stapled ticket is part of it). The feed holds one entry: the release being made. Sparkle only needs the newest, and the stable URL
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

warn() { if [ -n "${GITHUB_ACTIONS:-}" ]; then echo "::warning title=no Sparkle deltas::make-appcast: $*"; else echo "make-appcast: warning: $*" >&2; fi; }
newest="Abacus-$version-universal.dmg"

# The previous releases' images that can serve as the from-side of a delta: the newest three older than VERSION.
prevs=()
if [ -n "${PREVIOUS_DMG_DIR:-}" ]; then
  [ -d "$PREVIOUS_DMG_DIR" ] || die "PREVIOUS_DMG_DIR $PREVIOUS_DMG_DIR is not a directory"
  while IFS= read -r v; do
    f="$PREVIOUS_DMG_DIR/Abacus-$v-universal.dmg"
    mnt="$(mktemp -d "${TMPDIR:-/tmp}/abacus-prev.XXXXXX")"
    got=""
    if hdiutil attach -readonly -nobrowse -noverify -mountpoint "$mnt" "$f" >/dev/null 2>&1; then
      got="$(plutil -extract CFBundleVersion raw "$mnt/Abacus.app/Contents/Info.plist" 2>/dev/null || true)"
      hdiutil detach -quiet "$mnt" >/dev/null 2>&1 || hdiutil detach -force -quiet "$mnt" >/dev/null 2>&1 || true
    fi
    rmdir "$mnt" 2>/dev/null || true
    if [ "$got" = "$v" ]; then prevs+=("$f"); else warn "skipping the $v disk image for deltas: its app could not be read (CFBundleVersion '$got')"; fi
  done < <(for f in "$PREVIOUS_DMG_DIR"/Abacus-*-universal.dmg; do
      [ -e "$f" ] || continue
      v="${f##*/Abacus-}"; v="${v%-universal.dmg}"
      [[ "$v" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || continue
      [ "$v" != "$version" ] && [ "$(printf '%s\n%s\n' "$v" "$version" | sort -V | tail -n1)" = "$version" ] && echo "$v"
    done | sort -V | tail -n3)
fi

delta_limit="${DELTA_TIMEOUT_SECONDS:-600}"
[[ "$delta_limit" =~ ^[0-9]+$ ]] && [ "$delta_limit" -gt 0 ] || die "bad DELTA_TIMEOUT_SECONDS '$delta_limit'"
work=""
trap '[ -z "$work" ] || rm -rf "$work"' EXIT
# generate: write the feed (and the deltas, when previous images are given) into a fresh work directory.
# With DELTA_LIMIT set to a number of seconds, generate_appcast is stopped after that long and generate fails.
generate() {
  [ -z "$work" ] || rm -rf "$work"
  work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-appcast.XXXXXX")"
  ln -s "$(cd "$(dirname "$dmg")" && pwd)/$newest" "$work/$newest"
  for f in "$@"; do ln -s "$(cd "$(dirname "$f")" && pwd)/$(basename "$f")" "$work/$(basename "$f")"; done
  "$here/release-notes-html.sh" "$version" > "$work/Abacus-$version-universal.html"
  # --maximum-versions 1: one entry (older images only feed the deltas; their entries would carry this release's URLs).
  printf '%s' "$SPARKLE_ED_PRIVATE_KEY" | "$gen" --ed-key-file - --embed-release-notes --disable-signing-warning \
    --maximum-versions 1 --maximum-deltas 3 \
    --download-url-prefix "https://github.com/andrew-bierman/abacus/releases/download/v$version/" \
    -o "$work/appcast.xml" "$work" >&2 &
  local pid=$! rc=0
  if [ -n "${DELTA_LIMIT:-}" ]; then
    # The watchdog checks every 5 seconds, so it ends by itself soon after generate_appcast does.
    ( waited=0
      while [ "$waited" -lt "$DELTA_LIMIT" ]; do kill -0 "$pid" 2>/dev/null || exit 0; sleep 5; waited=$((waited + 5)); done
      kill "$pid" 2>/dev/null ) &
  fi
  wait "$pid" || rc=$?
  return "$rc"
}
if [ "${#prevs[@]}" = 0 ]; then
  [ -z "${PREVIOUS_DMG_DIR:-}" ] || warn "no earlier disk image to build deltas from: every update is a full download"
  generate
elif ! DELTA_LIMIT="$delta_limit" generate "${prevs[@]}"; then
  warn "generate_appcast failed with the earlier disk images or took longer than ${delta_limit}s; publishing the full disk image only (no deltas)"
  generate
fi
# A feed whose entry is not signed or whose deltas disagree with the files fails the release here.
verify=("$here/verify-appcast.sh" "$work/appcast.xml" "$version" --assets "$work")
[ -z "${RELEASES_FILE:-}" ] || verify+=(--releases "$RELEASES_FILE")
"${verify[@]}"
shopt -s nullglob
deltas=("$work"/*.delta)
outdir="$(dirname "$out")"
for d in ${deltas[@]+"${deltas[@]}"}; do cp "$d" "$outdir/"; done
mv "$work/appcast.xml" "$out"
