## What and why

## How I verified it

- [ ] `make check` (or gofmt, vet and `go test ./...` in an isolated environment)
- [ ] Tests added or updated; goldens regenerated with `-update` and the diff read
- [ ] No `--json` or serve key was removed, renamed or retyped (additions only; see `docs/stability-policy.md`)
- [ ] `CHANGELOG.md` `[Unreleased]` updated if a user can see the change

## Not verified / risks

No real trackers, hubs, boards or credentials were used, and the change adds no path around the write gate.
