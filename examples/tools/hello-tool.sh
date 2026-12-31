#!/bin/sh
# hello-tool: a tiny example of a tool that meets docs/tool-contract.md.
# It is not a real tracker; it answers the contract's machine surfaces so a
# user-built tool can be configured by config alone, with no abacus change.
# Usage: hello-tool version --json | hello-tool doctor [-json] | hello-tool list --json
case "$1" in
  version)
    if [ "$2" = "--json" ]; then
      printf '%s\n' '{"version":"0.1.0","api_version":1}'
    else
      printf '%s\n' 'hello-tool 0.1.0'
    fi
    ;;
  doctor)
    if [ "$2" = "-json" ] || [ "$2" = "--json" ]; then
      printf '%s\n' '[{"name":"hello","status":"ok","detail":"hello-tool is running"}]'
    else
      printf '%s\n' 'hello: ok'
    fi
    ;;
  list)
    if [ "$2" = "--json" ]; then
      printf '%s\n' '{"items":[]}'
    else
      printf '%s\n' 'no items'
    fi
    ;;
  *)
    printf 'usage: hello-tool version --json | doctor [-json] | list --json\n' >&2
    exit 2
    ;;
esac
