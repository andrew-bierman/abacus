#!/usr/bin/env bash
# Build a release .app with the same pinned engine and toolchain inputs as the CLI release.
#
#   package-native.sh VERSION OUTPUT_DIRECTORY
#
# Two modes. With ABACUS_ARCHIVE_DIR (a directory holding both abacus_VERSION_darwin_arm64.tar.gz and
# abacus_VERSION_darwin_amd64.tar.gz: the release) the app is universal: the Swift code is built for arm64 and
# x86_64 and the helper is the two shipped engines joined with lipo (each slice is byte-identical to the engine in
# its archive). Without it the app is built for this Mac's architecture only (the Native Mac candidate workflow).
set -euo pipefail

[ "$#" = 2 ] || { echo "usage: $0 VERSION OUTPUT_DIRECTORY" >&2; exit 2; }
version="$1"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "expected a numeric release version" >&2; exit 2; }
case "$(uname -m)" in
  arm64) arch=arm64; xcode_arch=arm64 ;;
  x86_64) arch=amd64; xcode_arch=x86_64 ;;
  *) echo "unsupported architecture" >&2; exit 2 ;;
esac
root="$(cd "$(dirname "$0")/../../.." && pwd)"
mkdir -p "$2"
out="$(cd "$2" && pwd)"
[ ! -e "$out/Abacus.app" ] || { echo "output already contains Abacus.app" >&2; exit 1; }
work="$(mktemp -d "${TMPDIR:-/tmp}/abacus-native.XXXXXX")"
trap 'rm -rf "$work"' EXIT
name="abacus_${version}_darwin_$arch"
engine="$work/$name/abacus"
archs="$xcode_arch"
if [ -n "${ABACUS_ARCHIVE_DIR:-}" ]; then
  # Universal: one engine per architecture from the shipped archives, joined into the helper.
  for a in arm64 amd64; do
    f="$ABACUS_ARCHIVE_DIR/abacus_${version}_darwin_$a.tar.gz"
    [ -f "$f" ] || { echo "ABACUS_ARCHIVE_DIR lacks $(basename "$f")" >&2; exit 2; }
    tar -xzf "$f" -C "$work"
  done
  lipo -create "$work/abacus_${version}_darwin_arm64/abacus" "$work/abacus_${version}_darwin_amd64/abacus" -output "$work/abacus-universal"
  chmod 0755 "$work/abacus-universal"
  engine="$work/abacus-universal"
  archs="arm64 x86_64"
# ABACUS_ARCHIVE: embed this already built release archive (the one that ships) instead of building another.
elif [ -n "${ABACUS_ARCHIVE:-}" ]; then
  [ "$(basename "$ABACUS_ARCHIVE")" = "$name.tar.gz" ] || { echo "ABACUS_ARCHIVE must be $name.tar.gz" >&2; exit 2; }
  tar -xzf "$ABACUS_ARCHIVE" -C "$work"
else
  "$root/scripts/package-release.sh" "$version" --platforms "darwin-$arch" --out "$work/archive"
  tar -xzf "$work/archive/$name.tar.gz" -C "$work"
fi

ABACUS_BINARY="$engine" xcodebuild -quiet   -project "$root/apps/mac/AbacusMacApp.xcodeproj" -scheme AbacusMacApp   -configuration Release -destination 'generic/platform=macOS' -derivedDataPath "$work/build"   ARCHS="$archs" ONLY_ACTIVE_ARCH=NO CODE_SIGNING_ALLOWED=NO   MARKETING_VERSION="$version" CURRENT_PROJECT_VERSION="$version"   INFOPLIST_KEY_CFBundleShortVersionString="$version" INFOPLIST_KEY_CFBundleVersion="$version" build
app="$work/build/Build/Products/Release/Abacus.app"
cmp "$engine" "$app/Contents/Helpers/abacus"
if [ "$archs" != "$xcode_arch" ]; then
  # Each slice of the helper is exactly the engine that ships in that architecture's archive.
  for pair in arm64:arm64 x86_64:amd64; do
    lipo "$app/Contents/Helpers/abacus" -thin "${pair%:*}" -output "$work/slice"
    cmp "$work/slice" "$work/abacus_${version}_darwin_${pair#*:}/abacus"
  done
fi
mkdir -p "$app/Contents/Resources"
ditto "$work/$name/LICENSE" "$app/Contents/Resources/LICENSE"
# The app's notices: the engine's (both architectures' when the linked modules differ), then
# Sparkle's, which the app embeds. Sparkle's LICENSE also covers the code it includes.
notices="$app/Contents/Resources/THIRD_PARTY_NOTICES.md"
cp "$work/$name/THIRD_PARTY_NOTICES.md" "$notices"
if [ "$archs" != "$xcode_arch" ]; then
  other=amd64
  [ "$arch" != amd64 ] || other=arm64
  other_notices="$work/abacus_${version}_darwin_$other/THIRD_PARTY_NOTICES.md"
  if ! cmp -s <(sed "s|darwin/$arch|darwin|" "$notices") <(sed "s|darwin/$other|darwin|" "$other_notices"); then
    { echo; cat "$other_notices"; } >>"$notices"
  fi
fi
sparkle="$work/build/SourcePackages/checkouts/Sparkle/LICENSE"
[ -s "$sparkle" ] || { echo "no Sparkle LICENSE at $sparkle" >&2; exit 1; }
# shellcheck disable=SC2016 # the backticks are markdown
{ printf '\n## Sparkle\n\nLicense file `LICENSE`:\n\n```text\n'; cat "$sparkle"; printf '\n```\n'; } >>"$notices"
ditto "$app" "$out/Abacus.app"
