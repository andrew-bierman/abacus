#!/bin/sh
# Factory.v1 conformance test: run against any adapter executable.
#   scripts/factory-conformance.sh /path/to/adapter [extra args...]
# Checks version/capabilities, doctor, lanes, attention, runs, and act
# preview + idempotency. Verbs a capability does not claim are skipped, never failed.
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
if [ -n "$VERSION" ]; then
  for cap in lanes attention runs queue history; do
    if [ -n "$(has_cap "$cap")" ]; then
      # shellcheck disable=SC2034 # out is expanded by check's eval, not here
      out=$("$ADAPTER" "$@" "$cap" --json 2>/dev/null) || out=""
      check "$cap --json is JSON with schema_version 1" \
        "printf '%s' \"\$out\" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get(\"schema_version\")==1' 2>/dev/null"
    else
      echo "skip $cap (capability not claimed)"
    fi
  done
fi
# shellcheck disable=SC2034 # DOC is expanded by check's eval, not here
DOC=$("$ADAPTER" "$@" doctor -json 2>/dev/null || true)
check "doctor -json is a JSON array of {name,status,detail}" \
  "printf '%s' \"\$DOC\" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert isinstance(d,list) and all(set(x)>={\"name\",\"status\",\"detail\"} for x in d)' 2>/dev/null"
# act: preview must be dry_run and write nothing; apply needs a key; same key replays.
if [ -n "$(has_cap actions 2>/dev/null || true)" ]; then
  # shellcheck disable=SC2034 # PREV is expanded by check's eval, not here
  PREV=$("$ADAPTER" "$@" act stop conformance-probe --json 2>/dev/null) || PREV=""
  check "act preview is dry_run" \
    "printf '%s' \"\$PREV\" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get(\"dry_run\") is True' 2>/dev/null"
  APPLY=$("$ADAPTER" "$@" act stop conformance-probe --apply --idempotency-key conformance-1 --json 2>/dev/null) || APPLY=""
  check "act --apply with key returns a receipt" \
    "printf '%s' \"\$APPLY\" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get(\"applied\") is True and d.get(\"receipt_id\")' 2>/dev/null"
  REPLAY=$("$ADAPTER" "$@" act stop conformance-probe --apply --idempotency-key conformance-1 --json 2>/dev/null) || REPLAY=""
  FIRST=$(printf '%s' "$APPLY" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("receipt_id",""))' 2>/dev/null)
  AGAIN=$(printf '%s' "$REPLAY" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("receipt_id",""))' 2>/dev/null)
  check "act resend with same key replays the same receipt" "[ -n \"$FIRST\" ] && [ \"$FIRST\" = \"$AGAIN\" ]"
fi
exit $fail
