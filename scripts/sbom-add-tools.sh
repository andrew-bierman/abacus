#!/usr/bin/env bash
# Merge the bundled tools from bundled-tools.json into an SPDX JSON SBOM.
#
#   scripts/sbom-add-tools.sh SBOM.json [bundled-tools.json]     rewrites SBOM.json in place
#
# One package per tool: name, version, declared license, and a SHA256 checksum for every pinned
# download (the archives, or for the board tool the bun runtimes and the lockfile). A test
# (internal/release/sbom_test.go) checks the result equals bundled-tools.json.
set -euo pipefail
sbom="${1:?usage: sbom-add-tools.sh SBOM.json [bundled-tools.json]}"
pins="${2:-$(dirname "$0")/../bundled-tools.json}"
tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT
jq --slurpfile pins "$pins" '
  def shas: [ (.assets // {} | .[]? | .sha256?), (.bun_runtime // {} | .[]? | .sha256?), .lockfile_sha256? ]
            | map(select(. != null)) | unique;
  .packages = ((.packages // []) | map(select((.comment // "") | startswith("bundled tool") | not)))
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
' "$sbom" > "$tmp"
mv "$tmp" "$sbom"
trap - EXIT
