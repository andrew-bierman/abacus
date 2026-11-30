#!/bin/sh
# Copy the contract goldens and JSON Schemas from a local abacus checkout (read-only) into this repo.
# usage: scripts/vendor-contract.sh [path-to-abacus]   (default ~/Code/abacus)
set -eu
SRC="${1:-$HOME/Code/abacus}"
DST="$(cd "$(dirname "$0")/.." && pwd)/Tests/AbacusKitTests/Fixtures"
KEEP="$(mktemp)"; cp "$DST/serve/demo-reads.golden" "$KEEP" 2>/dev/null || rm -f "$KEEP"
rm -rf "$DST/contract" "$DST/testdata" "$DST/schema" "$DST/serve"
mkdir -p "$DST/contract" "$DST/testdata" "$DST/schema" "$DST/serve"
cp "$SRC"/internal/cli/testdata/contract/*.golden.json "$DST/contract/"
cp "$SRC"/internal/cli/testdata/*.golden.json "$DST/testdata/"
cp "$SRC"/docs/schema/v1/*.json "$DST/schema/"
cp "$SRC"/internal/serve/testdata/*.golden "$DST/serve/"
# demo-reads.golden is recorded by scripts/record-demo-transcript.py, not copied: keep it
if [ -f "$KEEP" ]; then cp "$KEEP" "$DST/serve/demo-reads.golden"; fi
( cd "$SRC" && git rev-parse HEAD ) > "$DST/ABACUS_COMMIT"
( cd "$DST" && find contract testdata schema serve -type f | sort | xargs shasum -a 256 ) > "$DST/SHA256SUMS"
echo "vendored from $(cat "$DST/ABACUS_COMMIT")"
