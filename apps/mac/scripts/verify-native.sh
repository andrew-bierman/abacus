#!/usr/bin/env bash
# Verify the staged app or the exact stapled distribution image on its native architecture.
set -euo pipefail
[ "$#" = 2 ] || { echo "usage: $0 APP_OR_DMG VERSION" >&2; exit 2; }
input="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
version="$2"
work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-native-check.XXXXXX")"
mounted=
cleanup() {
  if [ -n "$mounted" ]; then hdiutil detach "$work/volume" -quiet || return; fi
  rm -rf "$work"
}
trap cleanup EXIT
root="$(cd "$(dirname "$0")/../../.." && pwd)"
app="$input"
if [[ "$input" == *.dmg ]]; then
  hdiutil verify "$input"
  codesign --verify --strict "$input"
  xcrun stapler validate "$input"
  spctl -a -t open --context context:primary-signature "$input"
  mkdir "$work/volume"
  hdiutil attach "$input" -readonly -nobrowse -mountpoint "$work/volume" -quiet
  mounted=1
  # Assess and execute a quarantined copy, without changing the image.
  app="$work/Abacus.app"
  ditto "$work/volume/Abacus.app" "$app"
  xattr -w com.apple.quarantine '0083;00000000;AbacusReleaseCheck;' "$app"
  codesign --verify --deep --strict "$app"
  spctl -a -t exec -vv "$app" 2>&1 | tee "$work/spctl.txt"
  grep -q "origin=Developer ID Application" "$work/spctl.txt"
fi

helper="$app/Contents/Helpers/abacus"
main="$app/Contents/MacOS/Abacus"
[ -x "$helper" ] && [ -x "$main" ]
for binary in "$helper" "$main"; do
  lipo "$binary" -verify_arch "$(uname -m)"
done
for key in CFBundleShortVersionString CFBundleVersion; do
  [ "$(plutil -extract "$key" raw -o - "$app/Contents/Info.plist")" = "$version" ]
done
# Self-update: the framework is embedded and the feed and public key are in the bundle.
[ -d "$app/Contents/Frameworks/Sparkle.framework" ]
[ "$(plutil -extract SUFeedURL raw -o - "$app/Contents/Info.plist")" = "https://github.com/andrew-bierman/abacus/releases/latest/download/appcast.xml" ]
[ -n "$(plutil -extract SUPublicEDKey raw -o - "$app/Contents/Info.plist")" ]
[ "$(plutil -extract SUEnableAutomaticChecks raw -o - "$app/Contents/Info.plist")" = true ]
mkdir "$work/home" "$work/tmp"
isolated() (
  cd "$work"
  env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME="$work/home" USER=abacus-check TMPDIR="$work/tmp" \
    XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data" XDG_STATE_HOME="$work/state" \
    XDG_CACHE_HOME="$work/cache" "$helper" "$@"
)
isolated version --json | jq -e --arg version "$version" '.version == $version'
isolated status --demo --json | jq -e '.demo == true'
# A fresh workspace needs setup. The structured built-in summary is the acceptance signal.
isolated doctor --json > "$work/doctor.json" || true
expected="$(jq '.tools | length' "$root/bundled-tools.json")"
jq -e --argjson expected "$expected" '
  .overview.bundled | .embedded == true and .total == $expected and .verified == $expected
  and ((.unusable // []) | length == 0)
' "$work/doctor.json"
