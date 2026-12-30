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

### Multi-Host Tailscale Onboarding

1. **Choose one shared host token** on your hub machine and export it there (for example in your shell profile, never in `config.toml`):

   ```sh
   export ABACUS_HOST_TOKEN="$(openssl rand -hex 24)"
   ```

   Use the same value on every worker: `abacus init --mode hub` and `abacus init --tailscale` both default to `token_env = "ABACUS_HOST_TOKEN"`. For a separate token per host instead, give each worker its own env name (`abacus up --token-env ABACUS_MACMINI_TOKEN`), let `abacus init --join` record it as that host's `bearer_token_env` (or set it in `config.toml`), and export the matching variable on the hub too.

2. **On each worker host** (`nucbox`, `macmini`, Linux VPS):

   ```sh
   abacus init --mode hub --yes
   export ABACUS_HOST_TOKEN="<the shared token from your hub>"
   abacus up
   ```

   `abacus init --mode hub` writes `listen = "0.0.0.0:8443"` and `token_env = "ABACUS_HOST_TOKEN"`. `abacus up` binds to all interfaces, displays a terminal pairing QR code, and prints a ready-to-paste `Join from hub:` command using the Tailscale address.

3. **On your hub machine** (laptop or primary workstation):

   ```sh
   # Join one host non-destructively (probes its pairing URL and merges into config.toml):
   abacus init --join 'http://macmini.tailnet.ts.net:8443?host=macmini&token_env=ABACUS_HOST_TOKEN' --yes

   # Or discover all online Tailscale peers in parallel and keep only reachable Abacus hosts:
   abacus init --tailscale --probe-peers --reachable-only --merge --yes
   ```

   The hub reads each host's `bearer_token_env` variable (by default `$ABACUS_HOST_TOKEN`) when polling it, so keep the matching token(s) exported in the shell that runs `abacus factory --fleet` or `abacus tui`. Mobile/appliance Tailscale devices (phones, tablets, TVs) are skipped automatically during peer discovery, and existing `config.toml` entries are preserved when merging.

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

### 1. `ccswap` / `cswap` (`abacus.quota.v1`)

```sh
#!/usr/bin/env bash
set -euo pipefail
now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
host="$(hostname -s)"
if command -v ccswap >/dev/null 2>&1; then
  cmd=(ccswap list --json)
elif command -v cswap >/dev/null 2>&1; then
  cmd=(cswap list --json)
else
  echo "ccswap or cswap is required" >&2
  exit 127
fi
"${cmd[@]}" | jq --arg now "$now" --arg host "$host" --arg probe "${cmd[0]}" --arg source "${cmd[*]}" '{
  schema: "abacus.quota.v1", probe: $probe, source: $source,
  host: $host, collected_at: $now, ttl_seconds: 60,
  entries: [(if type == "array" then . else (.accounts // .entries // []) end)[] | {
    provider: ((.provider // .harness // "claude") | if . == "antigravity" then "agy" else . end),
    account: (.alias // .email // .name // ""), plan: (.plan // ""), active: .active,
    updated_at: (.usage_fetched_at // .updated_at // $now),
    windows: (
      if (.windows | type) == "array" then
        [.windows[] | {
          name: (.name // .label),
          window_minutes: (.window_minutes // 0),
          used_pct: .used_pct,
          remaining_pct: .remaining_pct,
          resets_at: (.resets_at // "")
        }]
      else
        [
          (if .five_hour.pct != null then {name:"5h", window_minutes:300, used_pct:.five_hour.pct, resets_at:(.five_hour.resets_at // "")} else empty end),
          (if .seven_day.pct != null then {name:"7d", window_minutes:10080, used_pct:.seven_day.pct, resets_at:(.seven_day.resets_at // "")} else empty end)
        ]
      end
    )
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

### 5. Custom UI Card (`abacus.card.v1`)

Drop-in scripts and `gojq` maps can emit `abacus.card.v1` cards composed from 8 constrained primitives (`section`, `stat`, `progress`, `badge`, `kv_list`, `table`, `sparkline`, `action`) and 5 sandbox-safe action kinds (`open_url`, `copy`, `refresh`, `pigeon_call`, `rex_focus` — raw shell actions are rejected):

```sh
#!/usr/bin/env bash
set -euo pipefail
now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
host="$(hostname -s)"
jq -n --arg now "$now" --arg host "$host" '{
  schema: "abacus.card.v1",
  id: "host-health",
  title: "Host Health",
  subtitle: "NVMe & memory",
  tone: "ok",
  probe: "host-health",
  host: $host,
  collected_at: $now,
  ttl_seconds: 60,
  blocks: [
    {type: "badge", label: "Status", value: "nominal", tone: "ok"},
    {type: "stat", label: "Load 1m", value: "1.42", tone: "ok"},
    {type: "progress", label: "NVMe /", progress: 48, max: 100, display: "48%"},
    {type: "sparkline", label: "CPU %", unit: "%", values: [18, 22, 19, 25, 21]},
    {type: "kv_list", title: "Runtime", items: [{key: "Host", value: $host, copyable: true}]}
  ],
  actions: [
    {kind: "refresh", label: "Refresh", target: "host-health"}
  ]
}'
```

Limits enforced by both the Go core and Apple `AbacusKit` validators: max payload `1 MiB`, nesting depth `4`, `128` total blocks, `16` actions, `64` `kv_list` items, `16` table columns, `200` table rows, and `256` sparkline points.
