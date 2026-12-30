# Probe preset fixtures

Sample outputs captured from each companion tool's source on `origin/main` (read-only):

- `rex-fleet-health.json`: `fleet health --json` — `rex-fleet/src/health.rs:34-52,165-176,197-202`, `src/result.rs:5-13,27-51,124-130`, `src/inspect.rs:20`.
- `rex-ledger-list.json`: `rex --autostart=false do ledger_list --json limit=20` — `rex-ledger/lua/rex_ledger/actions.lua:471-489`, `docs/DESIGN.md:56-64`.
- `rex-status-triage.json`: `rex --autostart=false do rex_status_triage --json` — `rex-status/lua/rex_status/init.lua:188-200`, `lua/rex_status/triage.lua:439-445` (mirrored in `internal/rex/triage.go:63-163`).
- `rex-worktree-ops-ports.json`: `rex --autostart=false do worktree_ports --json interactive=false` — `rex-worktree-ops/lua/rex_worktree_ops/actions.lua:754-821`.
