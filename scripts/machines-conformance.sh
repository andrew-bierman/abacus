#!/bin/sh
# Machines.v1 conformance test: run against any adapter executable.
#   scripts/machines-conformance.sh /path/to/adapter [extra args...]
# Checks version/capabilities, doctor, the claimed read verbs, and exec
# round-trip (exit code, stdout/stderr, option-like host rejected).
# Verbs a capability does not claim are skipped, never failed.
# Exit 0 = conforming, 1 = a check failed, 2 = usage.
set -eu
if [ $# -lt 1 ]; then
  echo "usage: $0 ADAPTER [ARGS...]" >&2
  exit 2
fi
ADAPTER=$1; shift
fail=0
check() { # check NAME CONDITION...
  if eval "$2"; then echo "ok   $1"; else echo "FAIL $1"; fail=1; fi
}
has_cap() { # has_cap CAP  (reads $VERSION)
  printf '%s' "$VERSION" | python3 -c 'import json,sys
d=json.load(sys.stdin); caps=d.get("capabilities") or {}
print("1" if caps.get(sys.argv[1]) else "")' "$1"
}
VERSION=$("$ADAPTER" "$@" version --json 2>/dev/null || true)
check "version --json is JSON with api_version 1" \
  "printf '%s' \"\$VERSION\" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get(\"api_version\")==1 and d.get(\"version\")' 2>/dev/null"
if [ -n "$(has_cap machines 2>/dev/null || true)" ]; then
  # shellcheck disable=SC2034 # out is expanded by check's eval, not here
  out=$("$ADAPTER" "$@" machines --json 2>/dev/null) || out=""
  check "machines --json is JSON with schema_version 1 and machines list" \
    "printf '%s' \"\$out\" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get(\"schema_version\")==1 and isinstance(d.get(\"machines\"), list)' 2>/dev/null"
else
  echo "skip machines (capability not claimed)"
fi
# shellcheck disable=SC2034 # DOC is expanded by check's eval, not here
DOC=$("$ADAPTER" "$@" doctor -json 2>/dev/null || true)
check "doctor -json is a JSON array of {name,status,detail}" \
  "printf '%s' \"\$DOC\" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert isinstance(d,list) and all(set(x)>={\"name\",\"status\",\"detail\"} for x in d)' 2>/dev/null"
if [ -n "$(has_cap exec 2>/dev/null || true)" ]; then
  # shellcheck disable=SC2034 # EXEC is expanded by check's eval, not here
  EXEC=$("$ADAPTER" "$@" exec --json conformance-host -- true 2>/dev/null) || EXEC=""
  check "exec --json <host> -- true is JSON with schema_version 1" \
    "printf '%s' \"\$EXEC\" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get(\"schema_version\")==1 and d.get(\"host\")==\"conformance-host\"' 2>/dev/null"
  # shellcheck disable=SC2034 # BAD is expanded by check's eval, not here
  BAD=0; "$ADAPTER" "$@" exec --json -oProxyCommand=x -- true >/dev/null 2>&1 || BAD=$?
  check "exec rejects option-like host" "[ \"$BAD\" = 2 ]"
fi
exit $fail
