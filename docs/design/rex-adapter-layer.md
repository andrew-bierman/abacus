---
title: Generalized CLI-to-JSON rex-* Plugin and Host Adapter Layer
type: architecture
status: active
issue: "#399"
---

# Generalized CLI-to-JSON `rex-*` Plugin & Host Adapter Layer

## Purpose

Abacus surfaces rate-limit quotas, AI token/USD spend, task queues, and custom host status cards across local and remote machines while remaining **100% App Store Connect sandbox-safe**:

- Core decoders (`internal/probes`) and native Apple clients consume only versioned JSON envelopes (`abacus.quota.v1`, `abacus.spend.v1`, `abacus.tasks.v1`, `abacus.card.v1`).
- Abacus never bundles third-party quota/billing CLIs (`ccswap`, `cswap`, `ccusage`, `codexbar`, `bd`, `opencode`, etc.) and never shells out from inside sandboxed GUI builds.
- Instead, host-side adapters (`rex-*` plugins, `probes.d/` SwiftBar-style drop-in scripts, and declarative `[[probes]]` stanzas with pure-Go `gojq` maps) translate arbitrary host CLIs or local telemetry files into normalized `abacus.*.v1` JSON over Rex IPC or authenticated HTTP/Tailscale transport.

## Layer Architecture

```text
┌────────────────────────────────────────────────────────────────────────────┐
│ Host Side (unsandboxed workstation / server: macOS / Linux)                │
│                                                                            │
│  CLI tools & local stores     Adapter Layer (internal/probes)              │
│  ├─ ccswap / cswap            ├─ AdapterRegistry                           │
│  ├─ ccusage / codexbar        │  ├─ Built-in presets (ccswap, ccusage...)  │
│  ├─ ~/.claude JSONL/stats     │  ├─ Built-in templates (claude-code,       │
│  ├─ ~/.gemini chat sessions   │  │   gemini-cli, opencode, beads-summary)  │
│  ├─ opencode message storage  │  ├─ PATH rex-probe-* / rex-*-<kind>        │
│  └─ bd list --json / custom   │  └─ SwiftBar probes.d/<name>.<ttl>.sh      │
│                               ├─ Pure-Go gojq TransformAndValidate         │
│                               ├─ Drop-in generator (WriteDropinScript)     │
│                               └─ TOML generator (GenerateConfigStanza)     │
│                                        │                                   │
│                                        ▼ TTL-cached abacus.*.v1 JSON       │
│                              abacus up / rex-probes host bridge            │
└────────────────────────────────────────┬───────────────────────────────────┘
                                         │ Rex IPC / HTTPS (Tailscale)
                                         ▼
┌────────────────────────────────────────────────────────────────────────────┐
│ Sandbox-Safe Consumers (TUI, CLI, Mac App Store / iOS / watchOS clients)   │
│  DecodeEnvelope -> QuotaPayload | SpendPayload | TasksPayload | CardPayload│
│  (1 MiB payload cap, RFC 3339 timestamps, control-char sanitization)       │
└────────────────────────────────────────────────────────────────────────────┘
```

## Adapter Sources & Precedence

`probes.AdapterRegistry` (`internal/probes/adapter_registry.go`) provides a single, concurrency-safe catalog unifying all five adapter sources:

| Priority | `AdapterSource` | Origin | Typical Use |
|---|---|---|---|
| 1 (lowest) | `builtin-preset` | `probes.Presets()` (`ccswap`, `cswap`, `ccusage`, `codexbar`) | Zero-config 1-line `preset = "..."` in `config.toml` |
| 1 (lowest) | `builtin-template` | Built-in `rex-*` templates (`claude-code`, `gemini-cli`, `opencode`, `beads-summary`) | First-class drop-in generation & `gojq` mapping for coding-agent telemetry and Beads |
| 2 | `path-plugin` | Safe executables in configured `PluginDirs` matching `rex-probe-<name>` or `rex-<name>-<quota\|spend\|tasks\|card>` | Packaged external CLI adapters installed on `PATH` or `~/.config/rex-probes/bin` |
| 3 | `dropin` | Safe executables in `probes.d/` (`<name>[.<ttl>].<ext>`) | SwiftBar-style host overrides and custom corporate scripts |
| 4 (highest) | `custom` | Programmatic `AdapterRegistry.Register(spec)` | Runtime / test / caller-supplied adapters |

### Override & Metadata Inheritance

- Within `PluginDirs`, earlier directories win on name collision (matching Unix `PATH` semantics).
- Drop-ins in `probes.d/` override both built-ins and `path-plugin` executables of the same normalized name.
- When a discovered drop-in or plugin shadows an existing built-in without encoding a contract suffix in its filename (for example `probes.d/claude-code.3m.sh`), `AdapterRegistry.Discover` inherits the shadowed adapter's `Contract` and `Provider` metadata so contract validation stays strict.

## Contract Validation Pipeline

Every adapter payload passes through `ValidateContractPayload` / `AdapterRegistry.ValidatePayload`:

1. **Size bound**: Rejects empty payloads and payloads exceeding `MaxPayloadBytes` (1 MiB).
2. **Envelope decode & schema validation**: Delegates to `DecodeEnvelope`, enforcing all structural, numeric, timestamp (RFC 3339), nesting depth, block/action cap, and URL/token safety rules of:
   - `abacus.quota.v1` (`docs/schema/v1/probe-quota.schema.json`)
   - `abacus.spend.v1` (`docs/schema/v1/probe-spend.schema.json`)
   - `abacus.tasks.v1` (`docs/schema/v1/probe-tasks.schema.json`)
   - `abacus.card.v1` (`docs/schema/v1/probe-card.schema.json`, single card or deck)
3. **Contract assertion**: When the registered adapter declares a `Contract`, mismatches (e.g. a `spend` payload emitted by a `quota` adapter) fail fast with a clear `contract mismatch` error.
4. **Non-fatal diagnostics**: Populates `AdapterValidationResult.Warnings` for `stale: true`, non-empty `error` fields, zero `entries`/`blocks`, missing `host`, or missing/zero `ttl_seconds`—allowing degraded payloads to surface cleanly in diagnostics without breaking consumers.

For adapters with an inline `gojq` `Map` expression, `TransformAndValidate` runs `ApplyProbeMapWithVars` (pure Go, bounded timeout, compiled-query LRU cache) and immediately feeds the mapped bytes into `ValidatePayload`. This path executes zero external processes and is safe everywhere, including unit tests and sandboxed runtimes.

## Code & Config Generation

### SwiftBar-Style `probes.d/` Scripts

- `AdapterRegistry.DropinFilename` emits `<name>.<ttl><ext>` (for example `claude-code.2m.sh`, `beads-summary.60s.sh`) using compact durations (`60s`, `2m`, `5m`, `1h`) that round-trip identically through `parseDropinFilename`.
- `AdapterRegistry.GenerateDropinScript` renders:
  - A custom `ScriptTemplate` (substituting `{{TTL_SECONDS}}`), or
  - A `ScriptPath` `exec` wrapper, or
  - A shell-safe `bash` script (`set -euo pipefail`, POSIX single-quoted argv via `shellQuote`, command existence check, `ABACUS_NOW`/`ABACUS_HOST` overrides, and `jq` mapping).
- `AdapterRegistry.WriteDropinScript` writes the script with mode `0700` into a validated target directory (rejecting path traversal) so `DiscoverDropins` accepts it immediately.

### Declarative `config.toml` Stanzas

- `AdapterRegistry.ProbeConfig` translates an `AdapterSpec` into `core.ProbeConfig`.
- `AdapterRegistry.GenerateConfigStanza` and `GenerateConfigDocument` emit `[[probes]]` stanzas using `strconv.Quote` for single-line TOML string literals (including multi-line `gojq` maps) so every generated config round-trips cleanly through `core.ParseDeclarativeTOML` and `core.DeclarativeConfig.Validate`.
- Preset adapters emit concise `preset = "<name>"` by default, or full `contract` / `cmd` / `map` stanzas when `ConfigStanzaOptions.ExpandPreset` is set.
- Secret values are never embedded: `BearerTokenEnv` is strictly validated as an environment variable identifier (`^[A-Za-z_][A-Za-z0-9_]{0,127}$`).

## Security & Sandbox Invariants

1. **No host shell execution in core decoders or sandboxed apps**: `AdapterRegistry` registration, lookup, `TransformAndValidate`, and config/script generation are pure Go with zero `os/exec` calls.
2. **Strict executable discovery hygiene**: Both `DiscoverDropins` and `AdapterRegistry.Discover` inspect entries with `os.Lstat` and skip:
   - Symlinks and non-regular files (prevents symlink redirection out of `probes.d/`).
   - Hidden files and directories.
   - Files not executable by owner (`mode & 0o100 == 0`).
   - Group- or world-writable files (`mode & 0o022 != 0`).
   Skipped entries are returned in `DiscoverReport.Skipped` with explicit reasons for troubleshooting.
3. **Bounded payloads & sanitized display strings**: Inbound payloads are capped at 1 MiB; probe error diagnostics pass through `core.Sanitize`; adapter names, env var names, and card action targets reject control characters and whitespace/flag injection.
4. **No `/tmp` usage in templates**: All four shipped drop-in templates under `integrations/rex-probes/templates/` stream directly through `jq` with zero temporary files.
5. **Graceful degradation**: When a host CLI or local data folder is absent, templates emit a schema-valid payload marked `"stale": true` with an actionable `"error"` message rather than crashing or printing non-JSON text to stdout.

## Shipped Reference Templates

Under `integrations/rex-probes/templates/`:

- **`claude-code.2m.sh` (`abacus.spend.v1`)**: Reads recent `~/.claude/projects/**/*.jsonl` transcripts (or falls back to `~/.claude/stats-cache.json`, or optional `ccusage daily --json` when `CLAUDE_CODE_PREFER_CCUSAGE=1`), aggregating per-day/model token counts, session counts, and reported USD cost.
- **`gemini-cli.2m.sh` (`abacus.spend.v1`)**: Aggregates `~/.gemini/tmp/*/chats/session-*.json` token metrics (`input`, `output`, `cached` -> `cache_read`, `thoughts` -> `reasoning`, `total`) grouped by day and model.
- **`opencode.2m.sh` (`abacus.spend.v1`)**: Reads `${XDG_DATA_HOME:-~/.local/share}/opencode/storage/message/` assistant JSON records (or optional `opencode stats --json` when `OPENCODE_USE_CLI=1`), grouping by day/provider/model with token breakdown, session count, and USD cost.
- **`beads-summary.60s.sh` (`abacus.card.v1`)**: Summarizes `bd list --json` into an `abacus.card.v1` card featuring an Overview `section` of four `stat` blocks (Open, In Progress, Blocked, Closed), a Completion `progress` bar, a priority-sorted `table` of top active issues, and a sandbox-safe `refresh` action.

## Future Integration Touchpoints

This design intentionally keeps `internal/probes/adapter_registry.go` decoupled from `internal/probes/server.go`, CLI flags, and `apps/mac/` so follow-up PRs can wire it cleanly without schema churn:

- `abacus probe list --adapters`: display `AdapterRegistry.List()` alongside discovered `probes.d/` and `rex-*` plugins.
- `abacus probe install <adapter>`: call `AdapterRegistry.WriteDropinScript` into `DefaultDropinsDir()` or print `GenerateConfigStanza` for `~/.config/abacus/config.toml`.
- `abacus probe validate <adapter>`: pipe stdin or drop-in output through `AdapterRegistry.ValidatePayload` and surface contract errors + `Warnings`.
- `abacus up`: optionally merge `AdapterRegistry.Discover` results into the host bridge probe catalog alongside declarative `config.toml` probes.
