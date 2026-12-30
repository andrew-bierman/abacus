# Probe preset fixtures

Hand-written from each companion tool's source at its `origin/main` on 2026-12-30. None is a
recording: the three plugins were not installed on the machine they were written on, and its
`fleet` (0.3.5) had no `health` subcommand. Each `*-empty.json` is the same command's document
when there is nothing to list.

Rex prints an empty Lua table as `{}`, not `[]` (seen with `rex do -e 'return {empty={}}' --json`
on Rex 1.0.1), so the plugin fixtures use `{}` for every empty list.

- `rex-fleet-health.json`: `fleet health --json` at rex-fleet `ef2b2dc`. Document
  `src/health.rs:165-175`; a host `src/health.rs:34-52` plus `failing` and `ok_percent`
  (`:197-202`); `last_failure` `:24-32`; states and error kinds `src/result.rs:5-13,27-51`; counts
  `src/result.rs:122-130`; `v` `src/inspect.rs:20`; `run_id` is a ULID (`src/run.rs:287`).
- `rex-ledger-list.json`: `rex --autostart=false do ledger_list --json limit=20` at rex-ledger
  `08a08f1`. Document `lua/rex_ledger/actions.lua:471-489`; an entry is the line the shell hook
  writes (`hooks/ledger.sh:535`), with `actor_src` from `hooks/ledger.sh:183-205`. `session` is
  usually empty (`lua/rex_ledger/actions.lua:62`).
- `rex-status-triage.json`: `rex --autostart=false do rex_status_triage --json update_state=false`
  at rex-status `5255c98`. Action `lua/rex_status/init.lua:188-207`; document
  `lua/rex_status/triage.lua:439-445`; counts `:407-416`; a pane `:297-328`; bucket and reason
  `lua/rex_status/triage_detect.lua:413-433`; `delta` and `away_note` `:510-533`. Fields that are
  nil in Lua are left out.
- `rex-worktree-ops-ports.json`: `rex --autostart=false do worktree_ports --json interactive=false`
  at rex-worktree-ops `d095859`. Action `lua/rex_worktree_ops/actions.lua:773-821`; a row
  `:794-798`; `live` `:754-771`. The `"ok"` in `live.*.status` is a guess: it is whatever the
  terminal's `ports` method answers.
