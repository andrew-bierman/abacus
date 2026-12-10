#!/usr/bin/env bash
# Check an appcast before it is published (and, with --check-urls, after).
#
#   scripts/verify-appcast.sh APPCAST VERSION [--newer-than PREVIOUS_VERSION] [--assets DIR] [--releases FILE] [--check-urls]
#
# One entry for VERSION whose bundle version (sparkle:version, which Sparkle compares with the installed app's
# CFBundleVersion) and display version are VERSION, a download URL that is the release's disk image over https, a
# signature and a length, a minimum macOS, and release notes. With --newer-than, VERSION must sort after PREVIOUS_VERSION
# (the check that an installed older app sees the update).
#
# The entry may list delta updates (<sparkle:deltas>): each must be a .delta file of this release over https, name an
# older X.Y.Z in sparkle:deltaFrom (once each), and carry a signature and a length. The full disk image stays the
# fallback, so a feed with no deltas is valid: it prints a warning (a GitHub Actions ::warning:: annotation in CI) because
# every update is then a full download.
#   --assets DIR     the files that will be published: the disk image and every delta must exist there with a size equal to
#                    the length in the feed (Sparkle rejects an update whose length differs).
#   --releases FILE  the versions that exist as releases, one per line (with or without a leading v): every delta's
#                    from-version must be one of them.
#   --check-urls     every url answers a HEAD request with success (only after the release is published).
set -euo pipefail
die() { echo "verify-appcast: $*" >&2; exit 1; }
usage="usage: $0 APPCAST VERSION [--newer-than PREVIOUS] [--assets DIR] [--releases FILE] [--check-urls]"
[ "$#" -ge 2 ] || die "$usage"
file="$1"; version="$2"; shift 2
prev=""; assets=""; releases=""; check_urls=false
while [ "$#" -gt 0 ]; do
  case "$1" in
    --newer-than) [ "$#" -ge 2 ] || die "$usage"; prev="$2"; shift 2 ;;
    --assets) [ "$#" -ge 2 ] || die "$usage"; assets="$2"; shift 2 ;;
    --releases) [ "$#" -ge 2 ] || die "$usage"; releases="$2"; shift 2 ;;
    --check-urls) check_urls=true; shift ;;
    *) die "unknown option $1" ;;
  esac
done
[ -s "$file" ] || die "$file is empty or missing"
command -v xmllint >/dev/null || die "xmllint is needed"
xmllint --noout "$file" || die "not well-formed XML"
x() { xmllint --xpath "string($1)" "$file" 2>/dev/null; }
ns="//*[local-name()='item']"
[ "$(xmllint --xpath "count($ns)" "$file")" = 1 ] || die "expected exactly one item"
enc="$ns/*[local-name()='enclosure']"
[ "$(x "$ns/*[local-name()='version']")" = "$version" ] || die "sparkle:version is not $version"
[ "$(x "$ns/*[local-name()='shortVersionString']")" = "$version" ] || die "sparkle:shortVersionString is not $version"
base="https://github.com/andrew-bierman/abacus/releases/download/v$version"
want="$base/Abacus-$version-universal.dmg"
[ "$(x "$enc/@url")" = "$want" ] || die "enclosure url is not $want"
[ -n "$(x "$enc/@*[local-name()='edSignature']")" ] || die "no sparkle:edSignature"
len="$(x "$enc/@length")"; [[ "$len" =~ ^[1-9][0-9]*$ ]] || die "bad enclosure length '$len'"
[ -n "$(x "$ns/*[local-name()='minimumSystemVersion']")" ] || die "no sparkle:minimumSystemVersion"
[ -n "$(x "$ns/*[local-name()='description']")" ] || die "no release notes (description)"
if [ -n "$prev" ]; then
  [ "$prev" != "$version" ] && [ "$(printf '%s\n%s\n' "$prev" "$version" | sort -V | tail -n1)" = "$version" ] || die "$version is not newer than $prev"
fi

size() { wc -c < "$1" | tr -d ' '; }
urls=("$want"); sizes=("$len"); names=("Abacus-$version-universal.dmg")

# Deltas: sparkle:deltas/enclosure, one per older release the app can update from.
dn="$ns/*[local-name()='deltas']/*[local-name()='enclosure']"
ndeltas="$(xmllint --xpath "count($dn)" "$file")"
froms=()
for ((i = 1; i <= ndeltas; i++)); do
  d="${dn}[$i]"
  url="$(x "$d/@url")"; from="$(x "$d/@*[local-name()='deltaFrom']")"; dlen="$(x "$d/@length")"
  [[ "$url" =~ ^$base/[A-Za-z0-9._-]+\.delta$ ]] || die "delta $i url '$url' is not a .delta file of this release over https"
  [[ "$from" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "delta $i has no sparkle:deltaFrom X.Y.Z ('$from')"
  [ "$from" != "$version" ] && [ "$(printf '%s\n%s\n' "$from" "$version" | sort -V | tail -n1)" = "$version" ] || die "delta from $from is not from an older version than $version"
  for f in ${froms[@]+"${froms[@]}"}; do [ "$f" != "$from" ] || die "two deltas from $from"; done
  [ -n "$(x "$d/@*[local-name()='edSignature']")" ] || die "delta from $from has no sparkle:edSignature"
  [[ "$dlen" =~ ^[1-9][0-9]*$ ]] || die "delta from $from has a bad length '$dlen'"
  if [ -n "$releases" ]; then
    grep -Fxq -e "$from" -e "v$from" "$releases" || die "delta from $from: no such release"
  fi
  froms+=("$from"); urls+=("$url"); sizes+=("$dlen"); names+=("${url##*/}")
done

if [ -n "$assets" ]; then
  for i in "${!names[@]}"; do
    f="$assets/${names[$i]}"
    [ -f "$f" ] || die "${names[$i]} is listed in the feed but is not in $assets"
    [ "$(size "$f")" = "${sizes[$i]}" ] || die "${names[$i]}: feed length ${sizes[$i]} is not the file size $(size "$f")"
  done
fi
if $check_urls; then
  command -v curl >/dev/null || die "curl is needed for --check-urls"
  for u in "${urls[@]}"; do curl -fsSIL -o /dev/null "$u" || die "$u does not resolve"; done
fi

msg="appcast ok: Abacus $version, $len bytes, $ndeltas deltas"
if [ "$ndeltas" = 0 ]; then
  echo "$msg"
  warn="the appcast for $version has no delta updates: every update is a full $len byte download"
  if [ -n "${GITHUB_ACTIONS:-}" ]; then echo "::warning title=no Sparkle deltas::$warn"; else echo "verify-appcast: warning: $warn" >&2; fi
else
  echo "$msg (from ${froms[*]})"
fi
