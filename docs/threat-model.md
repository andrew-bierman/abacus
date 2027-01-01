# Threat model

What Abacus protects, from whom, and what it does not try to protect. The pieces are described in
[built-in tools](built-in-tools.md), [tool contract](tool-contract.md) and [serve protocol](serve-protocol.md);
this page puts them side by side. To report a problem, see [SECURITY.md](../SECURITY.md).

## What is worth protecting

- Your task data and the changes made to it: a task must not be created, changed or closed without your confirmation.
- The audit log of those changes.
- Your credentials (tracker, Board token): Abacus does not store them, scrubs the environment child tools run
  with, and never logs task text, tokens or argv values. The probe commands and scripts that `abacus up` and
  `abacus probe test` run are your own programs and keep your environment, except the variables `config.toml` names
  as Abacus's own bearer tokens and the loader variables (see below).
- The built-in tool cache: the programs Abacus starts on your behalf.

## Trust boundaries

| Boundary | What crosses it | Control |
| --- | --- | --- |
| Abacus to a tool (`bd`, `lambe`, `beads-lease`, Board CLI, `abtop`, `rex`) | argv, scrubbed environment, JSON back | Exact argv allowlists per tool; reads and writes are separate; a deadline on each call; output is parsed, never executed |
| Write path (CLI, TUI, serve, Mac app) | A plan, a confirmation, an apply | Plan, confirm, single-use apply, audit written before and after (fail closed); a timeout is reported as "result unknown", never as not applied; `--demo` can never write |
| Add-on tool cache | Executables downloaded on demand (`abacus addon install`) | Private per-user folder; permissions and a size and modification time check at every start; sha256 pins in `internal/core/pins.go` checked before install |
| `abacus serve --stdio` | JSON lines with a parent process | No network port, no socket; refuses a terminal, a file or `/dev/null` as stdin; drops `DYLD_*`, `LD_*`, `BASH_ENV`, `ENV`; the same gate as every other front end; stderr never carries requests |
| `abacus up` (the only command that opens a port) | Plain HTTP from whoever can reach the listen address; JSON back | See "The `abacus up` host server" below. `GET` and `HEAD` only, and no request can change a task; loopback by default; an optional bearer token |
| Probe answers from a configured host, probe URL, command or script | JSON in the `abacus.*.v1` shapes | At most 1 MiB, decoded into fixed types and validated; a peer cannot have an answer polled over HTTP kept for more than an hour |
| All-workspaces cache (`state/workspace-cache/`) | A copy of each tracker's last read, used only when the tracker's change fingerprint is unchanged | Private folder (0700) and files (0600), written atomically; a file that is damaged, of another schema or for another directory or fingerprint is ignored; no more than 8 MiB each; `ABACUS_SNAPSHOT_CACHE=0` turns it off. Another process of yours that can edit it can already edit the trackers it copies |
| Local session and process data (Agents) | Session files and process lists of coding agents | Read only, bounded reads (the last 512 KiB), never written, nothing sent anywhere |
| Rex (optional) | Rex commands over local or named hosts | See "Network egress" below |
| Release | Archives, `SHA256SUMS`, SBOM | Build provenance attestation, signed and notarized macOS archives, reproducible archives (`docs/reproducible-builds.md`), checksum verified by the installer and `abacus update`, which also verifies the attestation against this repository's release workflow at the release tag |

## The `abacus up` host server

`abacus up` runs in the foreground until you stop it and lets other machines read this one.

- **Address.** `--listen`, else `listen` under `[hub]` in `config.toml`, else `127.0.0.1:8443`. `abacus init --mode hub`
  (the mode `abacus init --tailscale` uses when you name none) writes `0.0.0.0:8443`, which is every network interface,
  unless you pass `--listen`. The server speaks HTTP without TLS, so the token and the answers are readable on the way
  unless the network encrypts them (Tailscale does).
- **Token.** Optional. `--token-env`, or `token_env` under `[hub]`, names the environment variable that holds it. If
  no variable is named, or the named one is empty (Abacus prints a warning then), anyone who can reach the address can
  read every endpoint. The token is compared in constant time.
- **What it exposes.** Each endpoint also answers under `/v1`, except `/healthz`.

| Endpoint | Answer |
| --- | --- |
| `/healthz` | `{"ok":true}`, always without a token |
| `/quota` | Providers, accounts, plans and how much of each limit is used |
| `/spend` | Costs, budgets and token counts, with the model, project and repository names a probe reports |
| `/tasks` | Tasks from the `[[tasks.localtasks]]` sources, `--tasks-dir` and task probes, with their titles, descriptions, notes and assignees |
| `/cards` | The cards your probes produce, or one card with the host's name |

- **What it runs.** To answer a request it runs the `cmd` (or fetches the `url`) of the matching `[[probes]]` entries
  and runs the scripts in `probes.d/`. With no `config.toml` it runs the presets whose tools are on your `PATH`. A request cannot choose the
  command or its arguments. These programs run with your rights and your environment, unlike the tools in
  the first row above, so they can read the tokens in it. Three things are removed first: the variables that hold
  Abacus's own bearer tokens (`token_env` under `[hub]` or `--token-env`, every `bearer_token_env` under `[[hub.hosts]]`
  and `[[probes]]`, and `ABACUS_HOST_TOKEN`), so a probe script cannot answer as this host or call the others;
  `DYLD_*` and `LD_*`; and `BASH_ENV` and `ENV`. Everything else stays, including the token `[[tasks.github]]` names. Each run has a deadline and a 1 MiB output limit, at most four
  run at once for an endpoint, and answers are cached (60 seconds unless you set `--ttl`). Which scripts in `probes.d/`
  qualify is in [where abacus writes](where-abacus-writes.md).

## Network egress

Abacus itself opens network connections only for:

- `abacus update`: github.com for the release files, api.github.com for the attestation, and tuf-repo-cdn.sigstore.dev
  for the Sigstore trusted root; nothing is written to disk for it.
- The terminal cockpit's update hint: the latest release number from github.com, at most once a day. `update_check`
  set to `off` or `ABACUS_UPDATE_CHECK=0` turns it off.
- `[[hub.hosts]]` in `config.toml`: `GET` requests for `/quota`, `/spend`, `/tasks` and `/cards` on each host listed. The
  bearer token comes from the variable `bearer_token_env` names, else the one `token_env` under `[hub]` names. An `http://`
  address sends it in the clear.
- `[[probes]]` entries with a `url`: a `GET` request to that address, with the token `bearer_token_env` names.
- The terminal cockpit's home screen, through your signed-in `gh`: two searches for pull requests you merged today and one read for
  each approved pull request, at most every five minutes. It merges one only after `y` on a confirm screen, and only the approved commit.
- The GitHub Issues task source: api.github.com, or the server `ABACUS_GITHUB_BASE_URL` names. It is used when you name a
  repository (`--repo`, `ABACUS_GITHUB_REPO` or `[[tasks.github]]`). It is also used when no tracker, configured
  source or local task file is found and the current folder is a clone of a GitHub repository;
  `ABACUS_NO_GITHUB_AUTODETECT=1` turns that off. It sends the token from the variable `token_env` names, else from
  `ABACUS_GITHUB_TOKEN`, `GITHUB_TOKEN` or `GH_TOKEN` when one is set, and drops it when a redirect leads to another origin.
- Queues' state API: on this machine, and on the peers in `lambe-peers.json` when you made that file. Only loopback and
  Tailscale addresses are accepted.
- The Board CLI when a Board is configured, and the tools you point Abacus at (a tracker).

The programs `abacus up` runs can open connections of their own. Reading local data never needs the network.

Rex is the one place where run data could name a machine, so:

- Abacus contacts only this machine and the hosts listed in `ABACUS_REX_HOSTS` (at most 16, each validated; an
  invalid entry is dropped, never widened).
- The entry `@rex` additionally allows the host labels Rex itself keeps; without it that command never runs.
- A run on any other machine gets a copy-only plan: the command to run yourself.

The exact rules are in the "Network egress" paragraph of the Rex section of the tool contract.

## Who the attacker may be

- **Another user on the same machine**, or a process of another user: the cache is a private folder of yours, and
  a swapped cache folder is detected.
- **Data written by a program you run** (a task title, a run's host name, a session file): treated as data,
  validated before it reaches an argv, a path or a host name.
- **A malicious or buggy client of `serve`**: it can only do what you could confirm; it cannot skip the gate.
- **A tampered download**: caught by the checksum, the attestation and the pins.

## Explicitly out of scope

- An attacker who already is you, or has write access to your account, home directory or tracker. Such an
  attacker can change Abacus itself. Two consequences are accepted: a file changed in place without changing
  its size and modification time is not noticed at start, and a tool is started by path (a same-user race).
- Setting `ABACUS_BD_BIN`, `ABACUS_LAMBE_BIN`, `ABACUS_BEADSLEASE_BIN` or `ABACUS_BOARD_BIN`: that file runs
  **without** the cache checks, with your rights.
- Vulnerabilities inside the bundled tools themselves (report to their projects); Abacus only pins and
  verifies them.
- Denial of service by a tracker that is huge or slow beyond the documented bounds.
