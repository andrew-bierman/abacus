#!/bin/sh
# hello-tool: a tiny example of a tool that meets docs/tool-contract.md.
# It is not a real tracker; it answers the contract's machine surfaces so a
# user-built tool can be configured by config alone, with no abacus change.
# Usage: hello-tool [--readonly] version --json | [--readonly] status --json |
#        [--readonly] list --json | doctor [-json] | list --json
# The bd module always calls with --readonly first; strip it so the same
# answers serve both forms.
if [ "$1" = "--readonly" ]; then shift; fi
case "$1" in
  version)
    if [ "$2" = "--json" ]; then
      printf '%s\n' '{"version":"0.1.0","api_version":1,"schema_version":1}'
    else
      printf '%s\n' 'hello-tool 0.1.0'
    fi
    ;;
  status)
    if [ "$2" = "--json" ]; then
      printf '%s\n' '{"schema_version":1,"summary":{"total_issues":1,"open_issues":1,"in_progress_issues":0,"blocked_issues":0,"closed_issues":0,"deferred_issues":0,"ready_issues":1}}'
    else
      printf '%s\n' 'hello-tool: 1 open issue'
    fi
    ;;
  list)
    if [ "$2" = "--json" ]; then
      printf '%s\n' '[{"id":"HELLO-1","title":"Hello from a user-built tool","status":"open","priority":2,"issue_type":"task","assignee":"","updated_at":"2026-12-30T00:00:00Z","labels":[]}]'
    else
      printf '%s\n' 'HELLO-1 Hello from a user-built tool'
    fi
    ;;
  doctor)
    if [ "$2" = "-json" ] || [ "$2" = "--json" ]; then
      printf '%s\n' '[{"name":"hello","status":"ok","detail":"hello-tool is running"}]'
    else
      printf '%s\n' 'hello: ok'
    fi
    ;;
  *)
    printf 'usage: hello-tool [--readonly] version --json | status --json | list --json | doctor [-json]\n' >&2
    exit 2
    ;;
esac
