#!/usr/bin/env bash
# List the dependencies compiled into a bundled tool, as a JSON array [{ecosystem,name,version}].
#
#   scripts/tool-deps.sh go BINARY     the Go modules in the binary's embedded build info (`go version -m`)
#   scripts/tool-deps.sh go -          the same, reading `go version -m` text from stdin (tests)
#   scripts/tool-deps.sh npm LOCKFILE  the packages of an npm package-lock.json (lockfileVersion 2 or 3)
#
# A replaced module is listed as what was linked (the replacement). The main module is not listed: it is
# the tool itself. scripts/package-release.sh collects these for every bundled tool and
# scripts/sbom-add-tools.sh merges them into the SPDX SBOM. A binary with no build info (not a Go
# program, or stripped of it) is an error, never an empty list.
set -euo pipefail
kind="${1:?usage: tool-deps.sh go BINARY|- | npm LOCKFILE}"; src="${2:?usage: tool-deps.sh go BINARY|- | npm LOCKFILE}"
case "$kind" in
  go)
    if [ "$src" = - ]; then text="$(cat)"; else text="$(go version -m "$src")"; fi
    printf '%s\n' "$text" | awk -F'\t' '
      $2 == "mod" { seen = 1 }
      $2 == "dep" { n++; p[n] = $3; v[n] = $4 }
      $2 == "=>" && n > 0 { p[n] = $3; v[n] = $4 }
      END { if (!seen) { print "no Go build info" > "/dev/stderr"; exit 1 }
            for (i = 1; i <= n; i++) print p[i] "\t" v[i] }' \
      | jq -R -s 'split("\n") | map(select(length > 0) | split("\t") | {ecosystem: "golang", name: .[0], version: .[1]}) | sort_by(.name, .version)'
    ;;
  npm)
    jq '[ .packages // {} | to_entries[] | select(.key != "" and (.value.version // "") != "")
          | {ecosystem: "npm", name: (.value.name // (.key | sub("^.*node_modules/"; ""))), version: .value.version} ]
        | unique | sort_by(.name, .version)' "$src"
    ;;
  *) echo "tool-deps.sh: unknown kind $kind" >&2; exit 2 ;;
esac
