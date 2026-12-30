# Host Telemetry Probes (`rex-probes`)

Abacus displays rate-limit quotas, pace projections, and AI spend across local and remote machines without bundling external CLIs or shelling out from inside a sandboxed app.

## Why a standalone host bridge (and not `lambe`)

- **`lambe` is the wrong layer.** Lambe supervises coding-agent runs and leases; coupling every user's preferred quota or billing CLI (`cswap`, `ccusage`, `codexbar`, custom corporate scripts) into Lambe bloats the supervisor and forces release lockstep whenever a third-party CLI changes flags.
- **100% App Store Connect sandbox-safe.** The native Mac app and Abacus core never spawn unsandboxed host-shell binaries or bundle third-party quota tools. They consume versioned JSON payloads over **Rex IPC / Tailscale** transport.
- **SwiftBar-style extensibility.** A standalone `rex-probes` bridge runs on each host, reads declarative local config plus executable drop-in scripts, enforces per-probe **TTL caching** so rapid dashboard refreshes never hammer upstream APIs, and publishes normalized JSON matching Abacus's open contracts.

```text
  host CLIs / scripts            host bridge (TTL cache)         sandbox-safe consumer
 ┌────────────────────┐        ┌─────────────────────────┐      ┌──────────────────────┐
 │ cswap / ccusage /  │ stdout │  rex-probes             │ Rex/ │ abacus TUI / CLI /   │
 │ codexbar / custom  ├───────►│  config + probes.d/*    ├─────►│ native Mac app       │
 └────────────────────┘  JSON  └─────────────────────────┘  TS  └──────────────────────┘
                                 emits abacus.quota.v1           decodes open schemas
                                    & abacus.spend.v1            (zero bundled CLIs)
```

## Versioned JSON Contracts

Abacus declares four open, additive JSON Schema (Draft 2020-12) contracts under `docs/schema/v1/`:

| Contract | Schema file | Purpose |
|---|---|---|
| `abacus.quota.v1` | [probe-quota.schema.json](schema/v1/probe-quota.schema.json) | Provider/account quota windows (`5h`, `7d`, `monthly`, credits), reset timestamps, and pace projections. |
| `abacus.spend.v1` | [probe-spend.schema.json](schema/v1/probe-spend.schema.json) | Provider/account/model/project spend, USD budgets, burn rates, and token breakdowns. |
| `abacus.tasks.v1` | [probe-tasks.schema.json](schema/v1/probe-tasks.schema.json) | Host task snapshots (`id`, `title`, `status`, `priority`, `assignee`, `depends_on`) surfaced in `Factory` and `Tasks`. |
| `abacus.card.v1` | [probe-card.schema.json](schema/v1/probe-card.schema.json) | Custom telemetry cards rendered natively in the `Cards` tab and Mac app. |

Contract rules:
- **Versioned envelope**: every payload carries `"schema": "abacus.quota.v1"`, `"abacus.spend.v1"`, `"abacus.tasks.v1"`, or `"abacus.card.v1"` and an RFC 3339 `"collected_at"` timestamp.
- **Open & forward-compatible**: schemas never set `additionalProperties: false`. Unknown fields are ignored safely by decoders, and `meta` objects are preserved for probe-specific data.
- **Unknown stays omitted**: if a source does not know `used_pct` or `cost_usd`, omit the field rather than sending `0`. For quota windows, Abacus derives `used_pct` automatically from `100 - remaining_pct` or `(used / limit) * 100` when omitted.
- **Bounded & sanitized**: Abacus rejects payloads larger than 1 MiB and strips terminal control characters from every display string before rendering.

## Built-in `abacus up`, Presets, `gojq` Maps, and `probes.d/`

Instead of running a separate bridge, each host can run `abacus up` directly:

```sh
abacus init               # generate version = 1 ~/.config/abacus/config.toml
abacus probe test ccswap  # run probe or preset, apply gojq map, validate abacus.*.v1
abacus up                 # serve TTL-cached /quota, /tasks, /cards + print Tailscale/LAN URL & QR code
```

- **Built-in 1-line presets**: `preset = "ccswap"` (prefers `ccswap list --json`, falls back to `cswap`), `"cswap"`, `"ccusage"`, or `"codexbar"` in `[[probes]]`.
- **Pure-Go `gojq` `map`**: any probe can reshape arbitrary CLI JSON into `abacus.*.v1` inline via `map = "..."` in `config.toml` without external `jq`.
- **SwiftBar-style `probes.d/` drop-ins**: executable scripts in `~/.config/abacus/probes.d/` are discovered automatically and served by `abacus up` (including `/tasks` and `/cards`).
- **Multi-host fan-out**: add `[[hub.hosts]]` entries in `config.toml` to poll peers concurrently over HTTP/HTTPS into `Factory` and `Cards`.

## Rex tool presets

Four opt-in presets emit `abacus.card.v1` cards for companion Rex tools. Nothing runs unless you add the corresponding `[[probes]]` block to `~/.config/abacus/config.toml`. All four only read: the three `rex` presets always pass `--autostart=false`, so a probe never starts a Rex server, and with no server running they report an error instead of a card. A missing binary or plugin is reported the same way (`command failed: ...`).

```toml
[[probes]]
preset = "rex-fleet"

[[probes]]
preset = "rex-ledger"

[[probes]]
preset = "rex-status"

[[probes]]
preset = "rex-worktree-ops"
```

- `rex-fleet`: per-host health of the Rex fleet over the last 7 days of run records (`fleet health --json`); requires a `fleet` binary (`rex-fleet`) that has the `health` subcommand. It is on rex-fleet `main` and not in v0.5.0 or earlier, where the probe fails with `unrecognized subcommand 'health'`.
- `rex-ledger`: recent recorded commands (`rex --autostart=false do ledger_list --json limit=20`); requires `rex` and the `rex-ledger` plugin.
- `rex-status`: agent-pane triage (`rex --autostart=false do rex_status_triage --json update_state=false`); requires `rex` and the `rex-status` plugin. `update_state=false` keeps the probe from resetting the plugin's away note.
- `rex-worktree-ops`: registered worktrees and their ports (`rex --autostart=false do worktree_ports --json interactive=false`); requires `rex` and the `rex-worktree-ops` plugin. `interactive=false` stops the action from opening its picker.

Each table shows at most 20 rows. The sample outputs the maps are tested against are hand-written from each tool's source, not recorded from a run (`internal/probes/testdata/README.md`).

## Declarative `rex-probes` Config Example

`rex-probes` combines a declarative config file (`~/.config/rex-probes/config.toml`) with SwiftBar-style executable scripts in `~/.config/rex-probes/probes.d/`:

```toml
# ~/.config/rex-probes/config.toml
host = "macmini-andrew"
dropin_dir = "~/.config/rex-probes/probes.d"

[transport]
# Expose cached probe snapshots to local Rex IPC and Tailscale peers.
rex_ipc = true
listen = "100.64.0.10:9418"

[[probes]]
name = "cswap"
schema = "abacus.quota.v1"
command = ["~/.config/rex-probes/probes.d/cswap-quota.sh"]
ttl_seconds = 60
timeout_seconds = 5

[[probes]]
name = "ccusage"
schema = "abacus.spend.v1"
command = ["~/.config/rex-probes/probes.d/ccusage-spend.sh"]
ttl_seconds = 120
timeout_seconds = 10

[[probes]]
name = "codexbar"
schema = "abacus.quota.v1"
command = ["~/.config/rex-probes/probes.d/codexbar-quota.sh"]
ttl_seconds = 60
timeout_seconds = 5
```

Drop-in scripts may also encode their cache TTL in the filename SwiftBar-style (for example `probes.d/custom-quota.60s.sh`) and emit either `abacus.quota.v1` or `abacus.spend.v1` on stdout.

## 10-Line Adapter Recipes

### 1. `cswap` (`abacus.quota.v1`)

```sh
#!/usr/bin/env bash
set -euo pipefail
now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
cswap status --json | jq --arg now "$now" --arg host "$(hostname -s)" '{
  schema: "abacus.quota.v1", probe: "cswap", source: "cswap status --json",
  host: $host, collected_at: $now, ttl_seconds: 60,
  entries: [.accounts[] | {
    provider: "claude", account: (.alias // .email), plan: .plan, active: .active,
    updated_at: (.usage_fetched_at // $now),
    windows: [
      {name:"5h", window_minutes:300, used_pct:.five_hour.pct, resets_at:.five_hour.resets_at},
      {name:"7d", window_minutes:10080, used_pct:.seven_day.pct, resets_at:.seven_day.resets_at}
    ] | map(select(.used_pct != null))
  }]
}'
```

### 2. `ccusage` (`abacus.spend.v1`)

```sh
#!/usr/bin/env bash
set -euo pipefail
now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
today="$(date +%Y-%m-%d)"
ccusage daily --json --since "${today//-/}" | jq --arg now "$now" --arg host "$(hostname -s)" '{
  schema: "abacus.spend.v1", probe: "ccusage", source: "ccusage daily --json",
  host: $host, currency: "USD", collected_at: $now, ttl_seconds: 120,
  entries: [.daily[] | {
    provider: "claude", period: .date, cost_usd: .totalCost,
    tokens: {input: .inputTokens, output: .outputTokens, cache_read: .cacheReadTokens, cache_write: .cacheCreationTokens, total: .totalTokens}
  }],
  totals: {period: "today", cost_usd: .totals.totalCost, tokens: {total: .totals.totalTokens}}
}'
```

### 3. `codexbar` (`abacus.quota.v1`)

```sh
#!/usr/bin/env bash
set -euo pipefail
now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
codexbar status --json | jq --arg now "$now" --arg host "$(hostname -s)" '{
  schema: "abacus.quota.v1", probe: "codexbar", source: "codexbar status --json",
  host: $host, collected_at: $now, ttl_seconds: 60,
  entries: [.providers[] | {
    provider: .provider, account: .account, plan: .plan, updated_at: (.updated_at // $now),
    windows: [.windows[] | {name: .label, window_minutes: .window_minutes, used_pct: .used_pct, remaining_pct: .remaining_pct, resets_at: .resets_at}]
  }]
}'
```

### 4. Custom drop-in script (`abacus.spend.v1`)

Any executable script that prints valid JSON matching `abacus.quota.v1` or `abacus.spend.v1` works out of the box—no Go or Swift changes needed:

```sh
#!/usr/bin/env bash
set -euo pipefail
now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
used_usd="$(curl -fsS -H "Authorization: Bearer ${MY_LLM_PROXY_KEY:?}" https://proxy.internal/v1/spend/today | jq -r '.usd')"
jq -n --arg now "$now" --arg host "$(hostname -s)" --argjson usd "$used_usd" '{
  schema: "abacus.spend.v1", probe: "corp-proxy", host: $host, collected_at: $now, ttl_seconds: 300,
  entries: [{provider: "openai", period: "today", cost_usd: $usd, budget_usd: 50, meta: {gateway: "corp-proxy"}}]
}'
```
