#!/bin/sh
# Packaged-archive acceptance for the macOS arm64 release archive, headless: verifies the checksum, extracts
# into a fresh temp dir, runs `version`, `status --demo --json` and `doctor --json` with an isolated HOME and
# XDG dirs, and (when asked) checks the code signature. No window is opened and no real state is read.
# Usage: scripts/release-acceptance-macos.sh abacus_VERSION_darwin_arm64.tar.gz SHA256SUMS [--signed]
set -eu
archive=${1:?archive}; sums=${2:?SHA256SUMS}; signed=${3:-}
name=$(basename "$archive")
work=$(mktemp -d "${TMPDIR:-/tmp}/abacus-acceptance.XXXXXX")
trap 'rm -rf "$work"' EXIT
want=$(awk -v n="$name" '$2 == n || $2 == "*" n {print $1}' "$sums")
[ -n "$want" ] || { echo "no checksum entry for $name" >&2; exit 1; }
got=$(shasum -a 256 "$archive" | awk '{print $1}')
[ "$want" = "$got" ] || { echo "checksum mismatch for $name" >&2; exit 1; }
mkdir -p "$work/x" "$work/home"
tar -xzf "$archive" -C "$work/x"
bin=$(find "$work/x" -type f -name abacus -perm -u+x | head -n1)
[ -n "$bin" ] || { echo "no abacus binary in $name" >&2; exit 1; }
export HOME="$work/home" XDG_STATE_HOME="$work/state" XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data"
version=$(echo "$name" | sed -n 's/^abacus_\(.*\)_darwin_arm64\.tar\.gz$/\1/p')
"$bin" version | grep -qF "$version" || { echo "version output lacks $version" >&2; exit 1; }
"$bin" status --demo --json | grep -q '"demo": *true' || { echo "status --demo --json is not demo" >&2; exit 1; }
"$bin" doctor --json > "$work/doctor.json" || true
jq -e '[.. | objects | select(has("verified") and has("total") and has("embedded"))][0]
       | .embedded == true and .total >= 5 and .verified == .total and ((.unusable // []) | length == 0)' "$work/doctor.json" >/dev/null \
  || { echo "built-in tools are not all verified" >&2; exit 1; }
if [ "$signed" = "--signed" ]; then
  codesign --verify --strict "$bin"
  spctl --assess --type execute "$bin" 2>&1 || true # a bare CLI is "not an app" to spctl; informational only
fi
echo "ok: $name"
