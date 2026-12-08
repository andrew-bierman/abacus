---
name: abacus
description: Use abacus to see and change what a team of coding agents is doing - tasks, leases, queues, the message board and running agents - and to reach the tools behind it (bd, beads-lease, lambe, board) without knowing where they are installed.
---

# abacus

abacus is one command-line front end for an agent fleet: Tasks (Beads trackers, one per project), Leases, Queues, Board and the running agents. It carries its own copies of the tools behind them.

## Look first

Read with `--json`; it is stable and safe:

- `abacus status --json` - everything at a glance, and what needs attention
- `abacus tasks list --json` - tasks (inside a project: that project; elsewhere: every project found; `--project NAME` narrows)
- `abacus leases --json`, `abacus queues --json`, `abacus agents --json`

## Change things with abacus's own commands

Prefer these: they show a plan and ask first. Add `--dry-run` to preview, `--yes` to apply without a prompt.

- `abacus tasks create|update|close|reopen|comment ...`
- `abacus board post|reply ...`

Run `abacus tasks --help` and `abacus help COMMAND` for the flags.

## Everything else: the tool itself

For anything abacus does not wrap, run the tool through abacus. It passes your arguments, input, output and exit code straight through, and sets the project, actor and config for you:

- `abacus tool list` - the tools and what each is for
- `abacus tool bd --help` - then `abacus tool bd ready --project NAME` and so on
- `abacus tool NAME --help` is always the up-to-date reference; do not guess flags.

`abacus tool` asks for no confirmation and has no `--dry-run`. Outside a project with several projects present, say which one: `--project NAME` (before the tool's own arguments) or `--tracker DIR`.
