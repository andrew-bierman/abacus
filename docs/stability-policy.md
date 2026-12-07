# Stability and release policy

Abacus is pre-1.0. This page says what a client can rely on, and when releases happen.

## What is stable

- **`--json` reports and serve results.** Every report carries `schema_version` (currently 1) and has a JSON
  Schema in `docs/schema/v1/` and a golden file in `internal/cli/testdata/contract/`.
  [Tool contract](tool-contract.md) describes each one; [serve protocol](serve-protocol.md) has its own
  version number (`initialize` decides a mismatch).
- **Exit codes and error codes.** 0 ok, 1 a check or command found a problem, 2 usage error; error codes are
  the closed list in the tool contract.
- **Write behavior.** Plan, confirm, single-use apply and the audit log do not get weaker in any release.

Not covered: the terminal UI layout and key bindings, the text of non-JSON output, the demo data, and
anything under `docs/design/` (historical).

## Rules for `schema_version` 1

- Within version 1 only **additions** are allowed: a new optional key, a new command, a new method or
  notification, a new value in a set that the schema keeps as plain strings (states, kinds, statuses, error
  codes). Clients must ignore keys they do not know and treat an unknown string value as "other".
- **Never within version 1:** removing or renaming a key, changing a type, making an optional key required,
  or adding a value to a set the contract calls closed (the setup step `state`, the `kind` of
  `serve-tasks-since`; they are schema enums).
- A removal or incompatible change needs a new `schema_version` (or serve protocol version). The old shape
  stays available for at least one release after the new one ships, and the change is named under
  "Changed" in `CHANGELOG.md`.
- A deprecation is announced in the changelog one release before removal.

## How it is enforced

- `internal/core/schema_test.go` regenerates the schemas and fails when a Go type changed without
  `docs/schema/v1/`; the diff after `-update-schema` must contain only additions.
- `internal/cli/schema_test.go` validates every contract golden against its schema, and
  `go test ./internal/cli -update-golden` refuses anything that is not a `schema_version` 1 object.
- `make check-mac-fixtures` keeps the native app's fixtures equal to the core's.
- The pull request template asks whether a golden key changed. A change that removes or retypes a key fails
  review.

## Release cadence

- A **minor** release (`0.N.0`) about once a month, when `CHANGELOG.md` `[Unreleased]` has something a user
  can see. It may change behavior that is not listed under "What is stable".
- A **patch** release (`0.N.P`) as needed for a fix, a security problem or a pinned-tool bump, without waiting
  for the month.
- No release if nothing user-visible changed. Releases are cut by tag, as in
  [CONTRIBUTING](../CONTRIBUTING.md#releasing).
- At 1.0 the stable surface above becomes a promise: breaking changes only in a new major version.
  Until then this page is the promise.
