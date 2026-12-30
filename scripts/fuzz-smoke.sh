#!/usr/bin/env bash
# Run a bounded native Go fuzz smoke pass over every Fuzz* target in the parser
# packages (and core) under an isolated HOME and XDG_* environment.
#
#   scripts/fuzz-smoke.sh
#   FUZZ_TIME=3s scripts/fuzz-smoke.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
fuzz_time="${FUZZ_TIME:-5s}"
packages=(
  ./internal/serve
  ./internal/query
  ./internal/graph
  ./internal/agents
  ./internal/core
  ./internal/probes
  ./internal/rex
)

cd "$root"

count=0
for pkg in "${packages[@]}"; do
  mapfile -t targets < <(
    "$root/scripts/with-isolated-env.sh" go test -list '^Fuzz' "$pkg" |
      grep -E '^Fuzz[A-Za-z0-9_]+$' || true
  )
  for target in "${targets[@]}"; do
    echo "fuzz-smoke: $pkg $target (fuzztime=$fuzz_time)"
    "$root/scripts/with-isolated-env.sh" go test -fuzz="^${target}\$" -fuzztime="$fuzz_time" "$pkg"
    count=$((count + 1))
  done
done

if [ "$count" -eq 0 ]; then
  echo "fuzz-smoke: no Fuzz* targets found" >&2
  exit 1
fi

echo "fuzz-smoke: ok ($count target(s))"
