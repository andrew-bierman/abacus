#!/usr/bin/env bash
# Verify the staged app or the exact stapled distribution image on its native architecture.
#
#   verify-native.sh APP_OR_DMG VERSION
#
# ABACUS_EXPECT_UNIVERSAL=1 (the release) also requires both the app and the helper to hold arm64 and x86_64 slices.
# On Apple silicon the x86_64 helper slice is then run under Rosetta when Rosetta is installed; without it that slice
# is checked for presence only and the script says so.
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
  if [ "${ABACUS_EXPECT_UNIVERSAL:-}" = 1 ]; then
    for a in arm64 x86_64; do lipo "$binary" -verify_arch "$a"; done
  fi
done
[ -s "$app/Contents/Resources/LICENSE" ]
for heading in "# Third-party notices" "## Go standard library and runtime" "## Sparkle"; do
  grep -qxF "$heading" "$app/Contents/Resources/THIRD_PARTY_NOTICES.md" ||
    { echo "the app's THIRD_PARTY_NOTICES.md lacks '$heading'" >&2; exit 1; }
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
# ABACUS_RUN_PREFIX (for example "arch -x86_64") runs the helper as another architecture.
isolated() (
  cd "$work"
  # shellcheck disable=SC2086  # the prefix is a command line on purpose
  env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME="$work/home" USER=abacus-check TMPDIR="$work/tmp" \
    XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data" XDG_STATE_HOME="$work/state" \
    XDG_CACHE_HOME="$work/cache" ${ABACUS_RUN_PREFIX:-} "$helper" "$@"
)
isolated version --json | jq -e --arg version "$version" '.version == $version'
isolated status --demo --json | jq -e '.demo == true'
# A fresh workspace needs setup. The structured add-on summary is the acceptance signal:
# no tool is bundled, so a fresh HOME has none installed yet, and none may be broken.
isolated doctor --json > "$work/doctor.json" || true
jq -e '
  .overview.addons | .total >= 4 and ((.unusable // []) | length == 0)
' "$work/doctor.json" || { echo "add-on summary is wrong in the app:" >&2; jq -c '.overview.addons' "$work/doctor.json" >&2; exit 1; }
if [ "${ABACUS_EXPECT_UNIVERSAL:-}" = 1 ] && [ "$(uname -m)" = arm64 ]; then
  if arch -x86_64 /usr/bin/true 2>/dev/null; then
    export ABACUS_RUN_PREFIX="arch -x86_64"
    isolated version --json | jq -e --arg version "$version" '.version == $version'
    isolated status --demo --json | jq -e '.demo == true'
    echo "x86_64 helper slice ran under Rosetta"
  else
    echo "note: Rosetta is not installed; the x86_64 slices were checked for presence only, not run"
  fi
fi
