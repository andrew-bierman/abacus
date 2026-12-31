#!/usr/bin/env bash
# Merge the add-on pins into an SPDX JSON SBOM.
#
#   scripts/sbom-add-tools.sh SBOM.json [PINS.json [TOOL-DEPS.json]]   rewrites SBOM.json in place
#
# One package per add-on pin: name, version, declared license, and a SHA256 checksum for
# every pinned download. PINS.json is generated from the pins compiled into abacus
# (`go run ./internal/release/cmd/pins > pins.json`); it is the only pin source. With
# TOOL-DEPS.json ({"<tool>": [{ecosystem,name,version}]}) every dependency compiled into
# a tool is a package too, with a purl and a DEPENDENCY_OF relationship to its tool.
set -euo pipefail
sbom="${1:?usage: sbom-add-tools.sh SBOM.json [PINS.json [TOOL-DEPS.json]]}"
pins="${2:-}"
deps="${3:-}"
[ -n "$pins" ] || { echo "sbom-add-tools.sh: PINS.json is required" >&2; exit 1; }
[ -s "$pins" ] || { echo "sbom-add-tools.sh: $pins is missing or empty" >&2; exit 1; }
[ -z "$deps" ] || [ -s "$deps" ] || { echo "sbom-add-tools.sh: $deps is missing or empty" >&2; exit 1; }
[ -n "$deps" ] || { deps="$(mktemp)"; echo '{}' >"$deps"; trap_deps=1; }
tmp="$(mktemp)"
trap 'rm -f "$tmp"; [ -z "${trap_deps:-}" ] || rm -f "$deps"' EXIT
jq --slurpfile pins "$pins" --slurpfile deps "$deps" '
  def shas: [ (.assets // {} | .[]? | .sha256?) ] | map(select(. != null)) | unique;
  def spdxid: gsub("[^A-Za-z0-9.-]"; "-");
  def purl: if .ecosystem == "npm" then "pkg:npm/" + (.name | sub("^@"; "%40")) + "@" + .version
            else "pkg:golang/" + .name + "@" + .version end;
  ($deps[0] // {}) as $d
  | .packages = ((.packages // []) | map(select((.comment // "") | startswith("add-on") | not)))
  + [ $pins[0].tools[] | {
      SPDXID: ("SPDXRef-Addon-" + .name),
      name: .name,
      versionInfo: .version,
      downloadLocation: ("https://github.com/" + .repo),
      filesAnalyzed: false,
      licenseConcluded: .license,
      licenseDeclared: .license,
      copyrightText: "NOASSERTION",
      comment: "add-on pinned in internal/core/pins.go",
      checksums: (shas | map({algorithm: "SHA256", checksumValue: .}))
    } ]
  + [ $d | to_entries[] | .key as $t | .value[] | {
      SPDXID: ("SPDXRef-ToolDep-" + $t + "-" + ((.ecosystem + "-" + .name + "-" + .version) | spdxid)),
      name: .name,
      versionInfo: .version,
      downloadLocation: "NOASSERTION",
      filesAnalyzed: false,
      licenseConcluded: "NOASSERTION",
      licenseDeclared: "NOASSERTION",
      copyrightText: "NOASSERTION",
      comment: ("add-on dependency of " + $t),
      externalRefs: [{referenceCategory: "PACKAGE-MANAGER", referenceType: "purl", referenceLocator: purl}]
    } ]
  | .relationships = ((.relationships // []) | map(select((.spdxElementId // "") | startswith("SPDXRef-ToolDep-") | not)))
  + [ $d | to_entries[] | .key as $t | .value[]
      | {spdxElementId: ("SPDXRef-ToolDep-" + $t + "-" + ((.ecosystem + "-" + .name + "-" + .version) | spdxid)),
         relationshipType: "DEPENDENCY_OF", relatedSpdxElement: ("SPDXRef-Addon-" + $t)} ]
' "$sbom" > "$tmp"
mv "$tmp" "$sbom"
trap - EXIT
