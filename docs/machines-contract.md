# Machines contract: `machines.v1`

Transport (run a command on a machine) separate from discovery (list
machines). One out-of-process program per transport or discovery source,
behind the same verbs. Abacus core never imports an adapter; it runs the
configured command and reads JSON. This is the lean-core split's Machines
contract (design note §3): SSH (including Tailscale SSH / MagicDNS
names) and Rex are transports; Tailscale is discovery. Both are
config-only add-ons — no Tailscale or Rex code lives in core.

## Transport

One subprocess per call, JSON on stdout, diagnostics on stderr, exit 0
even for a non-zero remote exit (the exit is in the document), 1 when the
transport itself failed, 2 for usage. The host is an argument, never
interpolated into a shell: adapters run `exec.Command` with an argv
list, validate the host, and pass it after `--`.

```sh
abacus adapter ssh exec --json <host> -- <argv...>
abacus adapter rex exec --json <host> -- <argv...>
```

Returns `{schema_version: 1, host, argv, exit, stdout, stderr,
duration_ms}`. `exit` is the remote command's status; `127` when the
transport could not run it at all (missing binary, timeout).

Host safety (never weakened): a host is a name, `user@name` or
`name:port` — dot-separated labels of letters, digits, hyphens and
underscores, an optional user that does not start with a dash, and an
optional port 1–65535. No leading dash (it would be read as another
option), no space, no bracketed address, no shell metacharacter. The
same rule `internal/core.ValidHandoffHost` enforces for `rex -S`.

- **SSH adapter** (`adapters/ssh/`): `ssh -o BatchMode=yes -o
  ConnectTimeout=10 -- <host> <argv...>`; the host may be a MagicDNS
  name (`*.ts.net`) or IP. `tailscale ssh` is an optional wrapper;
  plain `ssh` is preferred.
- **Rex adapter** (`adapters/rex/`): `rex -S <host> --autostart=false
  run --wait -- <argv...>`; `--wait` returns the child's exit status.
  Rex is a transport, not a supervisor — `internal/rex` composes only
  `rex ls --json` / `version --json` for sessions.

## Discovery

```sh
abacus adapter tailscale machines --json [--include-mobile]
```

Returns `{schema_version: 1, machines: [{name, dns_name, ips, online,
os, source}], skipped_mobile}`. The Tailscale adapter parses
`tailscale status --json` (`Self`/`Peer`, `Online`, `DNSName`,
`TailscaleIPs`, `OS`); mobile/appliance OS (iOS, Android, tvOS, watchOS)
is filtered unless `--include-mobile`. `abacus init --tailscale` uses
this adapter (out-of-process) and derives each peer's `:8443` URL from
`dns_name` (https) or the first IPv4 in `ips` (http), as before.

## Verbs

| Verb | Returns |
|---|---|
| `version --json` | `{version, api_version: 1, capabilities: {...}}` |
| `doctor -json` | `[{name, status, detail, fix?}]`, exit 1 iff any `fail` |
| `machines --json` | `{schema_version: 1, machines: [...], skipped_mobile?}` — discovery adapters only |
| `exec [--json] <host> -- <argv...>` | `{schema_version: 1, host, argv, exit, stdout, stderr, duration_ms}` — transport adapters only |

Capabilities are booleans, omitted = false, except `read_only` which
defaults to true: `exec`, `machines`, `discovery`. A transport without
discovery works; discovery without a transport only lists. A missing
verb is hidden, never an error.

## Versioning

`api_version` is an integer, bumped only on breaking change; within v1
only new optional keys, new verbs, new capability flags and new
open-set string values are added. Unknown keys and values are ignored.

## Conformance

Any third-party adapter runs:

```sh
scripts/machines-conformance.sh /path/to/adapter [extra args...]
```

It checks `version`, `doctor`, the claimed read verbs, and `exec`
round-trip (exit code, stdout/stderr, option-like host rejected).
Verbs a capability does not claim are skipped, never failed.

## Follow-up (not moved here)

`internal/rex`'s probe cards (fleet/ledger/status/worktree-ops) and
other large code stay in-process until the status-cards contract lands;
they are not part of machines.v1. `adapters/lambe/module/hosts.go` (lambe's own
`--all-hosts` transport) is a lambe-adapter concern, not core.
