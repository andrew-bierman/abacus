# Threat model

What Abacus protects, from whom, and what it does not try to protect. The pieces are described in
[built-in tools](built-in-tools.md), [tool contract](tool-contract.md) and [serve protocol](serve-protocol.md);
this page puts them side by side. To report a problem, see [SECURITY.md](../SECURITY.md).

## What is worth protecting

- Your task data and the changes made to it: a task must not be created, changed or closed without your confirmation.
- The audit log of those changes.
- Your credentials (tracker, Board token): Abacus does not store them, scrubs the environment child tools run
  with, and never logs task text, tokens or argv values.
- The built-in tool cache: the programs Abacus starts on your behalf.

## Trust boundaries

| Boundary | What crosses it | Control |
| --- | --- | --- |
| Abacus to a tool (`bd`, `lambe`, `beads-lease`, Board CLI, `abtop`, `rex`) | argv, scrubbed environment, JSON back | Exact argv allowlists per tool; reads and writes are separate; a deadline on each call; output is parsed, never executed |
| Write path (CLI, TUI, serve, Mac app) | A plan, a confirmation, an apply | Plan, confirm, single-use apply, audit written before and after (fail closed); a timeout is reported as "result unknown", never as not applied; `--demo` can never write |
| Built-in tool cache | Executables extracted from the binary | Private per-user folder; permissions and a size and modification time check at every start; sha256 pins in `bundled-tools.json` checked at build time |
| `abacus serve --stdio` | JSON lines with a parent process | No network port, no socket; refuses a terminal, a file or `/dev/null` as stdin; drops `DYLD_*`, `LD_*`, `BASH_ENV`, `ENV`; the same gate as every other front end; stderr never carries requests |
| All-workspaces cache (`state/workspace-cache/`) | A copy of each tracker's last read, used only when the tracker's change fingerprint is unchanged | Private folder (0700) and files (0600), written atomically; a file that is damaged, from another build or for another directory or fingerprint is ignored; no more than 8 MiB each; `ABACUS_SNAPSHOT_CACHE=0` turns it off. Another process of yours that can edit it can already edit the trackers it copies |
| Local session and process data (Agents) | Session files and process lists of coding agents | Read only, bounded reads (the last 512 KiB), never written, nothing sent anywhere |
| Rex (optional) | Rex commands over local or named hosts | See "Network egress" below |
| Release | Archives, `SHA256SUMS`, SBOM | Build provenance attestation, signed and notarized macOS archives, reproducible archives (`docs/reproducible-builds.md`), checksum verified by the installer and `abacus update`, which also verifies the attestation against this repository's release workflow at the release tag |

## Network egress

Abacus itself opens network connections only for: `abacus update` (github.com for the release files, api.github.com for the attestation, and tuf-repo-cdn.sigstore.dev for the Sigstore trusted root; nothing is written to disk for it), the Board CLI when a Board is
configured, and the tools you point it at (a tracker). Reading local data never needs the network. Rex is the
one place where run data could name a machine, so:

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
