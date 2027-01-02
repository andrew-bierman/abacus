#!/bin/sh
# Usage: scripts/release-acceptance-macos.sh abacus_VERSION_darwin_arm64.tar.gz SHA256SUMS [--signed]
set -eu

die() {
  printf '%s\n' "$*" >&2
  exit 1
}

archive=${1:?archive}
sums=${2:?SHA256SUMS}
signed=${3:-}
name=${archive##*/}
[ -f "$archive" ] && [ -r "$archive" ] || die "archive is missing or unreadable: $archive"
case "$name" in
  abacus_?*_darwin_arm64.tar.gz)
    stem=${name%.tar.gz}
    version=${stem#abacus_}
    version=${version%_darwin_arm64}
    ;;
  *) die "expected archive name abacus_VERSION_darwin_arm64.tar.gz: $name" ;;
esac
command -v python3 >/dev/null 2>&1 || die "python3 is required to validate status --demo --json"

want=$(awk -v n="$name" '$2 == n || $2 == "*" n {print $1}' "$sums") \
  || die "could not read checksums from $sums"
[ -n "$want" ] || die "no checksum entry for $name"
got=$(shasum -a 256 < "$archive") || die "could not calculate checksum for $name"
[ "$want" = "${got%% *}" ] || die "checksum mismatch for $name"

if [ -n "${TMPDIR:-}" ]; then
  work=$(mktemp -d "$TMPDIR/abacus-acceptance.XXXXXX")
else
  work=$(mktemp -d -t abacus-acceptance.XXXXXX)
fi
case "$work" in
  /*) ;;
  *) work=$PWD/$work ;;
esac
trap 'rm -rf "$work"' EXIT
mkdir "$work/extract" "$work/run" "$work/home" "$work/config" "$work/data" "$work/state" "$work/cache"
tar -xzf "$archive" -C "$work/extract" || die "could not extract archive: $name"
stage=$work/extract/$stem
bin=$stage/abacus
[ ! -L "$stage" ] && [ ! -L "$bin" ] && [ -f "$bin" ] && [ -x "$bin" ] \
  || die "missing or unusable executable: $stem/abacus"

for f in LICENSE THIRD_PARTY_NOTICES.md; do
  [ -s "$stage/$f" ] || die "missing or empty: $stem/$f"
done

run_abacus() (
  cd "$work/run" || exit 1
  exec env -i PATH="$PATH" HOME="$work/home" \
    XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/data" \
    XDG_STATE_HOME="$work/state" XDG_CACHE_HOME="$work/cache" \
    "$bin" "$@"
)

run_abacus version > "$work/version.txt" || die "abacus version failed for $name"
python3 -I -c '
import os
import sys

with open(sys.argv[1], "rb") as output:
    header = output.readline().rstrip(b"\n")
sys.exit(header != os.fsencode("abacus " + sys.argv[2]))
' "$work/version.txt" "$version" \
  || die "version mismatch for $name: expected first line 'abacus $version'"

run_abacus status --demo --json > "$work/status.json" \
  || die "abacus status --demo --json failed for $name"
if ! python3 -I - "$work/status.json" <<'PY'
import json
import sys

def reject_constant(value):
    raise ValueError("invalid JSON constant: " + value)

try:
    with open(sys.argv[1], encoding="utf-8") as output:
        payload = json.load(output, parse_constant=reject_constant)
except (ValueError, RecursionError) as error:
    sys.exit(str(error))

if not isinstance(payload, dict) or payload.get("demo") is not True:
    sys.exit("expected a JSON object with top-level boolean demo set to true")
PY
then
  die "invalid output from abacus status --demo --json for $name"
fi

run_abacus doctor --json > "$work/doctor.json" || true
# No tool is bundled, so a fresh HOME has none installed; none may be unusable.
jq -e '[.. | objects | select(has("line") and has("total") and has("verified"))][0]
       | .total >= 4 and ((.unusable // []) | length == 0)' "$work/doctor.json" >/dev/null \
  || die "add-on summary is wrong in the archive"
if [ "$signed" = "--signed" ]; then
  codesign --verify --strict "$bin"
  spctl --assess --type execute "$bin" 2>&1 || true # a bare CLI is "not an app" to spctl; informational only
fi
printf 'ok: %s\n' "$name"
