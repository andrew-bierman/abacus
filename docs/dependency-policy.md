# Dependency policy

## Go modules

- Anyone may propose one in a pull request; the maintainer decides. Prefer the standard library, and a
  maintained module over code written here, when the module is small and widely used.
- The license must be accepted by `docs/license-policy.json` (GPL-3.0-or-later compatible; see
  [built-in tools](built-in-tools.md#license-policy)). Add the module path and SPDX id after reading its
  LICENSE file; the CI license gate fails on a linked module with no entry.
- Dependabot opens Go bumps weekly (at most three open pull requests); merge them when CI is green.
  `govulncheck` runs weekly and on release dry runs (see [SECURITY.md](../SECURITY.md)).

## GitHub Actions

- Pinned by full commit SHA with the version in a comment; Dependabot bumps them monthly. The release
  workflow has a test that fails on an unpinned action.
- Prefer the official or widely maintained action over a hand-written shell step. Do not add a job that
  runs on every pull request unless it is cheap: Actions minutes are a budget, so use a schedule or path
  filters.

## Bundled tools

- Every tool is pinned in `bundled-tools.json` with a version and the sha256 of each download. Change a pin
  only with `scripts/update-bundled-tools.sh TOOL VERSION` (or `--all` to re-pin), never by hand.
- A new tool needs a compatible license, an entry in [built-in tools](built-in-tools.md), and a pin; the
  license text is recorded and re-checked at every pin.
- The release SBOM lists every pinned tool with its version, license and sha256.
