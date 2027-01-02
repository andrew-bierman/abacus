# Where abacus writes

abacus finds the project trackers you already have and shows them together. It does not create
one. `abacus where` prints everything below for your machine (`--json` for agents) and writes
nothing itself.

## The app home

Everything abacus owns lives in one folder, never asked for:

| How it is chosen | Folder |
|---|---|
| `ABACUS_HOME` (absolute path) | that folder |
| the global `home` setting | that folder (the settings file itself stays where it started: it is how the move is found) |
| folders an earlier version already made | the XDG folders (`~/.config/abacus`, `~/.local/state/abacus`, `~/.local/share/abacus`, or whatever `XDG_*_HOME` names), kept as they are |
| otherwise | `~/.abacus` |

Why `~/.abacus` on every OS: one visible place that the terminal and the Mac app share. The macOS
Application Support folder is hidden from users and means nothing on Linux. Nothing is moved when
you upgrade, so no data is orphaned. If you set `home` while an older layout exists, the old
folders are left as they are, are not read, and are listed by `abacus where` as not used any more.

Inside the home: `config.json`, `saved-filters.json`, `lambe.yaml`, `state/` (`audit.jsonl`,
`recent-trackers.json`, `home-dismissed.json`, `tasks-tree.json`, `search-history.json`, `workspace-cache/`) and `tools/` (the built-in tools,
unpacked from the program the first time one is needed).

## Hosts and probes: `config.toml` and `probes.d/`

These two live in `$XDG_CONFIG_HOME/abacus` or, when that is not set, `~/.config/abacus`, wherever the app home is.

- `config.toml` (or the file `--config` or `ABACUS_CONFIG` names) declares task sources, hosts and probes. Only
  `abacus init` writes it. Abacus reads it at start, and `abacus up`, `probe`, `doctor` and `config validate` read it
  too. It names the environment variables that hold tokens, never the tokens. See [config](config.md).
- `probes.d/` holds probe scripts of your own. Abacus never writes there. `abacus up` runs the scripts to answer
  requests, with your rights and your environment (without the variables that hold Abacus's own bearer tokens); `abacus doctor` only lists them. A file counts only when it is a
  regular file (not a symlink), its owner can execute it, its group and others cannot write to it, and its name does
  not start with a dot.

## Your repositories

- Read: every tracker found under `roots` (default: `~/Code` and the other usual project folders),
  scanned read only and shown together; the working directory, `--tracker` or `tracker_dir` narrow
  that to one tracker. abacus never asks you to pick one and never creates one. Folders starting with `_`
  or `.`, `*.bak` and the `exclude` setting are left out (see [config](config.md)).
- Written: only when you confirm a task change, by the tracker tool, in that project's own tracker.
  In the all-workspaces view a change always goes to the project that owns the task
  (`workspace:id`).
- Per-project settings: `.abacus/config.json` beside a tracker, written only by
  `config set --project`.
- The tracker tool keeps its own lock and temporary files inside that tracker's `.beads` folder
  while it reads, and `~/.dolt/config_global.json` (the database engine's own file).

## The all-workspaces cache

Reading every workspace costs about a second of the tracker tool for each one, so abacus keeps what it
last read from each workspace in `state/workspace-cache/`, one `.snap` file per workspace (mode 0600, folder
0700; a compact binary form with checksums, not meant for other programs), and reads a workspace again only when its tracker has changed. The files hold the task text the
tracker already holds, so they are as private as the tracker. They are rewritten atomically, kept across builds of abacus (they are keyed by the tracker's change fingerprint and a schema number that
changes only when the file's shape does; a file of another schema is ignored and rewritten), and removed for workspaces that no longer exist after a complete
read. Deleting the folder is always safe (the next read is slower); `ABACUS_SNAPSHOT_CACHE=0` turns it
off. Demo mode never writes it. See [scale](scale.md).

## Queues and Leases are found per project too

`abacus workspaces` and `where` list, next to each project's tracker, the project-level files of the
other tools when the project has them: `.lambe/config.yaml` (Queues) and `.beads-lease/config.json`
(Leases). They are only read, never created or written by abacus. Leases themselves live on a shared
hub, not in a project, and a lease row names no project, so they are not split per project.

Queues daemons are matched to projects with what `lambe global --json` reports for each daemon: its
`project_dir` (the folder of the project config it loaded), or, when that is absent, its `config_path`
compared with the project's `.lambe/config.yaml`. `abacus workspaces` then lists the daemons under each project
(`queues`). A daemon that loaded a user-level config has no `project_dir` and belongs to no project; nothing
is guessed from tracker paths. With a Queues tool that lacks the command or the fields, nothing is matched and
the output is as before. This is read only: abacus runs `lambe global --json` and never starts or changes a daemon.

## Where a change goes

A task change is made in one project's own tracker, never in a shared "global" one. Name the project
with `--project NAME` or write the id as `NAME:id` (as the all-workspaces view prints it); both must
agree. `tasks create` with no tracker in reach asks which project (default: the one used most
recently), or refuses with the list when it cannot ask (`--yes`, `--json`, `--dry-run`).

## What a read leaves behind

`doctor`, `status`, `tasks list`, `where` and `setup --dry-run` write nothing to your home directory;
`workspaces`, `tasks ... --all` and `status --all` write only the cache above, inside abacus's own folder. abacus turns off the tracker tool's usage metrics for every tool it starts
(`BD_DISABLE_METRICS=1`, `DO_NOT_TRACK=1`; your own shell is unchanged), which is what used to
create `~/.beads` and `~/.config/bd`, and it does not start the tracker tool at all when no tracker
is selected. The built-in tools unpack into `tools/` on first use, not on `doctor` or `where`.

## Choosing your projects in the Mac app

The Welcome screen reads directory listings in the usual project folders (`~/Code`, `~/Developer`, `~/dev`,
`~/Projects`, `~/src`, `~/repos`, `~/work`, `~/GitHub`, `~/git`) and the trackers it finds, writing nothing. The only
things it can save are the `roots` or `tracker_dir` setting in `config.json` in the app home, after you confirm a
review that says so in one sentence. No project file is changed and no tracker is created.

## A fleet workspace tracker

Earlier versions offered to create a tracker of their own. That is no longer offered. One that
already exists keeps working and is listed by `abacus where`. `ABACUS_NEW_WORKSPACE=1` offers it
again, for tasks that belong to no repository.

## PATH

A program started from Finder, the Dock, launchd or cron gets a minimal `PATH`
(`/usr/bin:/bin:/usr/sbin:/sbin`) and no shell profile, so it cannot find the tools you installed (agent runners such
as opencode or claude, Rex, Homebrew tools, bun and node shims). The Mac app starts its engine that way. When `PATH`
has none of `/opt/homebrew/bin`, `/usr/local/bin` and `~/.local/bin`, abacus asks your login shell once at startup
(`$SHELL -l -i -c`, three seconds at most, whatever your profile prints is ignored), merges the answer with the usual
install folders that exist (`/opt/homebrew/bin`, `/usr/local/bin`, `~/.local/bin`, `~/.bun/bin`, `~/.cargo/bin`,
`~/go/bin`), drops relative and repeated entries, and uses that `PATH` for itself and every tool it runs. It writes
nothing: no file, no shell profile, and your own `PATH` is not changed. If the shell does not answer, only the install
folders are added. Doctor then shows `PATH: using your login shell's PATH` under Settings. `ABACUS_LOGIN_PATH=0` turns
this off and `ABACUS_LOGIN_PATH=1` applies it even when `PATH` looks complete.

## Never

Your repositories beyond the confirmed task changes above, shell startup files, your own `PATH`, anything
outside these paths. abacus starts no background process, and it opens no network port unless you run `abacus up`.
That command serves this machine's probe readings and tasks over HTTP, on `127.0.0.1:8443` unless you choose another
address, until you stop it. The [threat model](threat-model.md) says what it exposes.

## The optional Rex plugin

The Rex plugin (`rex/lua/abacus`, installed with Amber) writes nothing: it runs `abacus ... --json` to read and opens or focuses Rex windows. Amber keeps the plugin's checkout under its own folder, outside abacus's.
