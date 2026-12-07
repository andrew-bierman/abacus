#!/usr/bin/env bash
# Build a release .app with the same pinned engine and toolchain inputs as the CLI release.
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
# ABACUS_ARCHIVE: embed this already built release archive (the one that ships) instead of building another.
if [ -n "${ABACUS_ARCHIVE:-}" ]; then
  [ "$(basename "$ABACUS_ARCHIVE")" = "$name.tar.gz" ] || { echo "ABACUS_ARCHIVE must be $name.tar.gz" >&2; exit 2; }
  tar -xzf "$ABACUS_ARCHIVE" -C "$work"
else
  "$root/scripts/package-release.sh" "$version" --platforms "darwin-$arch" --out "$work/archive"
  tar -xzf "$work/archive/$name.tar.gz" -C "$work"
fi

ABACUS_BINARY="$work/$name/abacus" xcodebuild -quiet   -project "$root/apps/mac/AbacusMacApp.xcodeproj" -scheme AbacusMacApp   -configuration Release -destination 'generic/platform=macOS' -derivedDataPath "$work/build"   ARCHS="$xcode_arch" ONLY_ACTIVE_ARCH=NO CODE_SIGNING_ALLOWED=NO   MARKETING_VERSION="$version" CURRENT_PROJECT_VERSION="$version"   INFOPLIST_KEY_CFBundleShortVersionString="$version" INFOPLIST_KEY_CFBundleVersion="$version" build
app="$work/build/Build/Products/Release/Abacus.app"
cmp "$work/$name/abacus" "$app/Contents/Helpers/abacus"
mkdir -p "$app/Contents/Resources"
for item in LICENSE THIRD_PARTY_NOTICES.md third_party; do
  ditto "$work/$name/$item" "$app/Contents/Resources/$item"
done
ditto "$app" "$out/Abacus.app"
