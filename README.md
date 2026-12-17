<div align="center">

<img src="docs/images/abacus-logo.png" alt="Abacus app icon: a rainbow abacus mascot" width="140">

# Abacus

**See every agent, every task, every repo. One window.** 🧮

[![CI](https://github.com/andrew-bierman/abacus/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/andrew-bierman/abacus/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/andrew-bierman/abacus)](https://github.com/andrew-bierman/abacus/releases/latest)
[![License: GPL-3.0-or-later](https://img.shields.io/badge/license-GPL--3.0--or--later-blue.svg)](LICENSE)

</div>

Abacus is a terminal and Mac cockpit for coding agents and the work they share. It shows which [Beads](https://github.com/gastownhall/beads) tasks are ready, where work is blocked, and which agents are on it, then follows leases, queues and Board conversations from the same window.

[Install](#-install) · [Connect a workspace](#-connect-a-workspace) · [Read the docs](docs/README.md) · [Roadmap](docs/ROADMAP.md) · [See what changed](CHANGELOG.md)

## ✨ Why Abacus

- **One window, every repo.** Global mode finds the Beads trackers across your projects and brings them together. It creates nothing in your repos. Prefer one window per project? That works too.
- **Know who is on what.** Running agents, their rate limits, and who holds which task lease, live.
- **Terminal or Mac.** The same data in a fast TUI, a plain-text CLI with `--json`, and a native app.
- **Plays well with Rex.** Lay the cockpit out as tabs and see blocked, working or idle in the tab header.

![Abacus Tasks tab in list view: a tree of epics and child tasks with status, priority and dependency columns, and the selected epic's detail on the right](docs/images/abacus-tasks.png)

## 👀 A quick tour

Every screen below is the built-in demo (`abacus tui --demo`): invented data, nothing from a real machine.

| | |
| --- | --- |
| ![Tasks Kanban view with Open, In progress, Blocked and Deferred columns](docs/images/abacus-kanban.png)<br>**Kanban**: tasks by status, priority or type. | ![Tasks Graph view: a task and the task it blocks, with the longest chain and a dependency cycle listed beside it](docs/images/abacus-graph.png)<br>**Graph**: what blocks what, and the longest chain. |
| ![Tasks Insights view: next picks, blockers to clear, bottlenecks and the longest chain](docs/images/abacus-insights.png)<br>**Insights**: what to pick up next and what is in the way. | ![Board tab: channels, recent threads and open tasks, with the selected thread shown in full](docs/images/abacus-board.png)<br>**Board**: the message board your agents talk on. |
| ![Leases tab: two held leases, one stale and one free, with the selected lease's holder and expiry](docs/images/abacus-leases.png)<br>**Leases**: who holds which task, and for how long. | ![Queues tab: runs by phase, the queue and the runs that need attention](docs/images/abacus-queues.png)<br>**Queues**: runs in flight and the ones that need you. |
| ![Agents tab: rate limits, six coding agents with their state and the selected agent's detail](docs/images/abacus-agents.png)<br>**Agents**: every running coding agent and its rate limits. | ![abacus monitor: host load, rate limits and a row per agent with context gauges and token sparklines](docs/images/abacus-monitor.png)<br>**Monitor**: `abacus monitor`, a full-screen live view. |
| ![Diagnostics, the health check in Settings, opened with D](docs/images/abacus-doctor.png)<br>**Diagnostics**: press `D` for the setup check (Settings > Diagnostics) (a header indicator shows it when something needs attention). | ![Output of abacus tasks list --demo: one line per task](docs/images/abacus-cli-tasks.png)<br>**CLI**: the same data as plain text or `--json`. |

![Output of abacus agents --demo: one line per agent, the rate limits and an orphaned port](docs/images/abacus-cli-agents.png)

## 📦 Install

**Terminal app** (macOS and Linux). Homebrew:

```sh
brew install andrew-bierman/tap/abacus
```

Or the installer, which verifies the release checksum and puts `abacus` in `~/.local/bin` (it prints the PATH command if your shell needs it; [read it first](scripts/install.sh) if you like):

```sh
curl -fsSL https://raw.githubusercontent.com/andrew-bierman/abacus/main/scripts/install.sh | bash
```

If Homebrew already manages abacus, the installer stops and points you to `brew upgrade abacus`; add `-s -- --force` after `bash` to install anyway. Two copies on PATH drift apart in version, so the installer (and `abacus doctor`) warns when it sees one.

Or download a platform archive from [Releases](https://github.com/andrew-bierman/abacus/releases/latest). macOS archives are signed with a Developer ID certificate and notarized by Apple. If Gatekeeper ever flags a downloaded archive, run `xattr -dr com.apple.quarantine <folder>` once, or use Homebrew or the installer, which set no quarantine flag.

**Mac app** (Apple silicon and Intel): `brew install --cask andrew-bierman/tap/abacus-app`, or download the signed `.dmg` from [Releases](https://github.com/andrew-bierman/abacus/releases/latest). See [Native app](#-native-app).

Try it on sample data:

```sh
abacus tui --demo
```

Press **Tab** to explore, **?** for shortcuts, and **q** to quit.

**Update.** `abacus update` downloads the latest release archive for your platform. Before replacing the executable, it checks the archive's SHA-256 against `SHA256SUMS` and verifies SLSA v1 build provenance for that archive from this repository's release workflow at the selected tag. If either check fails, including when provenance is missing or unavailable, the update stops and leaves the installed executable in place. For a legacy release without an attestation, such as one before v0.14.0, explicitly opt in with `abacus update --checksum-only --version vX.Y.Z`. This still requires a matching SHA-256 checksum.

`abacus update --check` only reports whether a newer release exists, and `abacus update --version vX.Y.Z` installs a specific release. Upgrade a Homebrew install with `brew upgrade abacus`. For Debian and RPM upgrades, see [Linux packages](#linux-packages). The terminal cockpit shows a one-line "Update available" hint on its footer when a newer release exists (it asks github.com for the release number at most once a day, and never in demo mode, in CI or without a terminal). Turn it off with `abacus config set update_check off` or `ABACUS_UPDATE_CHECK=0`.

**Verify a download.** The release workflow attests the four final CLI archives for Linux and macOS on amd64 and arm64, including the signed macOS archives when available. It also attests the four Linux packages, `SHA256SUMS`, the SPDX SBOM, and the Mac app disk image, Sparkle deltas, and appcast when those assets are present. Set `tag` to the release you downloaded and pass the corresponding archive or package filename to the command below.

```sh
tag=vX.Y.Z
gh attestation verify "abacus_${tag#v}_linux_amd64.tar.gz" \
  --repo andrew-bierman/abacus \
  --cert-identity "https://github.com/andrew-bierman/abacus/.github/workflows/release.yml@refs/tags/${tag}" \
  --source-ref "refs/tags/${tag}" \
  --predicate-type https://slsa.dev/provenance/v1
```

See the [GitHub CLI attestation verification manual](https://cli.github.com/manual/gh_attestation_verify).

Find `abacus_<version>_sbom.spdx.json` in the Assets list for the published version on [GitHub Releases](https://github.com/andrew-bierman/abacus/releases). The SPDX software bill of materials lists the Abacus Go modules, bundled tools with their pinned versions, licenses, and SHA-256 digests, and the dependencies collected for those tools.

### Linux packages

Download the package for your distribution and CPU from the release's Assets list. Replace `<version>` with the release version without its leading `v`.

| CPU | Debian or Ubuntu | Fedora or other RPM-based systems |
| --- | --- | --- |
| x86-64 (amd64) | `abacus_<version>_linux_amd64.deb` | `abacus_<version>_linux_x86_64.rpm` |
| ARM64 | `abacus_<version>_linux_arm64.deb` | `abacus_<version>_linux_aarch64.rpm` |

Download `SHA256SUMS` from the same release into the same directory. Set `package` to the exact filename you downloaded, then verify its checksum.

```sh
package=abacus_X.Y.Z_linux_amd64.deb
awk -v file="$package" '$2 == file { line = $0; count++ }
  END { if (count != 1) exit 1; print line }' SHA256SUMS | sha256sum --strict -c -
```

After the checksum passes, run the install command for your package format.

- Debian or Ubuntu: `sudo dpkg -i "./$package"`
- Fedora or other RPM-based systems: `sudo rpm -i "./$package"`

Run `abacus version` to confirm the installed release. Both packages install `/usr/bin/abacus`. If an earlier install takes precedence on your PATH, use `command -v abacus` to find it and `/usr/bin/abacus version` to check the packaged copy.

To upgrade, download and verify the newer package, then run `sudo dpkg -i "./$package"` or `sudo rpm -U "./$package"`. Use the package manager so it tracks the installed version.

<details>
<summary>Tasks preview as text</summary>

The Tasks tab shows data from fixture providers:

```
abacus   Board  [Tasks]  Leases  Queues  Agents                  × 3 blocked · D
────────────────────────────────────────────────────────────────────────────────
[List] Kanban  Graph  Insights                                14 tasks · 3 ready
[open] / to filter                                   12 of 14 · sort: priority ↑
╭─ ▸ Tasks · fleet ────────────────────────────────────────────────────────────╮
│   id    title                                  done st P  dep  type  age who │
│   ac-01 ▾ Fleet workspace 1/5                  ▰▱▱▱ ○  P1      epic  30d mei │
│ ▸ ac-12 ├── wire the lease heartbeat                ◐  P0 →1   bug   9d  ada │
│   ac-15 ├── lease holder column                     ○  P1 →1   feat  6d  mei │
│   ac-09 ├── queue attention digest                  ○  P2 ⊘1   feat  12d -   │
│   ac-16 └── stale lease warning                     ○  P2 ⊘1   task  5d  -   │
│   ac-20   split graph source from export            ◐  P1 ⊘1→1 task  4d  ada │
│   ac-21   export reader                             ○  P2 ⊘1→1 task  4d  -   │
│   ac-25   doctor: stale export warning              ●  P2      bug   3d  ada │
│   ac-27   board thread digest                       ●  P3      feat  2d  -   │
│   ac-30   saved filters                             ○  P3      feat  2d  -   │
│   ac-33   help overlay per view                     ◐  P3      task  1d  mei │
│   ac-36   verify tool flags against help            ◇  P3      chore 40d mei │
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│ ▾ open ▹ folded                                                              │
│ ⊘N held by N · →N holds N · ⊘↑ held by parent                                │
│ ○ open ◐ active ● blocked ■ closed ◇ deferred                                │
╰──────────────────────────────────────────────────────────────────────────────╯
? help · q quit · tab/→ next tab · : command · / filter · h/l fold · v view …
```

</details>

## 🔌 Connect a workspace

The first time, Abacus has nothing to show until it has a workspace: a folder where your tasks live. The Mac app and the terminal lead you through the same steps, from the same setup report:

1. **Projects.** Abacus finds the Beads trackers that already live in your repositories (under `~/Code` and the other usual project folders, or the folders in `roots`) and shows all of them together; there is nothing to pick and it does not create one. Run it inside a project, or pass `--tracker DIR`, to narrow to that one; `--project NAME` (or the project picker) filters the combined list. If it finds nothing, point it at the folder that holds your projects (`abacus config set roots ~/Code`). Everything abacus keeps itself (settings, audit log, tools) goes in one folder, `~/.abacus` (`ABACUS_HOME` moves it), and `abacus where` lists every path it reads or writes; see [where abacus writes](docs/where-abacus-writes.md). Nothing is written without your confirmation.
2. **Your name.** Chosen for you from your user and machine names; `abacus config set actor NAME` changes it any time. `abacus config` shows all settings and how to change them ([docs/config.md](docs/config.md)).
3. **Board and queues (optional).** `abacus config set board_url <url>` points at a team board; queues are optional and start separately.
4. **Look around first, if you like.** `abacus tui --demo` shows invented data and reads nothing of yours. In the cockpit, `ctrl+d` (or `:demo`, `:live`) switches between demo data and yours; with no tracker found, a first-run screen offers the trackers it found, the exact commands and demo data.

```sh
abacus setup        # shows the steps; add --yes to apply them (it never creates a tracker)
abacus doctor       # explains anything still missing, with the next step
abacus tui          # the cockpit (--demo to look around first)
```

Run with no arguments, `abacus` prints this same short list first.

| View | What you can see or do |
| --- | --- |
| **Tasks** | Find ready work and blockers in the list, kanban, dependency graph, and insights. |
| **Agents** | See local coding sessions, their repositories and branches, and available activity and quota data. |
| **Leases** | Check which leases are held, stale, or free. |
| **Queues** | Follow Lambe runs and spot failures that need attention. |
| **Board** | Catch up on channels and threads, then preview and confirm posts or replies. |

Diagnostics (the health check, once called Doctor) checks connections and finds setup steps. It lives in Settings, not in a tab: a health indicator at the right of the TUI's tab bar shows when something needs attention, and `D` (or `:doctor`) opens Settings > Diagnostics (in the Mac app: the Health item at the foot of the sidebar, or Help > Diagnostics, Shift-Command-D). `abacus doctor` is unchanged, and `--tab doctor` and `--section=doctor` still work. Until first-run setup is done (no tracker is connected yet) it shows "Finish setup" instead of a failure count, and the parts you have not set up yet are listed as `skip` with the next step. `abacus doctor` exits 1 only when a check really fails (a broken tool, an unreadable or invalid config file, a tool that cannot run); an unfinished setup alone exits 0.

The release bundles Beads, Lambe, beads-lease, the Vercel Board CLI, and abtop. See [built-in tools](docs/built-in-tools.md) and [agent monitoring](docs/agents.md).

### 🌍 All workspaces

Beads trackers are per project, and abacus shows all of them together by default: it scans `~/Code` (and the other usual project folders) with no setup, or the folders in `roots`. Running inside a project, or passing `--tracker DIR`, narrows to that one tracker.

```sh
abacus workspaces                     # every tracker found, with counts and whether it could be read
abacus tasks list                     # one list; ids read workspace:id
abacus tasks list --project NAME      # one project of them (or filter with workspace:NAME)
abacus config set roots ~/Code        # only to scan somewhere else; or --root DIR, or ABACUS_ROOTS
abacus status --all                   # --all is the explicit form of the default
```

The scan goes at most four folders deep, skips `node_modules`, `vendor`, build folders and hidden folders, never follows a link out of a folder you named and never reads outside them. It only reads: a task is changed in one workspace at a time, with `--tracker DIR`. A workspace that cannot be read is listed with the reason and does not stop the others. Settings also have a project level: `abacus config set --project actor ada` writes `.abacus/config.json` beside the tracker; see [the contract](docs/tool-contract.md).

### 🦖 Optional: Rex

If you use Rex, Abacus can lay out the cockpit there: `abacus rex layout` opens Board, Tasks, Leases, Queues and Agents as tabs (skipping ones already open). Inside a Rex terminal, the cockpit and `abacus monitor` also report their state to the tab header (blocked, working or idle); `ABACUS_REX_STATUS=0` turns that off. Checked against Rex 0.1.0-preview.25 and 1.0.1: a blocked tab shows the reason in place of its title with a dot, a working tab shows a three-dot mark.

The plugin in [integrations/rex](integrations/rex/abacus.lua) adds four actions to Rex's command palette and `rex do`: `abacus_cockpit`, `abacus_layout`, `abacus_monitor` and `abacus_jump item=bd-7` (focus the pane or tab labelled with an item id; two matches are refused, not guessed). It only opens windows and focuses a pane; it types into nothing, and Abacus never edits your `init.lua`. To install it, copy the file and add one line to `init.lua` yourself:

```sh
cp integrations/rex/abacus.lua ~/.config/rex/abacus.lua
```

```lua
dofile(os.getenv("HOME") .. "/.config/rex/abacus.lua")
```

Then `rex config check` and `rex config reload`. If `abacus` is not on the Rex host's PATH, set the `abacus` variable at the top of the file to its full path.

#### With Amber (optional)

The same actions, plus `abacus_ready` (pick one of your ready tasks; opens the Tasks tab) and `abacus_status` (one line per tool), install with [Amber](https://github.com/rawnly/amber), a third-party Rex plugin manager. Nothing in Abacus depends on it and the plugin is off until you add it. Add this to `~/.config/rex/init.lua` (every option is optional; this is the whole list):

```lua
amber.setup({
  plugins = {
    {
      "andrew-bierman/abacus",
      version = "^0.22.0",             -- optional: pin to an Abacus release tag
      opts = {
        abacus = "abacus",             -- command or full path, if it is not on the Rex host's PATH
        tracker = "/path/to/project",  -- --tracker DIR for the ready list; default: every workspace
        limit = 50,                    -- most rows in the ready list (1 to 200)
        timeout = 20,                  -- seconds before a call to abacus is stopped (1 to 25; a Rex action gets 30)
      },
    },
  },
})
```

```sh
rex config reload
amber install andrew-bierman/abacus
rex config check
```

The module is `rex/lua/abacus` in this repository, so no `main` is needed. The plugin runs `abacus ... --json` with an argument list (no shell), uses no network and writes nothing; if `abacus` is missing it says how to install it and never installs it. It needs Rex API revision 18 or later (Amber's own requirement; checked with Rex 1.0.1) and an Abacus with `tasks list --preset ready --json` (0.22 or later). Rex has no status-line API, so there is no widget; the tab header states above come from the cockpit itself. Plugins run with the Rex server's privileges and Amber does not sandbox them; the code is short and is in this repository.

## ⌨️ Use Abacus from the CLI

```sh
abacus tasks list --json
abacus agents --json
abacus monitor            # full-screen view of running coding agents (--once for a text frame)
abacus search release
```

Task changes and Board posts show a plan for confirmation. Add `--dry-run` to preview a write. The [tool contract](docs/tool-contract.md) describes the JSON reports (what stays stable and when releases ship: [stability policy](docs/stability-policy.md)), and the [stdio protocol](docs/serve-protocol.md) covers native clients.

### For agents

`abacus skill install` teaches Claude Code and other agents to use abacus (the skill is built in and always matches the version). Anything abacus does not wrap, an agent reaches with `abacus tool NAME ...`: it runs the tool as it is, with the right project and settings already set.

```sh
abacus tool list                          # the tools, which copy is in use, and what each is for
abacus tool bd --help                     # the tool's own help, never out of date
abacus tool bd --project myapp ready      # --project comes before the tool's own arguments
```

`abacus tool` skips abacus's confirmation and `--dry-run` (the tool itself decides what is allowed); use `tasks`, `leases`, `queues` and `board` where they exist. To use your own copy of a tool instead of the built-in one, set `bd_path` (or `lambe_path`, ...): [docs/config.md](docs/config.md). Design: [tool bridge](docs/design/2026-12-09-tool-bridge.md).

## 🍎 Native app

A native macOS app (SwiftUI, Apple silicon and Intel) lives in [apps/mac](apps/mac/README.md). It talks to `abacus serve --stdio`, and the release's disk image carries the matching abacus engine inside, so there is nothing else to install. On first launch, with no workspace yet, a welcome screen looks (read only) in the usual project folders such as `~/Code` and lists the projects it found with one button, "Show all of them", which remembers that folder after a plain-language review. If it finds none it asks for the folder that holds your projects. "Open just one project" and "Try demo data" are the other ways in. The app never creates a tracker.

```sh
brew install --cask andrew-bierman/tap/abacus-app
```

Or download `Abacus-<version>-universal.dmg` from the [latest release](https://github.com/andrew-bierman/abacus/releases/latest), open it and drag Abacus to Applications. The image is signed with a Developer ID certificate, notarized and stapled. The app checks GitHub for new versions on its own (about once a day, with no window) and shows "Update available" in the sidebar; clicking it shows what is new and installs in place. Automatic installs are off unless you turn them on in Settings. Updates are small when you are at most three releases behind (a few MB, not the whole image) and fall back to the full download otherwise. Updating the app updates the abacus engine inside it. To build from source: `make build-dev && make mac-build` (needs Xcode).

## 🤝 Contribute

Run `scripts/e2e` on Linux or macOS with Python 3.9+ and the Go toolchain in `go.mod`. It builds Abacus, checks filtered demo tasks across the CLI and stdio server, and confirms settings changes against a concurrent edit in a disposable home. No tracker or credentials are needed.

Start with the [development guide](docs/development.md) and [contribution guide](CONTRIBUTING.md). Abacus is licensed under [GPL-3.0-or-later](LICENSE).

Developer commands: `make check` (Go only, no Node needed) or, with [Bun](https://bun.sh) installed, `bun install && bun run check`,
which drives the same Makefile targets through [Turborepo](https://turborepo.com) with a local cache. Narrow it with
`npx turbo run check --filter=@abacus/mac` or `--affected`; `--force` ignores the cache. Details: [docs/development.md](docs/development.md#turborepo).

## Credits

- [abtop](https://github.com/graykode/abtop) by graykode (MIT): the live agent monitor behind the Agents
  tab's richer detail, and the model for its panels. abacus runs it as a subprocess and imports none of
  its code.
- [gopsutil](https://github.com/shirou/gopsutil) (BSD-3-Clause): the process list.
- [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) (BSD-3-Clause): reads OpenCode's session database, linked in.
- [sigstore-go](https://github.com/sigstore/sigstore-go) (Apache-2.0): verifies the build attestation in `abacus update`, linked in.
- The other Go libraries linked into the binary (Bubble Tea, Bubbles, Lip Gloss and the Charm terminal
  packages, termenv and the rest) are listed with their license texts in
  [docs/built-in-tools.md](docs/built-in-tools.md) and by `abacus licenses`.
- [agent-deck](https://github.com/asheshgoplani/agent-deck) and [agentsview](https://github.com/wesm/agentsview)
  (MIT): read as references for telling what an agent is doing from its files; no code was used.
