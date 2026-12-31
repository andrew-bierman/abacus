# Settings

Abacus keeps its settings in a small JSON file. You can change them with commands, by editing the file, or (for scripts and agents) with machine-readable output.

Run `abacus config` with no arguments to see where the files are, what is set, and what to run next.

## Commands

| Command | What it does |
|---|---|
| `abacus config` | Where the files are, what is set, and the next useful commands. |
| `abacus config list [--json]` | Every setting with its value in force and the level it came from (`env`, `project`, `global` or `default`). |
| `abacus config get KEY` | One value. |
| `abacus config set KEY VALUE` | Change one setting in the global file; `--project` writes this project's file. The value is checked first. |
| `abacus config unset KEY` | Remove a setting so it goes back to its default (`--project` for the project file). |
| `abacus config edit` | Open the file in `$VISUAL` or `$EDITOR`, then check what you saved. Needs a terminal. |
| `abacus config path` | The global file's path (`--project` for the project file). |
| `abacus config schema` | A JSON Schema of the file: every key with its type, default, description and the levels that may set it. |
| `abacus config example` | A commented example file you can save and edit. |
| `abacus config validate [--json] [PATH]` | Validate declarative `config.toml` (`version = 1`), sources, hosts, and probes. |

`list`, `show` and `get` take `--global` or `--project` to read one file only. `list --json` is described by `abacus schema config-list`.

## Files and levels

- The global file is `config.json` in abacus's config folder (`abacus config path`).
- A project file is `.abacus/config.json` beside the project's tracker. It is read when you run abacus inside the project, and may set only the keys marked "project" below. A project file comes with a repository you may have just cloned, so anything else in it (and anything invalid) is ignored with a note, never applied.

For each setting the first of these wins: a command-line flag, the environment variable, the project file, the global file, the default.

## File format

The file is a flat JSON object. Lines that start with `//` are read as comments, so `abacus config example > "$(abacus config path)"` gives you a documented starting point. A key that is not a setting, or a value of the wrong type or that `config set` would refuse, is reported and ignored: `abacus config`, `abacus config list` and `abacus doctor` show it. `config set` and `config unset` rewrite the file and drop comment lines (they say so); `config edit` does not.

## Settings

<!-- settings-table:begin (generated: go test ./internal/core -run TestConfigDoc -update-config-doc) -->
| Key | Value | Default | Levels | Environment | What it does |
|---|---|---|---|---|---|
| `actor` | name | none | global, project | - | Your name: the actor your leases and board posts are held under. 1-64 characters: letters, digits, . _ @ -. |
| `tracker_dir` | absolute path | none | global, project | `ABACUS_BD_DIR` | The folder whose tracker Tasks reads when the working folder is not in one. |
| `lambe_config` | absolute path | none | global, project | `ABACUS_LAMBE_CONFIG` | The Queues config file to read. |
| `board_url` | URL | none | global | `ABACUS_BOARD_URL` | The team board to read and post to. A URL with credentials in it is refused. Global only, so a cloned repository cannot point the board (and its credentials) at a URL it chooses. |
| `bd_path` | absolute path | none | global | `ABACUS_BD_BIN` | Use your own copy of bd instead of the add-on one. abacus keeps working with another version and says so when it is one it was not tested with. Global only, so a cloned repository cannot choose a program for you. |
| `beads_lease_path` | absolute path | none | global | `ABACUS_BEADSLEASE_BIN` | Use your own copy of beads-lease instead of the add-on one. abacus keeps working with another version and says so when it is one it was not tested with. Global only, so a cloned repository cannot choose a program for you. |
| `lambe_path` | absolute path | none | global | `ABACUS_LAMBE_BIN` | Use your own copy of lambe instead of the add-on one. abacus keeps working with another version and says so when it is one it was not tested with. Global only, so a cloned repository cannot choose a program for you. |
| `board_path` | absolute path | none | global | `ABACUS_BOARD_BIN` | Use your own copy of board instead of the add-on one. abacus keeps working with another version and says so when it is one it was not tested with. Global only, so a cloned repository cannot choose a program for you. |
| `abtop_path` | absolute path | none | global | `ABACUS_ABTOP_BIN` | Use your own copy of abtop instead of the add-on one. abacus keeps working with another version and says so when it is one it was not tested with. Global only, so a cloned repository cannot choose a program for you. |
| `rex_path` | absolute path | none | global | `ABACUS_REX_BIN` | Use your own copy of rex instead of the add-on one. abacus keeps working with another version and says so when it is one it was not tested with. Global only, so a cloned repository cannot choose a program for you. |
| `search_history` | on or off | `on` | global | - | off keeps no search history (queries are stored in plain text on this machine). |
| `update_check` | on or off | `on` | global | `ABACUS_UPDATE_CHECK` | off turns off the one-line "update available" hint in the terminal cockpit (ABACUS_UPDATE_CHECK=0 does the same). The hint reads the latest release number from github.com at most once a day, and never in demo mode, in CI or without a terminal. Global only. |
| `home` | absolute path | `~/.abacus` | global | `ABACUS_HOME` | The one folder abacus keeps its own files in (state, audit log, tools). The settings file stays where it is. Existing files are not moved: `abacus where` lists any left behind. Default `~/.abacus`, or the folders an earlier version made. Global only. |
| `ui.hidden_tabs` | list of tab names | none | global, project | - | Tabs to leave out of the cockpit and the Mac app sidebar; hidden tabs are not read. At least one tab always stays. A project value replaces the global one. |
| `ui.hidden_views` | list of view names | none | global, project | - | Tasks views and panels to leave out (the List view always stays): kanban, graph, insights, history (the H panel) and search (ctrl+k). |
| `ui.hide_footer_hints` | true or false | `false` | global, project | - | Leave out the key hints on the bottom line while browsing (they still show while a form, confirm screen or prompt is open; ? still opens help). |
| `ui.hide_doctor_details` | true or false | `false` | global, project | - | Show the health indicator in its shortest form. A problem is never hidden: attention and blocked still show a mark and a count. |
| `ui.columns.tasks` | list of column names | none | global, project | - | Optional columns to leave out of the Tasks list (id, title, status and priority always stay). |
| `agent_command` | list of words | none | global | - | What "work on this" runs in a new terminal: the program and its arguments, with {task_id} and {title} filled in. Global only, so a cloned repository cannot run a command for you. |
| `factory_adapter` | list of words | none | global | `ABACUS_FACTORY_ADAPTER` | One factory/supervisor adapter as an argv (factory.v1): version, doctor, lanes, attention, runs and act. Global only, so a cloned repository cannot run a program for you. |
| `roots` | list of absolute paths | none | global | `ABACUS_ROOTS` | The folders the all-workspaces view scans for trackers (at most 16). Global only, so a cloned repository cannot widen what is read. |
| `exclude` | list of absolute paths or folder names | none | global | - | Trackers to leave out of the all-workspaces view: an absolute path or glob (that folder and everything under it) or a folder name glob. Nothing is deleted or changed. Global only. |
| `include` | list of absolute paths or folder names | none | global | - | Trackers to list although the scan skips them (folders starting with _ or ., *.bak) or exclude matches. Global only. |
<!-- settings-table:end -->

### Leaving trackers out of the all-workspaces view

The scan skips `node_modules`, `vendor`, `target`, `dist`, `build`, `Pods`, hidden folders, folders starting with `_` (scratch by convention) and `*.bak` / `*.backup`. `exclude` hides more and `include` brings one back (an `include` entry wins over `exclude`; an absolute folder in `include` is listed even if the scan skips it). An entry is an absolute path or glob (that folder and everything under it) or a bare folder-name glob such as `old-*`. Both are global only. Change one entry with `abacus config add exclude PATH` and `abacus config remove exclude PATH`; nothing in the tracker or on disk is changed. `abacus workspaces --unreadable` lists what could not be read, with the reason and one command to try.

### The `ui` object

The `ui.*` settings are stored as one `ui` object in the file and dotted on the command line (`ui.columns.tasks` is `{"ui": {"columns": {"tasks": [...]}}}`). Lists are comma-separated text (`abacus config set ui.hidden_tabs leases,queues`); booleans are `true` or `false`. They are allowed in the global and the project file, per key the project wins. `abacus config unset ui` (or `config set ui ""`) resets every `ui.*` setting in a file at once: show everything. A project file can put `false` or an empty list `[]` over a global value to show everything again in that project. See [Leaving things out](tui.md#leaving-things-out).

## For scripts and agents

- `abacus config list --json` is stable and typed: text settings are strings, list settings are arrays, and `source` says where each value came from.
- `abacus config schema` is the machine-readable description; `abacus config set` exits 2 on a bad key or value and writes nothing.
- `abacus config edit` refuses without a terminal; use `set` and `unset`.

## Declarative `config.toml` (`version = 1`)

For vanilla multi-host setups, Abacus also supports a declarative TOML file at `~/.config/abacus/config.toml` (override with `--config PATH` or `ABACUS_CONFIG`):

- `abacus init [--out PATH] [--mode local|hub|client] [--listen ADDR] [--tailscale] [--probe-peers] [--reachable-only] [--include-mobile] [--join URL] [--host NAME] [--token-env VAR] [--merge] [--yes] [--dry-run] [--force] [--json] [--demo]`: detects installed companion tools (`git`, `gh`, `ccswap`, `cswap`, `ccusage`, `codexbar`, `rex`, `lambe`, `pigeon`, `tk`), joins or probes Tailscale `abacus up` peers, and writes or merges a `version = 1` `config.toml`.
- `abacus config validate [--json] [PATH]`: validates `version = 1`, task sources (`localtasks`, `github`, `beads`), `[[hub.hosts]]` peers, and `[[probes]]` entries.
- `[[hub.hosts]]`: lists Tailscale/LAN `abacus up` peers (with optional `bearer_token_env`) for concurrent `/quota`, `/tasks`, and `/cards` fan-out in the `Factory` and `Cards` tabs.
- `[[probes]]`: configures built-in presets (`ccswap`, `cswap`, `ccusage`, `codexbar`) or custom commands with `gojq` `map` expressions and `ttl`. See [Host Telemetry Probes](rex-probes.md).
