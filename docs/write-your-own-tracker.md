# Write your own tracker

A tracker is a taskstore protocol v1 executable: one JSON request on stdin,
one JSON response on stdout. No abacus change is needed — config only.

```sh
ABACUS_TRACKER_ADAPTER=command ABACUS_TRACKER_COMMAND='["./my-tracker"]' abacus tasks list
```

Or set `ABACUS_TRACKER_ADAPTER=files|bd-dolt|br-sqlite|tk`. Detection, in order:
explicit adapter, explicit command, `.beads/` (bd-dolt), `.tickets/` (tk),
else `files` (`.tasks/` in the tracker directory).

## Protocol v1, in brief

Request: `{"version":1,"method":"...","actor":"...","params":{...}}`.
Response: `{"version":1,"result":...}` or `{"version":1,"error":{"code":"not_found","message":"..."}}`.
Exit 0 for both; non-zero is a transport failure. Methods: `capabilities`,
`dispatchable` (list/ready/get), `create_task`, `rename_task`, `defer`,
`claim`, `release`, `heartbeat`, `close`, `move_task`, `comment`,
`get_metadata`, `put_metadata`, `revision`. Error codes: `not_found`,
`lost_race`, `not_owner`, `frozen`, `unsupported`, or any other string.
Full spec: taskstore `PROTOCOL.md` (v0.4.0).

## Reference: GitHub Issues

`scripts/gh-tracker` is a complete example over `gh` (no beads, no lambe):
tasks/queues via `dispatchable`, claim/release/close/comment via labels and
`gh issue` writes. `add`/`retry`/`stop` are not protocol v1 methods, so they
are expressed only as claim/release/close where the protocol can say them.
Test it with a fake `gh`: `sh scripts/test-gh-tracker.sh`.

## Packs

`packs/<name>/pack.json` is declarative only: pinned, checksum-verified
add-ons plus config. `abacus pack list|show|install|remove`; install previews
first and needs `--yes`; it never overwrites user config or installed tools,
and remove takes out only what the receipt says the pack added. No scripts
are executed by install.
