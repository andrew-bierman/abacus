# `rex-probes` Host Adapter Templates

Drop-in CLI-to-JSON adapters for Abacus (`abacus up` and standalone `rex-probes` hosts). Each template translates local tool output or storage into one of Abacus's versioned contracts (`abacus.quota.v1`, `abacus.spend.v1`, `abacus.tasks.v1`, `abacus.card.v1`) so Abacus clients—including sandboxed Mac App Store builds—never bundle third-party CLIs or spawn unsandboxed host shells.

## Included Templates

| Template | Contract | Default TTL | Source | Required Tools |
|---|---|---|---|---|
| [claude-code.2m.sh](templates/claude-code.2m.sh) | `abacus.spend.v1` | `2m` (120s) | `~/.claude/projects/**/*.jsonl`, `~/.claude/stats-cache.json`, or optional `ccusage daily --json` | `jq` |
| [gemini-cli.2m.sh](templates/gemini-cli.2m.sh) | `abacus.spend.v1` | `2m` (120s) | `~/.gemini/tmp/*/chats/session-*.json` | `jq` |
| [opencode.2m.sh](templates/opencode.2m.sh) | `abacus.spend.v1` | `2m` (120s) | `${XDG_DATA_HOME:-~/.local/share}/opencode/storage/message/` or optional `opencode stats --json` | `jq` |
| [beads-summary.60s.sh](templates/beads-summary.60s.sh) | `abacus.card.v1` | `60s` | `bd list --json` | `bd`, `jq` |

Built-in 1-line `config.toml` presets (`ccswap`, `cswap`, `ccusage`, `codexbar`) remain available via `preset = "..."` in `~/.config/abacus/config.toml` and are also registered in `probes.AdapterRegistry`.

## Quick Install (`probes.d/` Drop-In)

Abacus discovers owner-executable, non-group/world-writable scripts in `~/.config/abacus/probes.d/` automatically (SwiftBar-style `<name>.<ttl>.sh` filenames):

```sh
mkdir -p ~/.config/abacus/probes.d
install -m 0700 integrations/rex-probes/templates/claude-code.2m.sh ~/.config/abacus/probes.d/
install -m 0700 integrations/rex-probes/templates/gemini-cli.2m.sh ~/.config/abacus/probes.d/
install -m 0700 integrations/rex-probes/templates/opencode.2m.sh ~/.config/abacus/probes.d/
install -m 0700 integrations/rex-probes/templates/beads-summary.60s.sh ~/.config/abacus/probes.d/
```

> **Permission requirement:** `DiscoverDropins` and `AdapterRegistry.Discover` reject symlinks and any file that is group- or world-writable (`mode & 0o022 != 0`) or not owner-executable (`mode & 0o100 == 0`). Always install drop-ins with `0700` or `0755` (`0700` is preferred).

## Declarative `config.toml` Equivalent

You can also wire any template (or an inline `gojq` map) explicitly in `~/.config/abacus/config.toml`:

```toml
version = 1

[[probes]]
name = "ccswap"
preset = "ccswap"
ttl = 60

[[probes]]
name = "claude-code"
contract = "abacus.spend.v1"
cmd = ["~/.config/abacus/probes.d/claude-code.2m.sh"]
ttl = 120

[[probes]]
name = "gemini-cli"
contract = "abacus.spend.v1"
cmd = ["~/.config/abacus/probes.d/gemini-cli.2m.sh"]
ttl = 120

[[probes]]
name = "opencode"
contract = "abacus.spend.v1"
cmd = ["~/.config/abacus/probes.d/opencode.2m.sh"]
ttl = 120

[[probes]]
name = "beads-summary"
contract = "abacus.card.v1"
cmd = ["~/.config/abacus/probes.d/beads-summary.60s.sh"]
ttl = 60
```

## Naming & Discovery Rules for Custom `rex-*` Plugins

In addition to `probes.d/` drop-ins, `AdapterRegistry.Discover` scans configured plugin directories (e.g. `~/.config/rex-probes/bin`) for safe executables matching:

1. `rex-probe-<name>[.<ttl>][.<ext>]` — discovered as `<name>` (e.g. `rex-probe-linear-tasks` -> `linear-tasks`, inferred contract `abacus.tasks.v1`).
2. `rex-<name>-<quota|spend|tasks|card>[.<ttl>][.<ext>]` — discovered as `<name>-<kind>` with inferred contract (`abacus.quota.v1`, `abacus.spend.v1`, `abacus.tasks.v1`, or `abacus.card.v1`).

Resolution precedence from lowest to highest:
1. Built-in presets (`ccswap`, `cswap`, `ccusage`, `codexbar`) and built-in templates (`claude-code`, `gemini-cli`, `opencode`, `beads-summary`)
2. Discovered `PATH` / plugin-dir `rex-*` executables (first directory wins on collision)
3. Discovered `probes.d/` drop-ins (inherits contract/provider metadata when shadowing a built-in)
4. Explicit programmatic `AdapterRegistry.Register` registrations

## Testing Templates Locally Without Live Tools

Every template supports `ABACUS_NOW`, `ABACUS_HOST`, and a `<TOOL>_INPUT_FILE` override so you can verify output deterministically against sample fixtures:

```sh
ABACUS_NOW=2026-12-29T12:00:00Z ABACUS_HOST=devbox \
  BEADS_INPUT_FILE=./sample-beads.json \
  integrations/rex-probes/templates/beads-summary.60s.sh
```

When a host does not have a tool or data directory present, each template degrades gracefully by emitting a schema-valid JSON payload with `"stale": true` and a descriptive `"error"` string rather than failing with partial output.

## Related Documentation

- [Host Telemetry Probes (`docs/rex-probes.md`)](../../docs/rex-probes.md)
- [Generalized `rex-*` Adapter Layer Design (`docs/design/rex-adapter-layer.md`)](../../docs/design/rex-adapter-layer.md)
- Versioned JSON Schemas under [`docs/schema/v1/`](../../docs/schema/v1/)
