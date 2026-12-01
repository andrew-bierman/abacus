#!/usr/bin/env bash
# Run a command with an isolated HOME and XDG_* (a fresh temp dir, removed afterwards) and a private,
# repo-local GOCACHE (.cache/gocache, git-ignored). GOMODCACHE stays the real module cache so no
# network fetch is needed. Used by make test-isolated, which Turborepo calls.
#
#   scripts/with-isolated-env.sh go test -count=1 ./...
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
[ "$#" -gt 0 ] || { echo "usage: with-isolated-env.sh COMMAND [ARG...]" >&2; exit 2; }

# Resolve these while HOME is still the real one.
GOMODCACHE="$(go env GOMODCACHE)"
GOCACHE="$root/.cache/gocache"
mkdir -p "$GOCACHE"
export GOMODCACHE GOCACHE

t="$(mktemp -d)"
trap 'rm -rf "$t"' EXIT
mkdir -p "$t"/{home,config,state,data,cache,tmp}
export HOME="$t/home" XDG_CONFIG_HOME="$t/config" XDG_STATE_HOME="$t/state" XDG_DATA_HOME="$t/data"
export XDG_CACHE_HOME="$t/cache" TMPDIR="$t/tmp" GOTMPDIR="$t/tmp"
"$@"
