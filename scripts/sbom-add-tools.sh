#!/usr/bin/env bash
# Merge the bundled tools from bundled-tools.json into an SPDX JSON SBOM.
#
#   scripts/sbom-add-tools.sh SBOM.json [bundled-tools.json [TOOL-DEPS.json]]     rewrites SBOM.json in place
#
# One package per tool: name, version, declared license, and a SHA256 checksum for every pinned
# download (the archives, or for the board tool the bun runtimes and the lockfile). With TOOL-DEPS.json
# ({"<tool>": [{ecosystem,name,version}]}, written by scripts/package-release.sh from scripts/tool-deps.sh)
# every dependency compiled into a tool is a package too, with a purl and a DEPENDENCY_OF relationship to
# its tool. A test (internal/release/sbom_test.go) checks the result equals bundled-tools.json.
set -euo pipefail
sbom="${1:?usage: sbom-add-tools.sh SBOM.json [bundled-tools.json [TOOL-DEPS.json]]}"
pins="${2:-$(dirname "$0")/../bundled-tools.json}"
deps="${3:-}"
[ -z "$deps" ] || [ -s "$deps" ] || { echo "sbom-add-tools.sh: $deps is missing or empty" >&2; exit 1; }
[ -n "$deps" ] || { deps="$(mktemp)"; echo '{}' >"$deps"; trap_deps=1; }
tmp="$(mktemp)"
trap 'rm -f "$tmp"; [ -z "${trap_deps:-}" ] || rm -f "$deps"' EXIT
jq --slurpfile pins "$pins" --slurpfile deps "$deps" '
  def shas: [ (.assets // {} | .[]? | .sha256?), (.bun_runtime // {} | .[]? | .sha256?), .lockfile_sha256? ]
            | map(select(. != null)) | unique;
  def spdxid: gsub("[^A-Za-z0-9.-]"; "-");
  def purl: if .ecosystem == "npm" then "pkg:npm/" + (.name | sub("^@"; "%40")) + "@" + .version
            else "pkg:golang/" + .name + "@" + .version end;
  ($deps[0] // {}) as $d
  | .packages = ((.packages // []) | map(select((.comment // "") | startswith("bundled tool") | not)))
  + [ $pins[0].tools[] | {
      SPDXID: ("SPDXRef-BundledTool-" + .name),
      name: .name,
      versionInfo: .version,
      downloadLocation: ("https://github.com/" + .repo),
      filesAnalyzed: false,
      licenseConcluded: .license,
      licenseDeclared: .license,
      copyrightText: "NOASSERTION",
      comment: "bundled tool pinned in bundled-tools.json",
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
      comment: ("bundled tool dependency of " + $t),
      externalRefs: [{referenceCategory: "PACKAGE-MANAGER", referenceType: "purl", referenceLocator: purl}]
    } ]
  | .relationships = ((.relationships // []) | map(select((.spdxElementId // "") | startswith("SPDXRef-ToolDep-") | not)))
  + [ $d | to_entries[] | .key as $t | .value[]
      | {spdxElementId: ("SPDXRef-ToolDep-" + $t + "-" + ((.ecosystem + "-" + .name + "-" + .version) | spdxid)),
         relationshipType: "DEPENDENCY_OF", relatedSpdxElement: ("SPDXRef-BundledTool-" + $t)} ]
' "$sbom" > "$tmp"
mv "$tmp" "$sbom"
trap - EXIT
