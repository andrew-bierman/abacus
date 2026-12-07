# Good-first-issue drafts

Issue text ready to paste. Each names the files and an acceptance check; label them `good first issue`.
Not opened yet. Verify the file names still exist before opening one.

## 1. A test fails when a key is missing from its view's help (roadmap T4)

**Where:** `internal/tui/keys.go`, `internal/tui/docs_keys_test.go`, `docs/tui.md`.
**What:** Every key registered for a TUI view must appear in that view's help text. Add a test that walks
the registered keys per view and fails with the view and key name when one is missing from help.
**Done when:** the test passes on `main`, and removing one help line makes it fail naming that key.
Run tests with the isolated commands in CONTRIBUTING.md.

## 2. `abacus tasks export --format csv` on demo data (roadmap K1, CSV only)

**Where:** `internal/cli/` (a new `tasks_export.go` next to `tasks_bulk.go`), `internal/cli/testdata/`.
**What:** Print the task list as CSV from the same typed report `tasks list --json` uses. A title that
starts with `=`, `+`, `-` or `@` must be prefixed with `'` so a spreadsheet does not run it.
**Done when:** `abacus tasks export --format csv --demo` matches a golden file, and a test with a hostile
title (`=HYPERLINK(...)`) shows it neutralized.

## 3. Non-unix seams refuse unsafe actions with a plain message (roadmap N6)

**Where:** the `_other.go` files: `internal/core/config_lock_other.go`, `embedded_lock_other.go`,
`owner_other.go`, `procgroup_other.go`, `internal/bd/live_other.go`.
**What:** For one file, write a `GOOS=windows` build test showing that the seam either implements its
guarantee or returns an error with a plain message (never silently succeeds).
**Done when:** `GOOS=windows go vet ./internal/core/...` passes and a test names the refusal text.
One file per pull request is fine.

## 4. Smoke-test the macOS archive before publishing (roadmap N8)

**Where:** `.github/workflows/release.yml` (job `mac-app` or `sign-macos`), `internal/release/workflow_test.go`.
**What:** After signing, extract the darwin-arm64 archive on the macOS runner and run `abacus version` and
`abacus status --demo --json`; the job fails if either fails.
**Done when:** a manual dry run (`gh workflow run release.yml -f version=0.0.0-ci`) passes, and a workflow
test checks the step is present. Mind the Actions budget: run it only on the existing release jobs.

## 5. One write verified end to end against a throwaway tracker (roadmap M3)

**Where:** `internal/core/` or `internal/serve/` tests (find the existing `plan.task.create` tests).
**What:** In a temporary directory run `bd init`, then `plan.task.create` and `apply`, and read the task
back. Skip the test when `bd` is not installed, as the existing Beads integration tests do.
**Done when:** the test passes with `bd` present, skips without it, and uses only an isolated HOME and a
temporary project (see CONTRIBUTING.md, test isolation rules).
