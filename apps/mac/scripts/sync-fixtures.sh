#!/bin/sh
# Copy core's contract goldens, serve transcripts and JSON Schemas into the app's test fixtures
# (copies, not symlinks: Xcode and SwiftPM resource copying are unreliable with links).
#   scripts/sync-fixtures.sh           refresh the copies from this repository
#   scripts/sync-fixtures.sh --check   change nothing; fail if any copy differs from core
# serve/demo-reads.golden is recorded by record-demo-transcript.py, so it is neither copied nor compared.
set -eu
ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
FIX="$ROOT/apps/mac/Tests/AbacusKitTests/Fixtures"

# fill DIR: lay out every core fixture under DIR the way the app's Fixtures folder is arranged.
fill() {
  mkdir -p "$1/contract" "$1/testdata" "$1/schema" "$1/serve"
  cp "$ROOT"/internal/cli/testdata/contract/*.golden.json "$1/contract/"
  cp "$ROOT"/internal/cli/testdata/*.golden.json "$1/testdata/"
  cp "$ROOT"/docs/schema/v1/*.json "$1/schema/"
  cp "$ROOT"/internal/serve/testdata/*.golden "$1/serve/"
}

if [ "${1:-}" = "--check" ]; then
  tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
  fill "$tmp"
  rc=0
  diff -r -x demo-reads.golden "$tmp" "$FIX" || rc=1
  [ "$rc" -eq 0 ] || { echo "apps/mac fixtures differ from core: run apps/mac/scripts/sync-fixtures.sh" >&2; exit 1; }
  echo "apps/mac fixtures match core"
else
  # drop stale copies but keep the recorded demo transcript
  rm -rf "$FIX/contract" "$FIX/testdata" "$FIX/schema"
  find "$FIX/serve" -name '*.golden' ! -name demo-reads.golden -delete 2>/dev/null || true
  fill "$FIX"
  echo "synced apps/mac fixtures from core"
fi
