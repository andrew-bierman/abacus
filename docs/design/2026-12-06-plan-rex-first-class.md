---
title: Rex as a first-class workspace - what exists, what to build next
type: plan
date: 2026-12-06
execution: none
status: open
---

# Rex as a first-class workspace

Checked against Rex 0.1.0-preview.25 (API revision 24), its own docs (`rex skill show`, `rex --help`, `rex <cmd> --help`), the program status spec (superlogical.com/rex/docs/build/program-status), the owner's Rex plugins (rex-status, rex-ledger, rex-worktree-ops) and three outside integrations (firstmate `bin/backends/rex.sh`, collie, pi-subagents; only firstmate was read in full for this note). Shapes and exit codes are in `docs/tool-contract.md`. Words used here are Rex's: a session holds tabs (Rex windows) and a tab holds panes (Rex blocks).

## Already in place (PR "match the real Rex")

- Session from `REX_BLOCK`, `REX_SESSION` as override; detection from `REX_SERVER`, `REX_BLOCK`, `REX_SESSION`.
- `abacus rex layout`: one named tab per cockpit tab through `window new NAME -c DIR --keep-open --json -- CMD`, `--focus=false` for all but the first, tabs that exist are skipped by name (a rerun, or a retry after a timeout, opens nothing twice), a timeout is "result unknown" and says to look first.
- Jump and peek already exist in the TUI: `m` focuses (`focus -s SESSION BLOCK`, full ids only), a visible detail pane reads `capture -s -b --trim` (read only, sanitized, capped), a change feed (`events --json`, one bounded process, never starts a server) refreshes by event. Doctor says "updates by polling" only when its own short run has no feed connected; that wording could say so.

## Lessons from the integrations, applied or rejected

- Route by full ids, never by label (firstmate: labels are mutable and not unique; `rex focus` on a label can be ambiguous, exit 3). Applied: placements carry ids; a label only finds candidates, and two claimants are an ambiguity.
- Exit 3 is "target not found" (firstmate and our probe agree). Applied.
- Check the API revision from `rex version --json` (there is no `rex --version`). Applied.
- Resolve the caller's session from `REX_BLOCK` and refuse to guess when it does not resolve. Applied (we pass the block id; Rex resolves it).
- Check state before retrying after a timeout. Applied for the layout (tab names); not for `run`/`split` ("work on this"), where a retry could open a second pane: the plan already stops with "look at it before trying again".
- Send input into a pane (`rex send`, ledger's "put on prompt"): rejected. abacus opens panes and never types into an existing one; this is a stated security property.
- One session per home (firstmate): rejected; abacus uses the session the user is in.

## Naming, so abacus does not collide with other plugins

- rex-worktree-ops: a window per worktree, panes labelled `wt.<slug>.<role>` (`label_prefix` setting). rex-ledger records `REX_SESSION`/`REX_BLOCK` per command and has no windows of its own. firstmate: windows `fm-<id>`, home-scoped block labels.
- abacus tabs are Board, Tasks, Leases, Queues, Agents and panes opened for an item carry the item id (`bd-7`). None starts with `wt.` or `fm-`. Terminal lookup by worktree or repository name matches a session label or a pane label that equals or contains the name as a whole word, so a `wt.<slug>.agent` pane matches only if the slug is the whole-word name. Not done: reading window (tab) labels as placements, which is where a per-worktree tab from rex-worktree-ops would show up. `window ls -s` has the labels; it needs one more read per session within the existing budget. Size S.

## Program status (OSC 7501), to build

Spec read in full. Wire format: `ESC ] 7501 ; key=value:key=value ST` (ST is `ESC \` or BEL). Keys `[a-z]+`, values `[A-Za-z0-9_.,+/=-]*`, `state` required: `idle | working | done | blocked | error | clear`; `kind` (with blocked) `permission | question | auth`; `progress` 0 to 100 (working, blocked); `app` `[A-Za-z0-9_.+-]{1,32}`; `title` and `msg` base64 of one-line UTF-8 without control characters (msg at most 2048 decoded). A report replaces its record; no id means the root record; `done` and `error` outlive the process and prompt, `working` and `blocked` do not. Feature detection (`OSC 7501 ; ? ST`) needs a reply read from the terminal; abacus would skip it, since terminals ignore unknown OSCs.

Plan, nothing built yet:
- Emit only when `REX_BLOCK` and `TERM_PROGRAM=rex` are set, stdout is a terminal, `TERM` is not `dumb`, and `ABACUS_REX_STATUS` is not `0`.
- TUI: `app=abacus`; `blocked:kind=question` with `msg` "N need attention" when Queues has runs that need the user, `working` while a refresh runs, otherwise `idle`; `idle` on exit. `abacus monitor`: same states from the agents it shows. Report only on a change of state, at most once a second.
- Tests: a pure encoder with golden byte strings taken from the spec examples (the terraform example decodes to a known message), the same style as rex-status's golden files, plus a test that nothing is written off Rex or on a dumb terminal. Check against a throwaway Rex with `rex events -s SESSION --json` showing `terminal.program_status_changed`. Writing into a bubbletea alt screen needs the renderer's own output path, not a second writer. Size M.

## Hosts

`rex hosts list --json` prints `{"home","hosts":[{"host":{"id","label","endpoints"},"from","held"}],"warnings"}`; `-S` takes a host label from it, an address (anything with a port) or `ssh://HOST`. abacus already accepts a label as a host name (letters, digits, hyphens), so `ABACUS_REX_HOSTS=cmux-compute` works as an egress allowlist entry. Not done: `ssh://` forms (they make Rex run ssh; keep them out until someone asks), and reading `rex hosts list` to offer the labels (a new read shape and a new network-adjacent trust decision; the labels would still need to be in `ABACUS_REX_HOSTS`). Verified: `rex hosts list --json` shape on this machine; `-S <label>` to a reachable host was not run.

## Optional Rex plugin (Lua), not built

Rex loads `init.lua` from `$XDG_CONFIG_HOME/rex` (or `REX_CONFIG`), actions come from `rex.action`, `rex actions` lists them, `rex config check` loads a config and reports, `rex do FILE --action NAME k=v` runs one. A shipped `contrib/rex/abacus.lua` could register `abacus_cockpit` (runs `abacus rex layout --yes` in the current session) and `abacus_jump` (focuses the pane for an item id), installed by two copy-paste lines like the other plugins and never by editing `init.lua`. Left as design because the Lua API (`rex.action` argument shapes, how a plugin runs a command) was not read or run here; build it against a throwaway `REX_CONFIG` and `rex config check`. Size S to M.

## Events and `rex wait`

`rex events -s SESSION --json` is what the change feed already uses (session, pane, tab and rename events; client connections ignored). `rex wait` blocks until a pane's command exits and returns its exit status; it could mark a run's pane as finished without a poll, but a feed event (`child_exited`) already covers it. Not planned.
