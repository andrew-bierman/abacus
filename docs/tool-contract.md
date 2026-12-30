# Tool contract

Providers are how abacus fills its fleet domains (Board, Tasks, Leases, Queues; Agents is native, below); users see domains, not
providers. `bd` (Tasks, with reads and allowlisted writes) is composed the same way as the tools
below: through its documented `--json` surface, behind an argv allowlist. Graph insights are not a
provider tool: they are computed in-process (see "Graph engine"). See `docs/design/2026-11-21-1700-feat-fleet-domains-plan.md`.

What a Beads-family tool exposes so an umbrella tool can compose it without tool-specific
logic. Lambe is the reference implementation; its owned wire spec is
`docs/api/state-api.md` in the Lambe repo and is cited here, not restated.

A tool is composable when it provides the first five items. The sixth is optional.

1. **`<tool> version --json`** prints one JSON object with at least `version` (string) and
   `api_version` (integer). The umbrella reads only `api_version` values it knows and
   reports any other as incompatible instead of guessing. Bump `api_version` only for
   breaking changes to the machine surfaces below.
2. **`<tool> doctor` and `<tool> doctor -json`** run health checks. The JSON form is an array
   of `{name, status, detail, fix?}` with `status` one of `ok`, `warn`, `fail`, `skip`. The
   process exits 1 only when a check is `fail`, and still prints the full report.
3. **`--json` reads.** Any state a user can see in the tool's CLI is also available as JSON
   with the same exit-code rules. Absent optional fields mean "unknown", and lists accept
   `null` and `[]` alike.
4. **Stable exit codes.** 0 ok, 1 a check or command found a problem, 2 usage error. Codes do
   not change within an `api_version`.
5. **Config and state discovery.** The tool documents where its config and state live and
   lets a caller select one instance (a `-config FILE` flag and an environment override).
   Several live instances without a selector is an explicit ambiguity, never a silent pick.
6. **Optional `serve` local API.** A read-only HTTP API on `127.0.0.1` only, bearer token
   delivered through a `0600` descriptor file, versioned routes, and a single JSON error
   envelope. Client duties (loopback check before sending the token, no redirects, bounded
   timeouts, never print the token) are in Lambe's state-API doc. Mutating routes need an explicit decision.

## Contract stability policy

See [docs/stability-policy.md](stability-policy.md) for the companion release-cadence and test-enforcement policy. Within the machine-readable contract (`--json` reports, `docs/schema/v1/` schemas, and `abacus serve --stdio` results):

- **Additive-only within `schema_version` 1.** Permitted changes: new optional JSON keys, new CLI commands or `serve` methods and notifications, new plain-string values for open-set fields (clients must ignore unknown keys and treat unknown string values as "other"), and new `core.ErrorCode` entries (clients treat unknown error codes as `failed`). Forbidden changes within `schema_version` 1: removing or renaming keys, changing field types or semantics, making optional keys required, or shrinking or adding values to closed schema enums (such as setup step `state` and `serve-tasks-since` `kind`).
- **Deprecation and removal overlap.** Any breaking removal or replacement requires a minimum of one full release of overlap—announced as deprecated in `CHANGELOG.md` while still emitted and accepted—before removal in a bumped version.
- **Version bump rules.** Any breaking change increments `schema_version` (and `protocol_version` if `abacus serve --stdio` framing or envelope changes). Clients must check `schema_version` and treat any higher version than they support as incompatible.

## What the umbrella reports

Detection has five states, and one exit-code rule covers all of them:

| State | Meaning | `doctor` shows | Exit |
|---|---|---|---|
| `absent` | the binary is not found | nothing (listed by `version` only) | 0 |
| `broken` | found, but `version` errors, exits non-zero or times out | a failing `tool` check | 1 |
| `preparing` | a built-in tool unpacked moments ago has not answered its first start yet (the system checks a new program before it runs) | a `tool` warning ("Starting for the first time"); `doctor`, `version`, `status` and `tui` wait for it, up to 60 s | 0 |
| `incompatible` | runs, but the `api_version` is unsupported or the output is unreadable | a `compatibility` warning | 0 |
| `ready` | usable | the tool's own checks | 1 only if one is `fail` |

A tool whose own `doctor` exits non-zero without reporting a `fail` check also yields a failing
check, so a red tool never reads green. Check statuses are a typed set (`ok`, `warn`, `fail`,
`skip`); anything else a tool emits is shown as `warn`. A ready tool whose state cannot be read
is shown with an `unavailable` reason and does not change the exit code (a labelled degraded
read, below, is not unavailable). Every tool subprocess
has a 10s deadline.

First-run timing: every command that detects does the same two steps. First the built-in tools are unpacked,
under their own 5 minute deadline that also bounds the wait for the extraction lock (one lock acquisition covers all
tools; a second abacus waits for the first). Unpacking time is never charged to the command's own deadline, and
Ctrl-C or SIGTERM stops it, removes the partial file and ends the process with the signal's exit status (130 for
Ctrl-C). Only then does detection start: each tool gets up to 8 s; a tool that has not answered is tried once more
for up to 25 s, with its subprocess deadline raised to match. Only if it is still silent is it classified:
`preparing` when its built-in copy was unpacked within the last 2 minutes (by this or another abacus), else `broken`
("detection timed out"). `preparing` is additive in `--json` (`detection.state`, `bundled.preparing`; schema
version stays 1) and is never a failure (a `tool` warning, exit 0).

Waiting for `preparing` tools is for people only: `doctor`, `version`, `status` and `tui` at a terminal re-detect
until they settle, with one global bound of 60 s that includes the detections themselves (a re-detection cut off by it is
dropped and the answer stays `preparing`). `--json` output and non-terminal stdout never wait: they report
`preparing` at once and exit 0. `abacus serve` never blocks on unpacking: requests during it get `preparing` for
every provider, and a notification on topic `engine` ("the built-in tools are ready") says when to refresh.

Known limits: the extraction lock is a no-op on Windows (two simultaneous first starts may both unpack; the atomic
rename keeps the result safe); how long macOS takes to scan a freshly unpacked program on first run is not measured,
which is why the classification uses an age window rather than a fixed delay.

All text that originates outside abacus (tracker titles, daemon messages, tool output) has
control characters removed before any front-end sees it.

The umbrella's own `--json` output carries `schema_version` (currently 1). Native clients should
check it and treat a higher number as a breaking change.

## Errors: stable codes

A command that fails prints its plain text on stderr, as always, and exits 0/1/2 with the meanings
above (2 is a usage error, 1 is everything else). Run with `--json`, it also prints exactly one
document on stdout, so a client never matches prose:

```json
{"schema_version": 1, "error": {"code": "not_connected", "message": "tasks: not connected. ...", "retryable": true, "unknown_outcome": true}}
```

`retryable` and `unknown_outcome` are omitted when false. `retryable` is true only for `timeout`, `changed`, `expired` and `busy` (run it again, after re-planning for `changed` and `expired`, after `retry_after_ms` for `busy`); `unknown_outcome` is true only for
`unknown_outcome`: the write may have happened, so show "result unknown", offer a refresh and never a
retry. `message` is the human sentence (control characters removed); do not parse it.

The set is closed and typed in core (`core.ErrorCode`); a client treats a code it does not know as
`failed`, since a new code is an additive change:

| Code | Exit | Meaning |
|---|---|---|
| `usage` | 2 | the command line is wrong (unknown command or flag, bad value, `--json` without `--yes` or `--dry-run`); nothing ran |
| `not_connected` | 1 | the domain has no working provider, or the provider says why it is not connected |
| `needs_setup` | 1 | the provider is there but first-run setup is not done |
| `not_found` | 1 | the task or other thing named does not exist (task views; a write's pre-read failure is `failed`) |
| `refused` | 1 | abacus declined on purpose and nothing was written (not confirmed, cannot verify, the task is not in the state the verb needs) |
| `changed` | 1 | what was planned no longer matches (the task moved, or `--expect-digest` differs from the plan made now); nothing was written, plan again |
| `already_applied` | 1 | this plan was already applied (single use) |
| `unknown_outcome` | 1 | the write may or may not have happened (timeout, cancel, killed, or the provider exited 0 but its answer could not be matched to the task asked for): "result unknown ... refresh before retrying", never "not applied"; the audit phase is `unknown` |
| `applied_mismatch` | 1 | the write landed but the result is not the one asked for |
| `audit_failed` | 1 | the audit log could not be written, so the write was blocked (fail closed) |
| `timeout` | 1 | a read ran out of time or was cancelled |
| `unsupported` | 1 | the provider does not offer what the command needs (for example it cannot read the task first) |
| `expired` | 1 | serve only: a held plan outlived its time to live (`plan_ttl_seconds`) and was not applied; nothing was written, plan again. The error carries `expires_at` |
| `busy` | 1 | serve only: more requests than the server takes at once (in flight plus its queue); nothing ran. The error carries `retry_after_ms` |
| `failed` | 1 | anything else that failed |

A failing command that already prints its own result document is exempt from the error document and
keeps its own: a `doctor` with a failing check (its report), a `tasks bulk` where some tasks did not
apply (its batch report, one outcome per task) and `setup` (its steps and results). `setup --repair
--json` and a `setup --json` that refused an unreviewed step put the same `error` object
(`{code, message, ...}`, from the closed set above) inside their own document, next to `results`, so a
client reads one place. `--json` is read as the command's own flags read it (`--json=T` counts, `--json=false`
does not, a `--json` after `--` or as another flag's value does not); only a command line that fails before
its flags are parsed falls back to looking for the word. Exit codes are unchanged, and a read that finds a domain not connected still exits 0 with the state in
the report. A command run without `--json` prints no document.

## Reference: how the umbrella uses Lambe

| Surface | Command or route | Used for |
|---|---|---|
| Detection | `lambe version --json` (`api_version` 1) | absent, incompatible or ready |
| Health | `lambe doctor -json [-config FILE]` | `doctor` aggregation, exit code |
| State | `GET /api/v1/state`, `/api/v1/queue` via the descriptor | `status`, TUI section |
| State dir | `lambe state-dir -json` | where descriptors live when `ABACUS_LAMBE_STATE_DIR` is unset; the answer is cached, and the documented default is the fallback if the command is unavailable or fails |
| Degraded state | `lambe status -json [-config FILE]` | only when no live daemon is found: a tracker-only subset, labelled `tracker subset` |
| Selection | `--lambe-config FILE` or `ABACUS_LAMBE_CONFIG` | `doctor -config`, descriptor `config_path` match |
| Peers (opt-in) | `ABACUS_LAMBE_PEERS` or `lambe-peers.json` beside abacus's `config.json` | extra live Tailscale state APIs merged into Queues |

The module can run only these argvs (`version --json`, `state-dir -json`, `doctor -json` and
`status -json`, the last two with an optional `-config FILE`); anything else is refused before
it reaches a process.

### Tracker subset (degraded read)

With the state API off or no daemon running (`ErrNoDaemon`), `status` runs `lambe status -json`
and shows what the tracker alone knows, labelled `tracker subset` (a `source` field in
`status --json`, a `source:` line in text, and a labelled Runs header in the TUI). It is never
presented as a live daemon: runs are the tracker's in-progress claims (no phase, no event
times), there is no queue, no gate rejections and no daemon identity, and the `daemon` block
(pid 0) is never used for process checks. Several live daemons (`ErrAmbiguous`) are never
degraded, and a failed or unreadable tracker read leaves the plain `state unavailable` reason.
The process-identity and loopback guards for the live API are unchanged.

### Multi-host peers (opt-in)

`abacus queues` (and the other live Queues surfaces) can merge state from other machines'
Lambe state APIs when they are named explicitly in a `0600` peer config file at
`$ABACUS_LAMBE_PEERS`, else `lambe-peers.json` beside abacus's `config.json`
(`~/.config/abacus/lambe-peers.json` by default):

```json
{
  "schema_version": 1,
  "peers": [
    {"name": "nucbox", "addr": "nucbox.tail1234.ts.net:5000", "bearer_token": "..."},
    {"name": "nzxt", "addr": "100.64.0.12:5000", "bearer_token": "..."}
  ]
}
```

Each peer endpoint must be a Tailscale MagicDNS `*.ts.net` name, a Tailscale CGNAT IPv4
address (`100.64.0.0/10`) or a Tailscale IPv6 address (`fd7a:115c:a1e0::/48`); loopback is
allowed too. The file must be a regular file with mode `0600`; an insecure or invalid file is
ignored (the local view still renders, with a degraded note). Tokens are never logged or
printed. Auto-discovered descriptors under the state dir remain loopback-only, PID/identity
checked and schema checked exactly as before. An unreachable peer is counted as skipped and
never hides runs from the local daemon or other live peers.

Decoding is tested against the fixtures vendored in `internal/lambe/testdata/contract/v1/`.

## Known gaps in the reference

None open. `lambe status -json` (andrew-bierman/lambe#51) and `lambe state-dir`
(andrew-bierman/lambe#52) shipped in Lambe PR #57 and are used as described above.

## Second reference: beads-lease (read-only, partial)

beads-lease (leases on the Beads hub) meets most of the contract: `version --json` with an
`api_version`, `doctor [--json]`, a `--json list` read with a `schemaVersion`, and stable exit
codes (0, 1, 2 contention, 64 invalid input, 130 interrupted). abacus runs exactly four argvs
behind an allowlist that rejects every other one (no acquire, release, heartbeat, run, sync or
plain `doctor`): `version`, `version --json`, `doctor --json` and `--json list`. Leases show as
held, stale or free.

- Detection runs `version --json` and reads `api_version` (1 is supported; any other value is
  `incompatible`). Missing or unparsable JSON means an older binary: abacus falls back to the
  plain `version` line, leaves `api_version` unknown and still treats the tool as `ready`.
- Health is the tool's own `doctor --json` (checks `actor`, `config`, `coord`, `hub`, where
  `hub` is a read-only `coord list --json`). Unknown statuses show as `warn`, an empty report
  is a `warn`, and a non-zero exit with no failing check adds a failing check. Older binaries
  keep a skipped `doctor` check asking for an upgrade.
- `list` needs the caller's `BEADS_ACTOR` environment variable (the claiming identity); abacus
  never sets it, and shows the tool's message as the unavailable reason when it is missing.
- Override the binary with `ABACUS_BEADSLEASE_BIN`. The tool reads the coordination hub named
  in its own config, so run abacus with the environment you would use for beads-lease itself.

## Built-in tools: one resolver

bd, lambe, beads-lease and the Board CLI are inside the binary (`internal/embedtools`, linked with
`-tags embedtools`). `core.LocateFound` is the one resolver, first match wins: an explicit
`ABACUS_BD_BIN`, `ABACUS_LAMBE_BIN`, `ABACUS_BEADSLEASE_BIN` or `ABACUS_BOARD_BIN`; the built-in
copy, extracted to `$ABACUS_TOOLS_DIR/<content hash>/<name>` (default
`$XDG_DATA_HOME/abacus/tools`, directory 0700, files 0700, owned by the user) and checked on every
start; then, in a build without embedded tools only, the sidecar folders next to the executable and
the `PATH`. An embedded build never reaches the sidecar or the `PATH` for a built-in tool: a failed
extraction is an absent tool with the reason. Extraction is atomic and serialized by a lock file, and
a hash mismatch against the manifest inside the binary fails closed. Child tools run with a private
directory of links to the verified built-in copies first on `PATH`, so a tool that runs another
finds the built-in one. `abacus licenses` prints the notices and license texts built into the file.

## Vercel Board (`board`, built in)

Verified against `@vercel/board` 0.54.0 (Apache-2.0) with its own `--help`, and its real `--json`
output (`internal/board/testdata`). Provides the Board domain (read) and Board post/reply (write).

- Identity (run with an environment that has no tokens, no team and no board setting): `board --help` must start with `board X.Y.Z: your Vercel team's message board` and
  contain `usage: board <command>` and the version must be 0.54.0 or newer; anything else is
  reported as not Vercel Board and never run again. The check runs on the extracted built-in
  binary with a token-free environment. Lookup: `ABACUS_BOARD_BIN`, else the built-in `board`. The
  unrelated npm package `vb` is never looked for or run.
- Read argvs, element by element, optionally followed by `--url URL`: `channels list --json
  --limit N [--after CURSOR]`, `read CHANNEL --json --limit N`, `read ID --json`, `tasks --json --limit N`
  (N 1-100). One Board read is at most 4 + 3 + 1 calls (up to 4 channel pages, followed by the cursor; a cursor that repeats, or cannot be passed on, ends the walk). Never `serve`, `tail`, `wait`, `inspect`
  (except the explicit-keypress handoff), `whoami` or any other write verb.
- Write argvs: `post CHANNEL --json [--url URL] --idempotency-key abacus-HEX16 -- TEXT` and
  `reply ID --json [...] -- TEXT`; the text follows `--` so it can never be an option.
- Failures are one JSON document on stderr: `{status, reason, message, next:[{command,argv,when}]}`.
  `reason` `missing_scope` is "no board selected" and `login_required` is "not signed in" (both
  state not-connected with the next step); `network_error`/`timeout` is a failed read (degraded).
- Truncation: more than 50 channels, threads shown for only the 3 most recently active channels,
  and a full page of 20 tasks are named in `truncated`; this does not make the domain degraded.
  A stdout answer over 4 MiB is cut off and the part is reported in `reason`.
- Names and limits, checked against the isolated local board (0.54.0): a channel is segments joined by single
  "/", each starting with a letter or digit; the board takes only lower-case letters, digits, "_" and "-"
  (upper case, ".", "a//b", "a/../b", "/a", "a/", "./a" and "a/-b" are refused as "invalid channel path"),
  so abacus refuses the structural ones before the confirm screen and leaves the rest to the board
  ("not applied"). A message is at most 10,000 UTF-16 code units (10,000 CJK characters pass, 5,001 emoji do
  not; it is not a byte limit); abacus caps a post at 4,000 characters (at most 8,000 units) and cuts a
  longer message it reads at 4,000, marked `cut`. A channel list pages by a cursor that is the last channel
  path on the local board; an unknown cursor restarts at the first page (abacus stops on a repeated cursor).
- Idempotency key (writes): the TUI makes a random nonce when a draft is opened, and the key is
  derived from (board, op, destination, text, nonce). The same draft retried after an unknown outcome
  reuses the key at any time; changing the text, channel or target (or opening a new draft) gives a new
  one. The command line keeps no draft, so its key uses a ten-minute clock bucket: best effort, not
  across a bucket boundary.
- Unknown outcome (writes): a timeout, cancel, runner error, `network_error`/`timeout` reason,
  unreadable stdout or an exit with no failure document is "result unknown"; permission_denied,
  login_required, missing_scope, channel_not_found and validation errors are "not applied".
  Captured from the real 0.54.0 CLI: `missing_scope`, `login_required`, `network_error`, `channel_not_found`. `timeout` never
  appears: the CLI has no client deadline, so a stalled board is cut by abacus's own deadline (a timeout, result unknown for writes).
- Environment passed on (BOARD_URL is never inherited; credentials only reach an https or
  loopback target): `HOME`, `PATH`, `TMPDIR`, `USER`, `LANG`, `LC_*`, `TERM`, `NO_COLOR`,
  the XDG dirs, `BOARD_URL`, `BOARD_NAME`, `BOARD_TOKEN`, `VERCEL_AUTH_TOKEN`, `VERCEL_ORG_ID`,
  `VERCEL_AUTOMATION_BYPASS_SECRET`, proxy variables, `NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`.
  Token values are redacted from every printed text.

board-beads is only the beads-backed backend a board can use; it stays a library (board-beads#15).

## Rex (`rex`), optional workspace

Provides the workspace capability (`core.WorkspaceProvider`): where a run, lease, task or queue
row lives as a terminal session. It is optional and pre-1.0 (the Rex CLI is closed source), and
nothing else depends on it. The UI says "workspace"; "Rex" appears only in Doctor, how-to-connect
and error text (and in commands you are shown to copy).

**Verified** against a real Rex, 0.1.0-preview.25 (API revision 24, macOS arm64), by running read-only
commands against a live server and the write commands in a throwaway session that was killed afterwards
(fixtures are in `internal/rex/testdata`, see its README):
- `rex --autostart=false ls --json` prints `{"sessions":[{"session_id","label"}]}` and exits 0. With no
  server it prints an error and exits 4 (the same for `window ls`, and for `-S <unreachable host>`,
  including an unresolvable name or `ssh://` host). A unix socket path over 103 bytes also exits 4, with
  a different message. Exit 2 is a usage error (an unknown flag); exit 3 is a session or block target that
  was not found (`session:<unknown>`, an unknown `-b`). Rex does not document its exit codes. A case where
  more than one server answers was not reproduced, so what exit that gives is unverified.
- `rex --autostart=false version --json` prints `rex_version`, `platform`, `commit`, `built_at`, `dirty`
  and `api_revision`, and has no `api_min_revision`. It exits 0 even with no server (it describes the
  installed program), so it cannot tell whether a server is running; the `ls` probe does.
- The argv order `rex -S HOST --autostart=false ls --json` (global flags first, `-S` first) is accepted.
  `-S` to a reachable remote host works (2026-12-07): `rex -S macmini --autostart=false ls --json` (a Mac mini, preview.25, over Tailscale, about 0.1 s) and the same
  to a Linux host by its label (0.5 s) print the same shape; `-S ssh://user@host` to a host that also has an `ssh://` endpoint answered too. abacus itself never
  passes `ssh://`: a host in `ABACUS_REX_HOSTS` is a name, so the reachable form is the host label (`macmini`, `nzxt-omarchy`), which Rex resolves to its stored endpoints.
  A gated test (`TestRealRemoteHost`, `ABACUS_REX_REAL_HOST`, `ABACUS_REX_REAL_ITEM`; `ABACUS_REX_REAL_FROM_REX=1` for the `@rex` path) ran the workspace read against the
  mini both ways: state `connected`, the item placed in the session of that name with match `exact`, in under 1 s with the default 2 s call timeout.
- `abacus rex layout` run inside a terminal of the mini's server (preview.25): `REX_SERVER` there is that server's own socket, so the plan names that server and
  the session is created there, not on the machine you typed from. `--yes` created the session with the five tabs and returned five panes. The dry-run and applied
  JSON carry `"plan_digest": ""` (empty), unlike every other write; there is no `--expect-digest` for it. From another machine there is no way to run it
  (writes never take `-S`; open a terminal there with `rex -S HOST` and run it inside).
- Rex 1.0.1 (API 31, local server): `ls`, `new --window --keep-open -c`, `window new -s SESSION TAB --focus=false --json`, `window ls`, `block ls`, `run --label`, `split`,
  `focus` and `events --json` printed the shapes the module reads, and `rex config check` loads `integrations/rex/abacus.lua` without an error. Doctor reported API 31 as
  inside the checked range after the window was raised to 31.
- A terminal opened by Rex has `REX_SERVER` (`unix:///<socket path>` here), `REX_BLOCK` (a full block id)
  and `REX_BIN_DIR`. `REX_SESSION` is not set. Rex's skill says commands act in the session that holds
  `$REX_BLOCK`, and that a full pane id also names its session where a session is expected: `-s <block id>`
  worked with `window ls`, `block ls`, `capture`, `run`, `split` and `window new`. abacus therefore uses
  `REX_BLOCK` as the current session, and `REX_SESSION` (never set by Rex) only as an override.
- `rex whoami --json` prints the connection (`endpoint`, `rex_version`, `api_revision`, `session_count`, ...)
  and, inside a terminal, the caller's `session_id`, `window_id` and `block_id`. abacus does not use it
  for the session: Rex's skill warns it "may describe another pane" when Rex cannot tell which pane the
  caller is in, and a block id as `-s` costs no extra call and is resolved by Rex itself. It is the
  right call for a person (or a future doctor line) to check the connection. `rex --version` does not
  exist; the version is `rex version --json`.
- Terminology: a Rex session holds windows (tabs; `window new NAME` names one) and a window holds blocks
  (panes; `run --label` and `split --label` name one). abacus's `session`, `tab` and `block` fields mean
  those. `window ls -s` and `block ls -s` print `label` for each.
- The write shapes below ran: `window new -s SESSION TAB [-c DIR] --keep-open [--focus=false] --json -- CMD...`
  opened four tabs (each ran `abacus tui --tab X`, the tab names were the window labels), and `run -s` and
  `split -s ... -b` with a block id as `-s` made labelled panes. `focus -s SESSION BLOCK` exits 0.
  `events --json` connects and streams; its event content was only checked on preview.19.
- The compatible range of API revisions is 10 to 31 (14, 24 and 31 were run). The API has only added
  methods and fields so far (`window ls` gained `layout.split` objects between 14 and 24; nothing was
  removed), so a server that reports a revision above 31 is accepted, and Doctor says it is newer than
  abacus was checked against. A server that does report `api_min_revision` above 31 is incompatible; a
  missing minimum is 0. No real Rex reports one.

**Not verified**: more than one server answering, a `blocked` or `working` abacus tab on Rex 1.0.1 drawn in a Rex.app (the screen read was of the mini's 0.1.0-preview.37 app), `idle` from the real binary, `session.select` (the mini's Rex.app has Remote Control off), the `plan_digest` of `rex layout` being empty (found, not changed), the layout's tabs running anything (they were closed at once; they would read the host's own trackers), and `rex-tui`.

**Session of a write.** "Work on this" and `rex layout` open terminals in the current session:
`REX_SESSION` when it is a session id, else `REX_BLOCK` when it is a full block id, passed to Rex as
`-s <block id>`. The confirm screen says "the session this terminal is in". Neither set (or `REX_BLOCK`
malformed) is "not running inside a workspace session"; `rex layout --new NAME` still works there.
`REX_BLOCK` is passed to rex like every `REX_*` variable.

**What abacus runs**, element by element, nothing else (the argv allowlist test lists refused forms):
`rex --autostart=false ls --json`, `rex --autostart=false version --json` and
`rex -S HOST --autostart=false ls --json`, and only with `ABACUS_REX_HOSTS=@rex` (below)
`rex --autostart=false hosts list --json`. HOST is a name, `user@name` or `name:port`: dot-separated
labels of letters, digits, hyphens and underscores (a label starts and ends with a letter or digit),
an optional user of up to 32 characters, an optional port from 1 to 65535, at most 253 characters in
all, never a leading dash, never an IPv6 literal. A session slot (`-s`) holds a session id, the name of a session abacus is about to create, or a full block id (`block:` and 8 to 64 letters, digits or hyphens). `--autostart=false` is always there, so a read can
never start a server. Never `new`, `send`, `capture`, `api call`, `window`, `server`, `config`, `do`,
`hosts add` or `hosts remove`; `hosts list` is never given `-S` and never runs without `@rex`.

**Program status (OSC 7501).** The cockpit (`tui`) and `monitor` write one report to their own terminal, in
the format of the Rex docs page "Program Status Protocol (OSC 7501)" (revision 0.4):
`ESC ] 7501 ; state=S[:kind=K]:app=abacus[:msg=BASE64] ESC \`, a root record. States used: `blocked`
with `kind=question` (Queues runs needing a person, a red Doctor indicator; in `monitor`, agents waiting),
`working` ("Refreshing") while a read is in flight, `idle`; `clear` on exit. It is written only when
`REX_BLOCK` is set, `TERM_PROGRAM=rex`, stdout is a terminal, `TERM` is set and not `dumb`, and
`ABACUS_REX_STATUS` is not `0`. It goes through the same locked writer as the screen, so it never lands
inside a frame; a change is held until a second has passed since the last report. Feature detection
(`OSC 7501 ; ?`) is not used (it needs a reply read from the terminal); terminals that do not know the
sequence ignore it. `clear` without an id removes every record of that terminal. A process killed with
SIGKILL cannot clear; Rex drops `blocked` and `working` records when the shell prompt returns.
Observed on a real Rex (2026-12-07; server 0.1.0-preview.25, API 24, on a Mac mini over `rex -S`, with its Rex.app 0.1.0-preview.37
as the client; and a local server 1.0.1, API 31). `rex block call -b BLOCK program_status` shows the record while the cockpit runs, on both:
- `blocked`: `{"state":"blocked","kind":"question","app":"abacus","msg":"1 need attention"}` in the demo cockpit (a run needing a person),
  `"msg":"Doctor needs attention"` when the Doctor indicator is red. The record's `owner` is the abacus process.
- `working`: seen from the real binary, not only a hand-written sequence: with a Queues read that took 10 s (a stand-in `lambe` that sleeps), the record was
  `working` / `Refreshing` for the whole read, then `blocked` / `Doctor needs attention` when it ended. The cockpit's `working` covers only the Queues read and the
  Doctor read; a Tasks or Board refresh does not set it. A demo read is too short to catch.
- `idle`: seen on the wire only from a hand-written sequence (`ESC ] 7501 ; state=idle:app=abacus ESC \`), because every real-binary setup tried
  (demo, an empty home, stand-in tools) ended `blocked`. The unit tests cover the `idle` the cockpit writes.
- Ctrl+C: the record list is empty a moment later, on 1.0.1 (local). On preview.25 it was seen before (2026-12-06); it was not repeated.
- A record needs a live owner: a one-shot `printf` of a report from a short-lived shell leaves no record (the list is empty), while the same report
  repeated from a running process stays. Rex drops a record when its owner exits.
- How Rex.app (the mac client) draws it, read from a screenshot of the mini's screen: the session list shows each tab (window) as a row. A `blocked` record
  replaces the row's title with its `msg` ("1 need attention", "Doctor needs attention") and adds a blue dot on the row icon; a `working` record keeps the
  tab's own label and shows a three-dot mark at the row's right edge (the `msg` is not shown); `idle` and no record look the same, the plain label.
  The `kind` is not shown in the row. No screenshot is stored; only the description. The app's Remote Control setting was off, so no client action
  (`session.select`) could be run, and the screen was only read, not clicked.

**Network egress.** `rex -S HOST` makes Rex talk to HOST, which may mean opening an ssh connection
to it. The machine names come from run data (any program can write them), so abacus contacts only
(a) this machine (compared by short host name, read without `-S`) and (b) hosts you list in
`ABACUS_REX_HOSTS` (comma-separated, validated as above, at most 16; an invalid entry is dropped,
never widened). The entry `@rex` is the one way to use the host labels Rex keeps: abacus then also runs
`rex hosts list --json` (no `-S`, at most every 30 s, only before a workspace read) and adds each label
that passes the same validation (Rex allows labels such as "Pretty Name", which `-S` cannot take; they
are dropped), within the same 16. Without `@rex` that command is never run, and a label Rex keeps but
you did not list is never contacted. A failing or unreadable `hosts list` leaves the configured list as
it was. A run on any other machine gets a placement with match `host-not-configured`, no
session, and a copy-only plan (the handoff command to run yourself). At most 8 hosts are read per
call, in parallel.

**Environment.** Rex runs with `HOME`, `PATH`, `XDG_RUNTIME_DIR`, `XDG_CONFIG_HOME`,
`XDG_STATE_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME` and `REX_*` only. Proxy settings,
`SSH_AUTH_SOCK`, `DISPLAY`, `WAYLAND_DISPLAY` and every token are deliberately not passed, so `-S` to
a host that needs a key from your ssh agent will not authenticate unless you opt in:
`ABACUS_REX_PASS_ENV=SSH_AUTH_SOCK` (comma-separated upper-case names, at most 8; `LD_*`, `DYLD_*`,
`BASH_ENV` and `ENV` are refused). Output is capped at exactly 1 MiB per call.

**Probe timeout.** `ABACUS_REX_PROBE_TIMEOUT` is the duration of the startup probe (`ls --json`): a Go
duration such as `2s` or `750ms`, from 100 ms to 30 s, default 500 ms. A value that does not parse or
is out of range is ignored, the default is used, and abacus prints one warning line on stderr
(`ABACUS_REX_PROBE_TIMEOUT=<value> ignored: ...`). A probe that times out is incompatible (below).

**Time and ownership.** A workspace read has a one second budget for the whole call, however many
hosts (core owns the budget). core runs it concurrently with the Board and insights reads, so a
slow Rex cannot lengthen them; a read that runs out is a degraded report. Each call also has a
2 s deadline (the probe 500 ms by default, changeable with `ABACUS_REX_PROBE_TIMEOUT`). The adapter owns caching: each host's session list is reused for
3 s within one process (a TUI refresh, or several reads in one command), so a hung Rex costs one
call per 3 s, not one per read; a reused list marks the report `stale`. A new detection clears it.

**Detection and states.** Inside a Rex terminal (`REX_SERVER`, `REX_BLOCK` or `REX_SESSION` set) the probe
is skipped and `version --json` gates the revision. No `rex` binary (`ABACUS_REX_BIN`, bundled, then PATH): absent, and quiet
(not in `version`, Doctor or the tool list). Binary but no server (the probe, or `version`, exits 4):
ready, with a `skip` check ("no Rex server running (optional)"); a read then says "not connected"
with how to start one. Incompatible, which Doctor shows as a `warn` and `version` lists: a probe
that cannot run, times out, exits other than 0 or 4 (including 3), or prints
an unrecognized shape; a failing or unreadable `version --json`; or an API revision range that does
not overlap ours. The gate is on interval overlap: compatible iff `api_revision >= 10` and
`api_min_revision` (0 when absent) `<= 24`. `{24}` and `{99}` (no minimum, as a real Rex prints) are ready;
`{25, min 25}` is incompatible.
A revision or minimum that is a string, a fraction, null or negative is reported as "not a whole
number", a missing `api_revision` as missing. Never `fail`, so Rex never changes the exit code or
says "needs attention".

**`ls --json` shape.** `{"sessions": null | [{"session_id": string, "label": string}]}`. Anything
else (a missing or mistyped `sessions`, a session with no id) is "unrecognized rex ls output": the
read is degraded, never a healthy empty list. At most 500 sessions per host are looked at; more
sets `truncated` on the report and `500+ sessions` in status.

**Placement.** Session labels come from `ls --json`, pane labels from `block ls -s` and window (tab) labels
from `window ls -s` (the label and the pane the tab focuses). A pane claim outranks a tab claim, which outranks
the session's own name; a tab placement has `tab` set and `block` the focused pane, so a jump goes there.
Beyond the plain match, two labels from other Rex tools count: `wt.<slug>.agent` (the agent pane of a
rex-worktree-ops worktree; its `dev` and `tests` panes claim nothing) and `fm-<id>` (a firstmate tab), each
matched by its slug or id like a label of its own, so the slug must be the whole item id (`bd-7`, not `bd-7-fix`). A label matches an item id exactly (one of
the label conventions, by default the id, `Lambe · <id>`, `Lambe: <id>` and `Lambe - <id>`, as
`{id}` templates in `Options.LabelConventions`) or by containing it as a whole word (`LAM-1` does not
match `LAM-12`, and `bd-1` does not match `bd-1.2`: a dot followed by a letter or digit continues an
id). Ids of one character never match. Matching sees the whole sanitized label; only what is shown
is cut to 64 characters. One claimant is a placement; two or more is an ambiguity with every
candidate (up to 8, then `truncated`) and nothing is picked. Labels come from other programs: control,
bidi, zero-width and every other Unicode format character are removed, in the adapter and again in
core.

### Workspace JSON

`status --json` gains a top-level `domains.workspace` only when there is something to report
(additive; `schema_version` stays 1; byte-identical without a provider):

```
"workspace": {
  "state": "connected" | "not-connected" | "degraded",
  "reason": "...", "how_to_connect": "...",          // clipped to 300 and 200 characters
  "placements": [ { "id": "pl-<12 hex>", "item": {"kind","id","host"}, "host", "session", "tab",
                    "label", "match": "exact" | "label" | "host-not-configured" | <future>,
                    "open": { "rungs": [ {"name": "handoff", "argv": [...], "interactive": true} ],
                              "copy": "...", "note": "..." } } ],
  "ambiguous": [ { "item": {...}, "candidates": [ <placement> ], "truncated": true } ],
  "stale": true,      // some of this is a short-lived cached read
  "truncated": true   // something was cut: sessions, placements, or one with an unsafe host name
}
```

`open.rungs` is always a list (never null), possibly empty. A rung is tried in order, only on an
explicit keypress and never by core; `interactive` says it takes over the terminal. A rung or `copy`
that sanitizing would change is dropped, never altered. Hosts are never clipped: one that is too
long or would change is dropped with its placement and `truncated` is set. Unknown `kind` and `match`
values pass through.

**Open plan.** Rung `handoff`: `rex -S <machine>` (the located binary's path when found), the same
argv Queues' `o` runs today, then the same command to copy. A machine that was not configured for
reads: no rung, the command to copy, and a note. A session on this machine (no host recorded): no
rung (focusing or selecting a session is unverified), the command to open the workspace as `copy`
and a note naming the session to pick. Core and the adapter only build the plan; a front-end runs it
on an explicit keypress.

Earlier verification (0.1.0-preview.19, API revision 14, an isolated server on a temporary socket):
`ls`, `version`, `block ls -s`, `window ls -s`, `capture -s -b --trim`, `focus`, `run`, `split`, `new`,
`window new` (each with `--json` where it exists) and `events --json`.

**Pane placements.** A pane whose own label names an item (a pane opened by "work on this" carries the
item id as its label) is the item's placement, with the session that holds it; `Placement.block` is
additive. `block ls -s` is read per session (at most 24 sessions, 4 at a time, 600 ms, best effort).
Two panes naming one item are an ambiguity, never a pick.

**Writes** go through the shared gate (plan, confirm, single use, audit before and after; a timeout,
signal or unexpected exit is "result unknown"). Exact argv shapes, always `--autostart=false`, nothing
that sends input, closes, moves or renames, `api call` unreachable:
`[-S HOST] focus -s SESSION BLOCK`; `run -s SESSION --label ID [-c DIR] --keep-open --json -- CMD...`;
`split -s SESSION [-b BLOCK] --split=right --label ID [-c DIR] --keep-open --json -- CMD...`;
`new NAME --json --window TAB [-c DIR] --keep-open -- CMD...`;
`window new -s SESSION TAB [-c DIR] --keep-open [--focus=false] --json -- CMD...`. Only focus takes `-S`,
and only for a host in `ABACUS_REX_HOSTS`; work and the layout use the current session (above) or a
session they create. `rex layout` opens Board, Tasks, Leases, Queues and Agents tabs, leaving open ones alone. The agent command (`config set agent_command
'["prog","Work on {task_id}: {title}"]'`) keeps every word one argument; a title that would start a word
with `-` is refused.

**Terminal reads** (`capture`) keep the end of the output (128 KiB, 200 lines of 240 characters),
sanitized, within a 2 s deadline, and only for a visible detail pane.

**Change feed.** `events --json` (one process, own process group, killed on exit) invalidates the
session and pane caches on session, pane, tab and rename events only (client connections, which every
rex command makes, are ignored so reads cannot cause reads). While it is connected a read is reused up to
60 s; otherwise 3 s polling as before. It reconnects with back-off (1 s to 1 min, 5 min if it never
connected) and never starts a server.

**Not done**: `session.select` (needs a client).

**Deferred** until someone runs them against a real Rex and records argv and JSON: `rex window
focus`, `session.select` (also needs a client with Remote control on; `rex-tui`
support is unknown), window labels via `session.view`, `rex hosts`, program status, spawning. A
rung is data (a name and an argv), so each is a new value, not a new type.
## Agents (native feeds, plus an optional built-in monitor)

The Agents domain has no required tool. Any module that implements `core.AgentFeed`
(`Agents(ctx) ([]Agent, AgentsExtra, error)`) is a feed; `core.ReadAgents` runs every ready feed side by
side (each under a 10 s deadline), merges the answers by harness and pid or session id, and turns a
failed feed into a note instead of failing the domain. The report is `AgentsReport` (`schema_version`
1; additive only; `agents` is `[]`, never null). Pointer fields are nil when unknown. `state` is a
closed set and `source` says how it was learned.

- Native feed (`internal/agents`, module `agents`): process list, session-file tails (Claude Code, Codex,
  pi), OpenCode's session database (read-only, immutable), per-repository uncommitted-file counts (one
  fixed read-only `git status`), tmux panes and each agent process's `REX_BLOCK` (no other variable of its
  environment is kept), every source injected, nothing written. It also reports
  rate limits (`rate_limits[]`, one per harness, each marked `stale` by the feed that read it). The optional `host` object is the machine's own load (`cpu_percent`, `mem_used`, `mem_total`, `load[3]`; absent parts are unknown). See `docs/agents.md` for limits and state inference.
- Live monitor (module `abtop`, built in, optional): argv allowlist is exactly `--json`; deadline 15 s;
  output capped at 8 MiB; environment reduced to HOME, PATH, USER/LOGNAME, TMUX*, XDG_*, TMPDIR, LANG,
  CLAUDE_CONFIG_DIR and CODEX_HOME. Output is read tolerantly (unknown fields ignored, missing ones
  unknown). It has no schema version, so the shape of the pinned release is the contract, and anything
  without a `sessions` list degrades to a note. No write path exists.

## Demo mode, `--tracker`, interrupts and `version --json` for clients

- **`--demo` (or `ABACUS_DEMO=1`)** on every read command (`board`, `tasks` and `tasks list|show|board|graph|history`,
  `leases`, `queues`, `agents`, `monitor`, `status`, `doctor`, `setup`, `search`, `version`) serves the invented fixtures the demo
  cockpit uses. Nothing is contacted or read from disk. Every JSON document made this way carries the additive root key
  `"demo": true` (omitted otherwise; every schema in `docs/schema/v1` lists it as an optional boolean). A write verb
  in demo mode is refused with code `refused` and exit 1 before anything is confirmed, run or audited, unless it is a
  `--dry-run` plan (which works and says `"demo": true`); `setup` is only a report or a `--dry-run` plan, and in demo
  mode the report is the steps of a first run (the workspace and actor `needed` with their plans, queues `blocked`), so
  a client can show its setup sheet with no tracker (`setup --repair` is refused in demo mode: it would look at the real
  workspace folder); `config show|get|path` answer from empty demo settings with a demo path marker and never read the
  real settings file. Commands that change something with no plan to show
  (`config set`, `schema --out DIR`, `rex layout`, even with `--dry-run`) are refused outright (over serve,
  `plan.config.set` is a demo plan: it is shown, and never applied). This is one table (`internal/cli/effects.go`) checked before any command runs: a command or
  verb that is not in it is refused in demo mode, and a test enumerates every registered command against it. A demo
  `plan_digest` is never equal to a real plan's (it is hashed with a demo marker), so a demo review cannot satisfy
  `--expect-digest` on a real tracker. Behind the
  refusal, demo mode has no audit log, so even a write that got past it would be stopped by the gate. `--demo` cannot
  be combined with `--tracker` (usage error).
- **`--tracker DIR`** on `tasks` and every `tasks` verb (summary, list, show, board, graph, history, create, update,
  close, reopen, label, assign, priority, dep, comment, bulk), `search`, `status` and `doctor` selects the tracker for
  that command: it wins over `ABACUS_BD_DIR`, the working directory and the saved `tracker_dir`, and writes nothing to
  the settings. DIR is made absolute and must pass `core.ValidateTrackerDir` (holds `.beads/metadata.json`, not
  `.beads` itself, no control characters, owned by the user and not group or world writable); a failure is a usage
  error (code `usage`, exit 2) before any tool runs.
- **Interrupts.** While a write is being applied (single task verbs, `tasks bulk`, `board post|reply`, `setup`, `setup
  --repair`, `rex layout`), SIGINT, SIGTERM and SIGHUP (a closed
  terminal; left ignored under `nohup`) are caught: the running tool is stopped, the audit gate writes the
  outcome line with phase `unknown`, and the command exits 1 with the `unknown_outcome` error document under `--json`
  ("result unknown, refresh before retrying"). `tasks bulk` and `setup` keep their own result documents and add the
  same `error` object (`{code: "unknown_outcome", ...}`) to them whenever a result is unknown; a setup interrupted
  between steps runs no further step. `rex layout` says how many steps completed. The handler is removed after the
  first signal, so a second one kills the process. Outside an apply (reads, the confirm prompt) the default behavior stays,
  so a prompt can still be interrupted. A write that had already finished when the signal arrived reports its real result.
- **`version --json` `contract`** lets a client feature-detect:
  `{"schema_version": 1, "error_codes": 2, "plan_digest": true, "serve": true, "capabilities": ["bulk", "demo", "history", "reopen", "schema", "serve", "tracker"]}`.
  `error_codes` is the version of the closed code set (bumped when a code is added: 2 added `expired` and `busy`), `plan_digest` says every
  write has `plan_digest` and `--expect-digest`, `serve` says `abacus serve --stdio` exists in this build, and
  `capabilities` lists optional features, sorted. A client treats a capability it does not know as absent.

## Plan digests: apply exactly what was shown

Every write goes through plan, confirm, single-use apply and audit. Over the command line those are
two processes (`--dry-run`, then `--yes`), so the second could build a different plan than the one a
person confirmed. The plan digest closes that:

- `--dry-run --json` of every write (single task verbs, `tasks bulk`, `board post|reply`, `setup`,
  `setup --repair`) includes `plan_digest`: sha256 (64 lowercase hex digits) over the operation, the
  targets, every exact argv in order, and the guards (the status or assignee the plan was made against;
  for a batch, each task's own, and the tasks left out). It does not include anything a person reads
  (titles, ages, wording) or a value that differs per run (a repair's `.beads` set-aside folder name).
  The encoding is length-prefixed, so no two plans share bytes. A Board plan's argv carries its
  idempotency key. On the command line the key comes from the content alone (target, channel or reply
  target, text) with no clock, so a dry run reviewed long before the apply, or across any boundary, has the
  same digest. A double post is guarded by the audit log instead: a post whose content was recorded (attempt,
  ok or unknown) in the last ten minutes is refused (code `refused`, in a dry run too) unless `--again`, and a
  post made again gets a key the log has never recorded, so the board does not silently drop it. An audit log
  that cannot be read stops a board write.
- **Setup step states are a closed set.** `setup --json` and `setup.state` give every step a `state`, and it is one of
  `done` (nothing to do), `needed` (a plan is available and `setup` applies it), `blocked` (needed, but it cannot be
  planned yet: the message says why, for example Queues before the workspace exists), `unavailable` (abacus's own
  tool for the step is not here) or `repair` (a half-created workspace: only `setup --repair` applies it, and
  the step is then `repair`, not `workspace`). Unlike the other state strings of this document, which may
  grow, this set is closed for `schema_version` 1: the schema (`setup.json`) lists it as an `enum` and
  the Go type (`core.StepState`) is tested against exactly these five values, so a client can switch on it.
  A new state would be a `schema_version` change. `step` is `workspace`, `queues`, `actor` or `repair`.
- The setup digest covers every step, blocked ones included with their reason, and the exact argv each
  planned step would run. With `--expect-digest`, `setup --yes` re-plans each step before running it and does
  not run one whose command differs from the reviewed one, or that was blocked when reviewed and became
  runnable since (creating the workspace unblocks Queues: that second step needs a new review). The result
  document says so (`error.code` `changed`) and the earlier, reviewed steps stay applied.
- Every write accepts `--expect-digest DIGEST`. The apply plans again, and when the digest differs
  (the task moved, the argv would differ, a task left or joined the batch, the plan no longer builds)
  it exits 1 with code `changed`, before anything is confirmed, audited or run. A malformed digest is
  a usage error. With `--dry-run` it makes the same check.
- The applied envelopes echo `plan_digest` (`{applied, result, plan_digest}`; the bulk report carries
  it too), so a client can show which plan ran.
- This is what the process boundary allows: it proves the plan equals the confirmed one, not that two
  processes cannot both apply it. The audit log, the tracker's own guards and the client serializing its
  applies cover that; the single-use id remains in-process.

## Bulk task changes

One verb on up to 25 tasks, through the same gate as a single write: `core.PlanBulk` plans one
single-task change per task (so each has its own exact argv from the same allowlist; a task the change
no longer fits is left out and named in `skipped`), the front end shows the whole plan and asks once,
and `Applier.ApplyBulk` runs it. Nothing is atomic. Before each task is written it is read again and
checked (the status it was planned against, then the edit's own check); a task that changed or cannot be
read is skipped, never written. A failure does not stop the rest; a timeout makes that task
and every task after it `unknown`, while an interrupt makes the tasks that were never started `not_run` ("interrupted; nothing was sent") and only the one in flight `unknown`; an audit log that cannot be written stops the batch (`not_run`), so
nothing is sent unrecorded. The batch plan and each of its tasks are single use. Every audit line
carries the same `batch` id (additive field of the audit entry). Every audit entry also carries `via`, the front end that made the write: `cli`, `tui`, `mac` or `serve` (additive; older lines have none). `abacus tasks bulk --json` prints
`{schema_version: 1, batch_id, op, applied, skipped, failed, unknown, not_run, items: [{id, outcome,
detail, argv}]}`; the exit code is 0 only when every task was applied: tasks left out at plan time (already closed, already that priority, ...) are in `items` as `skipped`, so a batch with any of them exits 1. `--ids` must be whole task ids: one the tracker resolves to another id (a prefix) is refused. The verbs are close, status,
priority, label add or remove and assign; never delete, comment or dependency edits.

`--query Q` (or `-q`) names the tasks by filter instead of `--ids`; exactly one of the two is required, and an empty
query is a usage error. It takes the rows `abacus tasks list --query Q` prints, in that order: the same grammar, the
same default preset (`open`; `--preset ready|blocked|closed|all` changes it) and the default sort. From there on it is
the same batch: each task is read, planned and guarded as above, and the JSON has no extra fields. In text mode one line
before the plan gives the query, how many tasks matched and which of them are taken. The count is checked before any
single task is read:

- No match, or an `--offset` past the last one, exits 1 with code `refused`.
- More than 25 matches without `--limit` exits 1 with code `refused` and names the count. `--limit N` (1 to 25) with an
  optional `--offset N` takes one part of the matches; each run is its own batch with its own confirm.
- The query runs again on every call. A change that takes tasks out of the matches (closing them, under the `open`
  preset) moves the rest up, so run the same `--limit 25` again; use `--offset 25` only when the changed tasks still
  match and keep their place.
- With `--expect-digest`, any change in the taken tasks since the review, none or too many included, is `changed`.
- The list must come from the tracker that is changed; a task list read from anywhere else is refused with code
  `unsupported`. A read-only task source on its own (GitHub issues, a local task file) has nothing to write to and is
  `not_connected`, as with `--ids`.
- Where no single tracker is in reach, `abacus tasks list` shows every project. A batch changes one tracker, so the
  query is refused with code `refused`, whatever the count, until `--project NAME` says which.

## Graph engine (in-process)

The Tasks insights (top picks, blockers, critical path, bottlenecks, influence, cycles, actionable and blocked counts) are
computed inside abacus, in one in-memory pass, behind `core.InsightsProvider` (`internal/graph`: the
definitions in `engine.go`, the algorithms in `internal/graph/engine`). There is no switch and no
program to run. It needs nothing installed beyond `bd` (already required for Tasks), and it never
applies to `--demo`. `abacus doctor` shows `insights` and `export` lines for it.

**What the engine reads.** Issues come from `.beads/issues.jsonl` in the tracker directory the
Tasks tab uses (`ABACUS_BD_DIR`, a tracker at or above the working directory, the saved
`tracker_dir`, or the managed workspace). When that directory is known the export must be in it:
nothing above it is read, because an export in a parent belongs to another project. With no
directory set the search starts at the working directory and walks up through its parents. An
export or `.beads` directory that is a symlink resolving outside the directory it was found in is
refused with a plain reason, never read. The reader takes
JSONL or a JSON array with `id`, `title`, `status`, `priority`, `issue_type`, `updated_at`, `labels` and
`dependencies` (`{issue_id, depends_on_id, type}`; a bare id counts as a blocking dependency; an
empty type is `blocks`), and an optional `blocks` list on the blocker. It never writes.

**A tracker without an export file.** bd's default setup keeps no `.beads/issues.jsonl` (its
auto-export is off). When no export file is found, the engine reads the tracker itself through
the bd adapter's read allowlist: `bd [-C DIR] --readonly export`, one fixed argv that prints the
issues as JSONL on stdout and writes nothing (records that are not issues are skipped). A file,
when there is one, wins. If that read fails the insights show as unavailable and Doctor names the
reason. An empty tracker is "no tasks yet" and the analysis is not run.

**Stale exports.** An export file is a copy the tracker writes after changes, so it can trail the
tracker's own data (a live `bd export` read has no such lag and no age line). abacus compares the export's modification time with the newest of
`.beads/*.db` (and its `-wal`) and the `.beads/dolt` directory. If the data is newer by more than
5 seconds, the insights header is degraded with "the issue export is 6m older than the tracker
data, so these numbers may be out of date" (the graph is still shown) and Doctor warns on an
`export` line. With no database to compare against, or a current export, the header carries the
export's age (`export 10m old`) after the counts, and Doctor shows the age. Modification times are
the only signal: a tracker that rewrites the export without changing its data looks current, and
a clock change can mislead it.

**Memory ceiling.** The whole export is read into memory and decoded before analysis, so the
reader refuses anything over 64 MiB with `export larger than 64 MiB` (Doctor shows the same
reason) instead of an unreadable-issue error. The cap bounds the file, not the working set: the
decoded issues and the graph each hold their own copy, so expect a few times the file size in
memory while an insights read runs. A tracker near the cap needs a bigger limit in a later
release; today it shows the insights as unavailable.

**Bounds.** The analysis runs on the caller's goroutine, checks its context as it goes and starts
nothing in the background, so a timeout or cancel ends it with that error. 20,000 issues take about
0.1 s. Betweenness is exact up to 1,000 issues and estimated from 1,000 evenly spread sources above
that. Above 50,000 issues the centrality scores (bottlenecks, most depended on) are skipped, the header is
degraded with a plain reason, and everything else is still computed. At most 100 cycles are listed.

**Definitions.** "a blocks b" means b depends on a; both spellings are the same edge. Only the
dependency types `blocks` and `conditional-blocks` hold an issue back, and a `waits-for` gate holds it
while the target has an unclosed child (with `any-children`, until the first child closes); `related`,
`discovered-from` and any type abacus does not know never do. `parent-child` is not an edge: a child
is not ready while its open parent has unmet dependencies, and a parent with open children is not
offered as a next pick. `tombstone` reads as closed; any other status abacus has no name for is
parked (neither closed nor ready). Every id, title and reason in the report is sanitized.

- *Ready* is status `open` or `in_progress` with every dependency closed. *Blocked* is an unfinished
  dependency or a `blocked` status; deferred and custom-status issues are in neither count.
- *Unblocks* of an issue is the number of tasks that become ready when that issue alone is closed.
  *Blockers to clear* are open issues that unblock something, most first.
- *Next picks* are ready `open` work that is not an epic and not a parent with open children,
  ranked by a score in [0, 1]: 0.25 unblocks (relative to the most any issue unblocks), 0.20
  priority (P0 is 1, P4 is 0), 0.40 PageRank (damping 0.85, on the dependency graph, relative to the
  highest) and 0.15 chain length (relative to the longest), ties by priority then id. With no such
  work the ready `in_progress` work is ranked the same way; with nothing ready there are no picks.
  Reasons are short phrases built from the same terms.
- *Critical path* is a per-issue height score: the number of issues in the longest chain that starts at
  the issue and runs through the issues waiting on it, not an ordered path (a diamond lists both
  middle issues with the same score). Closed issues are left out first. A dependency cycle among
  open issues leaves it empty for the whole graph and `critical_path_note` says why.
- *Bottlenecks* are betweenness centrality (Brandes, unnormalized) over the open issues. *Influence*
  is eigenvector centrality (power iteration, 50 rounds) over all issues, listed for the open ones.
  A score of zero is not listed.
- *Cycles* are one per group of open issues that wait on each other (strongly connected
  components), shortest first, written start to start.
- *Tracks* are groups of issues linked by dependencies or parent-child links; each lists its ready
  issues by priority then id.

All orderings are deterministic: ties break on id, and the input order never matters.

**Differences from the tool the engine replaced** (checked on the checked-in fixtures and 400 seeded random trackers of 3 to 59
issues with cycles, closed issues and parent-child links; counts, graph size, cycles,
critical path, influence, tracks and blockers agreed on all of them):

| Area | Before | Now |
| --- | --- | --- |
| Next-pick score, order and reasons | a different weighting (heavier on PageRank, unscaled) and its own wording | the score above; the first pick is the same on all fixtures and on 351 of the 395 random trackers that have ready work |
| Nothing ready | the list showed work that cannot start (deferred, blocked) | no picks |
| Zero scores | bottleneck and influence entries of 0 were listed when a tracker had closed issues | never listed |
| Bottlenecks on 500 to 1,000 issues | estimated from a sample | exact (estimated above 1,000) |
| Cycles listed | at most 50 to 1,000 by tracker size | at most 100 |
| Over 50,000 issues | all scores | centrality skipped with a note |
| Pick scores | on a different scale | on the scale above (`score` is the same JSON field) |

The JSON of `abacus tasks insights` and `abacus tasks graph` is unchanged in shape.

**Licensing.** abacus computes the insights itself from the published algorithms; no third-party
graph library is linked. The libraries that are linked (gopsutil, sqlite and the Go modules in
`abacus licenses`) ship their licenses as described in [Built-in tools](built-in-tools.md).

Fixtures: `internal/graph/testdata` holds hand-written trackers (`*.jsonl`, including the seven
invented issues behind the recorded reference documents) and hand-written reference documents in
`testdata/robot` (worked out from the graph shapes, not captured from a run). The only recorded
output is `testdata/reference`, static JSON whose provenance is in its README. Property tests in
`internal/graph/engine` check each algorithm against brute-force definitions on seeded random graphs.

## Schemas and fixtures for clients

`abacus schema` prints the JSON Schemas (draft 2020-12) of every `--json` output, generated by
reflection from the Go types the CLI encodes (`core.SchemaSpecs`); `abacus schema NAME` prints one, and
`abacus schema --out DIR` writes them all (`NAME.json`): every file is checked first, then written
atomically (a temporary file in DIR, renamed), a symbolic link is never written through or replaced, and a file
that is not an abacus schema (it carries `"x-abacus-schema"`) is not replaced unless `--force`. The checked-in copy is `docs/schema/v1/`. A test
regenerates the schemas and fails when a Go type changed without the file (`go test ./internal/core
-update-schema`, then review the diff: only additions are allowed within `schema_version` 1), and
another validates every contract golden against its schema. The schemas follow `encoding/json`: field
names and `omitempty` (optional) from the tags, embedded structs flattened, a nil list may be `null`
unless the field is `omitempty`, `time.Time` is a `date-time` string, and a type with its own marshaler
(`OpenPlan`, `OpenRung`) has non-null lists. Closed sets that may grow (states, kinds, statuses, error
codes) are plain strings, never schema enums, so an additive value does not break a generated client. The
exceptions are sets the contract promises not to grow within `schema_version` 1: the setup step `state` and the
`kind` of `serve-tasks-since` are schema enums (a Go string type with `SchemaValues`, tested against the
documented values).
The schemas are open: an unknown key is additive, not an error. Every root requires `schema_version`
(1).

`internal/cli/testdata/contract/` holds the golden bytes of every command a client decodes, made from
the demo providers (invented data, nothing contacted) at a fixed clock: `version`, `doctor`, `status`,
`board`, `tasks`, `tasks-history`, `leases`, `queues`, `agents`, `search`, `config-show`, `setup`, `setup-applied`, a
`dry-run-*` for every write verb (create, update, close, reopen, label, assign, priority, dep, comment,
bulk, board-post, board-reply), `applied-*` for a task write, a batch and a board post, `error-*`, and
`schema-index`; the task views and search have theirs in `internal/cli/testdata/`. `go test ./internal/cli
-update-golden` rewrites them and refuses anything that is not a `schema_version` 1 object. `batch_id` is
a random per-run value, normalized in its golden.

## Serve mode

`abacus serve --stdio` is the long-lived form of this contract for a native client: JSON-RPC 2.0, one
message per line on stdin and stdout, no network port. Its read methods return the documents above (same
bytes as the command's `--json`, on one line), its errors carry the closed codes of "Errors: stable codes" in
`error.data`, and its writes are the plan and apply of "Plan digests" with a server-held single-use plan id.
`initialize` also returns this document's `contract` (the one `version --json` prints), so a client needs no
second process. The protocol, limits and the notification rules are in `docs/serve-protocol.md`; the extra
messages have schemas in `docs/schema/v1` (`serve-initialize`, `serve-plan`, `serve-applied`, `serve-error`,
`serve-tasks-since`).
Serve plans everything the gate offers, setup steps and `config set` included (`plan.setup`,
`plan.config.set`); in demo mode every plan is made and flagged `"demo": true` with a demo digest (the setup
steps and the settings too, `config set` against an empty settings file), and `apply` is refused. `tasks.since`
is the one serve read with no command: the task rows that changed since a fingerprint (`delta`), or `full` when
the fingerprint is unknown or too old. A `full` response contains every row from the snapshot identified by
its fingerprint.

## Settings

`config show --json` and `config get KEY` print the settings file; `config set KEY VALUE` (over serve,
`plan.config.set {key, value}`) changes one key after the same validation. A value is text on the command line; over
serve it is text too, and for `agent_command` also a list of strings. Every key and what it takes:

| Key | Value | Notes |
|---|---|---|
| `actor` | 1 to 64 characters: letters, digits, `.` `_` `@` `-`, starting with a letter or digit | the name leases are held under; a setup step offers a suggestion |
| `tracker_dir` | an absolute path, or `""` to clear | the tracker Tasks reads; relative paths are refused |
| `lambe_config` | an absolute path, or `""` to clear | the Lambe config Queues reads. Editable: set by the setup step for Queues, or by hand; a relative path is refused. The path is only remembered, never read at set time |
| `board_url` | an `https` URL (`http` only for localhost, `127.0.0.1` or `::1`) with no credentials, query or fragment, or `""` to clear | the board Board reads |
| `search_history` | `"on"`, `"off"` or `""` (the same as `on`) | `off` keeps no search history; queries are stored in plain text while it is on. Text only: a JSON boolean is `usage`. `config show` prints it as `"on"` or `"off"` (stored as absent for on) |
| `roots` | absolute folders as a path list (`:` separated on unix), at most 16, `""` clears; global level only | the folders `workspaces` and `--all` scan; `--root` and `ABACUS_ROOTS` win over it. Read back as the same path list |
| `exclude`, `include` | absolute paths or globs, or folder-name globs, as a path list (`:` separated on unix), at most 256, `""` clears; global level only | trackers the all-workspaces scan leaves out, and trackers it lists although the default rules skip them. `config add KEY VALUE` and `config remove KEY VALUE` change one entry of `roots`, `exclude` or `include` |
| `agent_command` | a JSON list of strings (the program and its arguments, 1 to 16 words, each at most 512 characters, `{task_id}` and `{title}` filled in per word, never in the program word, never split or run by a shell), given as that JSON text or, over serve, as a list; `""` clears | what "work on this" runs; changing it is audited (the argv, an attempt before the write and the outcome after) on the command line and over serve |

`config show --json` returns the typed `Config` (`config-show.json`): the same keys, with `agent_command` as a
list of strings there. A key that is not in the table is `usage`.

**Two levels.** Besides the user's file there is a project file, `.abacus/config.json` beside the tracker
(`.beads`), read from the working directory upwards and never for the home directory. Per key the project value wins
over the global one; a flag or an environment variable wins over both. Only `actor`, `tracker_dir` and `lambe_config` may
be set in a project file; `board_url`, `agent_command`, `search_history` (and later the scan roots) are global only, and
a project file that sets them, holds an invalid value, is a symlink, is not owned by you or is writable by others is
ignored with a note, never applied. `config show|get` print the effective values (`show --json` adds `sources`,
`project_path` and `notes`, all optional); `--global` and `--project` read one file only (`level` is then set); `set`
writes the global file unless `--project` is given, and `--project` outside a project is `usage`. Flags go before the key
(`config set --project actor ada`). Over serve, `config.show` still answers from the global file only.

## All workspaces

`abacus workspaces --json` (`workspaces.json`) is the table of contents of the global view: `roots` (scanned), `truncated`,
`excluded` (trackers the `exclude` setting hid), `notes`, `workspaces` (`name`, `dir`, `source` root|recent, `state` ready|error, `error`, `problem` and `suggest` (for an unreadable workspace whose folder says why: `no_database`, `worktree` or `server_down`, and one command to try), `tasks`, `open`, `ready`,
`blocked`, and optionally `lambe_config`, `lease_config` and `queues`: the Queues daemons tied to the project,
each `instance`, `machine`, `queued`, matched by `project_dir` or `config_path` from `lambe global --json`; absent with an older tool)
and `totals` (the task counts of all of them). `tasks list|board|summary --all`, `status --all` use the same scan.
In those, a task's `id` is `workspace:id` (ids repeat across trackers) and its `workspace` is set; rows and cards of a single
tracker are unchanged. A workspace that cannot be read is a line in `warnings` (and `state: "error"` in `workspaces`), the
others are still shown. `tasks summary --all` and `status --all` add `workspaces` (the same rows) and set `counts` to the totals.
The query language has `workspace:NAME`. Roots come from `--root` (repeatable), else `ABACUS_ROOTS` (a path list), else the
global `roots` setting (a path list, `:` separated on unix); `--root` without `--all` is `usage`, `--all` with `--tracker` is
`usage`, and with no roots at all `workspaces` and `--all` fail with `usage` and the command that sets them. Discovery
reads directory listings only, goes 4 folders deep, visits at most 2,000 folders and lists at most 200 trackers (`truncated`
says a limit was hit), skips `node_modules`, `vendor`, `target`, `dist`, `build`, `Pods` and hidden folders, never follows a
symlink and never enters a tracker it found. Writes are not offered in global mode.

## Clients

GUI clients, such as a later SwiftUI app, are front-ends over the umbrella's core and use the
same contract over CLI and HTTP (the umbrella's `--json` output is the stable surface for
non-Go clients). No FFI layer is needed. Rust-to-Swift bindings (for example uniffi-rs) were considered and not
adopted: the ecosystem is Go, and the contract already crosses languages.
