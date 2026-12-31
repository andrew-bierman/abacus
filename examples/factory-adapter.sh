#!/bin/sh
# Example factory.v1 adapter: one lane, one run, one attention item, preview-only act.
# No lambe, no gc. Point abacus at it with:
#   abacus config set factory_adapter '["/path/to/examples/factory-adapter.sh"]'
# or ABACUS_FACTORY_ADAPTER='["/path/to/examples/factory-adapter.sh"]'
# then `abacus factory --json` shows the "example" lane. It writes nothing.
set -eu
verb=${1:-}
case "$verb" in
  version)
    printf '%s\n' '{"version":"example-1.0.0","api_version":1,"capabilities":{"lanes":true,"attention":true,"runs":true,"actions":true,"preview":true,"idempotency":true,"expect_state":true,"reason":true,"workflow":true,"read_only":false}}'
    ;;
  doctor)
    printf '%s\n' '[{"name":"example","status":"ok","detail":"example adapter is runnable"}]'
    ;;
  lanes)
    printf '%s\n' '{"schema_version":1,"lanes":[{"host":"example","active_count":1,"blocked_count":0,"stalled_count":0,"items":[{"key":"example-1","kind":"run","id":"example-1","host":"example","state":"running","tone":"ok"}]}]}'
    ;;
  attention)
    printf '%s\n' '{"schema_version":1,"attention":[{"id":"example-1","kind":"needs-input","host":"example","reason":"example run needs a decision","tone":"warn"}]}'
    ;;
  runs)
    printf '%s\n' '{"schema_version":1,"runs":[{"id":"example-1","state":"running","machine":"example","actor":"example","stalled":false}]}'
    ;;
  act)
    # act <add|retry|stop> ID [--json] [--apply] [--idempotency-key K] [--expect-state S] [--workflow W] [--reason R]
    action=${2:-}; id=${3:-}
    apply=0; key=""; expect=""
    shift 3 2>/dev/null || true
    while [ $# -gt 0 ]; do
      case "$1" in
        --apply) apply=1; shift ;;
        --idempotency-key) key=$2; shift 2 ;;
        --expect-state) expect=$2; shift 2 ;;
        *) shift ;;
      esac
    done
    if [ "$apply" = 1 ] && [ -z "$key" ]; then
      printf '%s\n' "{\"schema\":\"abacus.action.v1\",\"error\":\"bad_request\",\"message\":\"applying needs an idempotency key\",\"outcome\":\"not_applied\"}"
      exit 1
    fi
    if [ -n "$expect" ] && [ "$expect" != "running" ]; then
      printf '%s\n' "{\"schema\":\"abacus.action.v1\",\"error\":\"state_changed\",\"message\":\"expected $expect, found running\",\"outcome\":\"not_applied\"}"
      exit 1
    fi
    if [ "$apply" = 1 ]; then
      printf '%s\n' "{\"schema\":\"abacus.action.v1\",\"action\":\"$action\",\"issue\":\"$id\",\"dry_run\":false,\"applied\":true,\"replayed\":false,\"state_before\":\"running\",\"state_after\":\"running\",\"effects\":[],\"receipt_id\":\"example-$key\",\"at\":\"2026-01-01T00:00:00Z\"}"
    else
      printf '%s\n' "{\"schema\":\"abacus.action.v1\",\"action\":\"$action\",\"issue\":\"$id\",\"dry_run\":true,\"applied\":false,\"state_before\":\"running\",\"state_after\":\"running\",\"effects\":[],\"at\":\"2026-01-01T00:00:00Z\"}"
    fi
    ;;
  *)
    printf 'unknown verb: %s\n' "$verb" >&2
    exit 2
    ;;
esac
