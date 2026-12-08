#!/usr/bin/env bash
# Check an appcast before it is published.
#
#   scripts/verify-appcast.sh APPCAST VERSION [--newer-than PREVIOUS_VERSION]
#
# One entry for VERSION whose bundle version (sparkle:version, which Sparkle compares with the installed app's
# CFBundleVersion) and display version are VERSION, a download URL that is the release's disk image over https, a
# signature and a length, a minimum macOS, and release notes. With --newer-than, VERSION must sort after PREVIOUS_VERSION
# (the check that an installed older app sees the update).
set -euo pipefail
die() { echo "verify-appcast: $*" >&2; exit 1; }
[ "$#" = 2 ] || [ "$#" = 4 ] || die "usage: $0 APPCAST VERSION [--newer-than PREVIOUS]"
file="$1"; version="$2"; prev=""
[ "$#" = 4 ] && { [ "$3" = --newer-than ] || die "unknown option $3"; prev="$4"; }
[ -s "$file" ] || die "$file is empty or missing"
command -v xmllint >/dev/null || die "xmllint is needed"
xmllint --noout "$file" || die "not well-formed XML"
x() { xmllint --xpath "string($1)" "$file" 2>/dev/null; }
ns="//*[local-name()='item']"
[ "$(xmllint --xpath "count($ns)" "$file")" = 1 ] || die "expected exactly one item"
enc="$ns/*[local-name()='enclosure']"
[ "$(x "$ns/*[local-name()='version']")" = "$version" ] || die "sparkle:version is not $version"
[ "$(x "$ns/*[local-name()='shortVersionString']")" = "$version" ] || die "sparkle:shortVersionString is not $version"
want="https://github.com/andrew-bierman/abacus/releases/download/v$version/Abacus-$version-universal.dmg"
[ "$(x "$enc/@url")" = "$want" ] || die "enclosure url is not $want"
[ -n "$(x "$enc/@*[local-name()='edSignature']")" ] || die "no sparkle:edSignature"
len="$(x "$enc/@length")"; [[ "$len" =~ ^[1-9][0-9]*$ ]] || die "bad enclosure length '$len'"
[ -n "$(x "$ns/*[local-name()='minimumSystemVersion']")" ] || die "no sparkle:minimumSystemVersion"
[ -n "$(x "$ns/*[local-name()='description']")" ] || die "no release notes (description)"
if [ -n "$prev" ]; then
  [ "$prev" != "$version" ] && [ "$(printf '%s\n%s\n' "$prev" "$version" | sort -V | tail -n1)" = "$version" ] || die "$version is not newer than $prev"
fi
echo "appcast ok: Abacus $version, $len bytes"
