---
title: Abacus as an optional Rex (Amber) plugin
type: plan
date: 2026-12-16
execution: phase 2 in the same PR series
status: open
---

# Abacus as an optional Rex (Amber) plugin

Owner request: Amber plugin support should be supported and optional. Checked against Rex 1.0.1, its Lua reference (`superlogical.com/rex/docs/reference/lua.md`), Amber's plugin authoring guide (rawnly/amber, commit 447d9fa) and the `rex-plugin-checklist` skill.

## What exists

`integrations/rex/abacus.lua` is a copy-and-`dofile` plugin with four actions (`abacus_cockpit`, `abacus_layout`, `abacus_monitor`, `abacus_jump`). It works, but it is not installable with Amber, takes no options (you edit a variable in the file) and cannot list tasks.

## What Rex and Amber plugins can do (verified in the docs)

- Register actions with `rex.action{ name, title, description, args, run }`. They appear in the command palette and `rex do`. `rex.bind` binds keys.
- Inside an action: `rex.exec(argv, opts)` (argv array, no shell, `timeout`), `rex.json.decode`, `rex.ui.pick` and `rex.ui.input` (palette prompts), `rex.session.new_window` and `focus_block`. `io.popen` and `os.execute` raise.
- Amber loads a public GitHub `owner/repo`: the module tree is `rex/lua/` if it exists, else `lua/`. The entry module returns `setup(opts, ctx)`, called on every config load, reload and `rex config check`: no network, no writes there. `ctx.dir`, `ctx.module_dir` and `ctx.data_dir` give paths. Users pin with `version = "^x.y.z"` against `vX.Y.Z` tags. Amber's CLI needs Rex API revision 18 or later. Amber is a third-party alpha tool (rawnly/amber).

What it cannot do: **there is no status-line or widget API.** Nothing in the Lua reference draws persistent UI. The only status surface is the program status escape sequence (OSC 7501), which `abacus tui` and `abacus monitor` already emit (README, Rex section). So the "N ready, M need attention" widget is cut. The count goes into the title of the ready-queue picker instead.

## First version

Two additions on top of the existing four actions:

1. `abacus_ready` ("Abacus: Ready Tasks..."): runs `abacus tasks list --preset ready --limit N --json` (plus `--tracker DIR` when configured) with `rex.exec` and an argv array, shows the rows in `rex.ui.pick` (title: "N ready of M tasks"; row: id, title, priority, assignee), and opens the chosen task's tracker tab in a new window (`abacus tui --tab tasks`) labelled `Abacus · <id>`. The TUI cannot be opened on one task today, so the window opens the Tasks tab; no new CLI flag is added.
2. `abacus_status` ("Abacus: Status"): runs `abacus status --json`, shows each module's one-line summary in `rex.ui.pick` (read only; picking a row does nothing).

Both read only. If `abacus` cannot be run, the action fails with: `abacus is not installed or not on the Rex host's PATH. Install it with: brew install andrew-bierman/tap/abacus (see https://github.com/andrew-bierman/abacus). Or set opts.abacus to its full path.` Nothing is installed automatically.

No protocol change: the plugin uses `abacus ... --json` only, not `abacus serve`.

## Optional by construction

- Nothing in the binary, the Mac app, the Homebrew formula or the cask changes. The plugin is a directory of Lua files that no abacus build reads.
- It is off unless the user lists it in their Rex `init.lua` and runs `amber install`.
- `setup` registers actions only. It does not execute `abacus`, touch the network or write a file. The plugin writes nothing at all, so `docs/where-abacus-writes.md` gets one line saying so.

## Config (all optional)

```lua
amber.setup({
  plugins = {
    { "andrew-bierman/abacus", opts = {
        abacus = "abacus",   -- command or full path
        tracker = nil,       -- --tracker DIR for the ready queue; default: all workspaces
        limit = 50,          -- most rows in the ready picker (1 to 200)
        timeout = 20,        -- seconds before abacus is stopped (1 to 25; a Rex action has 30)
    } },
  },
})
```

Bad values are rejected in `setup` with a plain message (the plugin shows as `error` in `amber ls`; the rest of the config still loads).

## Where it lives

In this repository, under `rex/lua/abacus/`. Amber loads `rex/lua/` when it exists and defaults `main` to the repo name, so `{ "andrew-bierman/abacus" }` needs no `main` and no `subdir`. No new repository is needed. The cost is that Amber clones the whole abacus repo (a shallow clone is small enough) and that the module name `abacus` is generic; Amber rejects a second plugin with the same `main`. The old `integrations/rex/abacus.lua` stays for people without Amber; it is not changed.

## Versioning

The plugin has no version of its own. It ships with abacus: tag `vX.Y.Z` is the plugin version, so `version = "^0.23.0"` pins it. The module reports no version string, so nothing can drift from the tag. The plugin needs an abacus that has `tasks list --preset ready --json` and `status --json` (both in 0.22).

## Security

- Every command is an argv array to `rex.exec`; no shell reads any string. Values from JSON (ids, titles) are only displayed, and an id is checked against `^[%w][%w._-]*$` before it goes into a window label.
- No network, no installs, no writes. A timeout bounds each call. Output is parsed with `rex.json.decode` and every field is type-checked.
- Plugins run with the Rex server's privileges (Amber does not sandbox). That is stated in the README.

## Tests

- `rex/lua/abacus/test.lua`: pure Lua 5.1 with a stubbed `rex`, run headless by `luajit`/`lua5.1`. Cases: option defaults and validation, repeated `setup` registers the same actions without error or exec, argv construction (including `--tracker` and no shell), parsing fixtures captured from `abacus tasks list --demo --json` and `abacus status --demo --json`, missing-abacus message, hostile ids rejected.
- A Go test (`internal/rex`) runs that file when `luajit` or `lua5.1` is on PATH and skips otherwise; CI installs luajit so it runs there. It also checks the module tree layout Amber needs.
- By hand, on the Mac mini only (never the MacBook UI): `rex config check` on a temporary config with `path = "/abs/path"`.

## Docs touchpoints

README Rex section (Amber snippet, options, actions, minimum Rex and API revision), `docs/where-abacus-writes.md` (one line), CHANGELOG Unreleased. No change to `docs/serve-protocol.md`.

## Effort

Verified while building: a Rex action has 30 seconds, and `abacus status` took 17 seconds on a loaded machine with many workspaces, hence the 25 second ceiling. Phase 2 is small: about 200 lines of Lua, a fixture, a test file, a Go wrapper, docs. Open questions for the owner: none block this. Optional later: if abacus gains a way to open the TUI on one task (`abacus tui --task ID`), `abacus_ready` can use it.
