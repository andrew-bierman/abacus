#!/usr/bin/env bash
set -euo pipefail

# Abacus rex-probes drop-in template: opencode (abacus.spend.v1)
# Collects OpenCode local session/message token and spend telemetry into abacus.spend.v1.
#
# Environment knobs:
#   OPENCODE_DATA_DIR    OpenCode data directory (default: "${XDG_DATA_HOME:-$HOME/.local/share}/opencode")
#   OPENCODE_INPUT_FILE  Optional JSON fixture path (array of messages, {messages:[]}, or {daily:[]})
#   OPENCODE_USE_CLI     Set to 1 to prefer `opencode stats --json` when installed (default: 0)
#   OPENCODE_MAX_DAYS    Lookback window in days when scanning local message JSON (default: 7)
#   ABACUS_HOST          Host label override (default: hostname -s)
#   ABACUS_NOW           RFC 3339 timestamp override (default: current UTC time)

now="${ABACUS_NOW:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
host="${ABACUS_HOST:-$(hostname -s)}"
data_dir="${OPENCODE_DATA_DIR:-${XDG_DATA_HOME:-${HOME}/.local/share}/opencode}"
max_days="${OPENCODE_MAX_DAYS:-7}"
use_cli="${OPENCODE_USE_CLI:-0}"

emit_empty() {
  local reason="$1"
  jq -n \
    --arg now "$now" \
    --arg host "$host" \
    --arg err "$reason" \
    '{
      schema: "abacus.spend.v1",
      probe: "opencode",
      source: "opencode storage",
      host: $host,
      currency: "USD",
      collected_at: $now,
      ttl_seconds: 120,
      stale: true,
      error: $err,
      entries: []
    }'
}

if ! command -v jq >/dev/null 2>&1; then
  echo "opencode adapter requires jq on PATH" >&2
  exit 127
fi

map_opencode_json() {
  local src="$1"
  jq --arg now "$now" --arg host "$host" --arg src "$src" '{
    schema: "abacus.spend.v1",
    probe: "opencode",
    source: $src,
    host: $host,
    currency: "USD",
    collected_at: $now,
    ttl_seconds: 120,
    entries: (
      if (type == "object") and ((.daily | type) == "array") then
        [.daily[] | ({
          provider: (.provider // "opencode"),
          period: (.date // .period // "today"),
          tokens: {
            input: (.input // 0),
            output: (.output // 0),
            cache_read: (.cache_read // 0),
            cache_write: (.cache_write // 0),
            reasoning: (.reasoning // 0),
            total: (.total // ((.input // 0) + (.output // 0) + (.cache_read // 0) + (.cache_write // 0) + (.reasoning // 0)))
          }
        }
        + (if (.model // "") != "" then {model: .model} else {} end)
        + (if (.cost_usd // .cost) != null then {cost_usd: (.cost_usd // .cost)} else {} end)
        + (if .sessions != null then {sessions: .sessions} else {} end)
        + (if .requests != null then {requests: .requests} else {} end))]
      else
        ((if type == "array" then . else (.messages // []) end)
          | [.[] | select((.role == null or .role == "assistant") and ((.tokens | type) == "object" or .cost != null)) | {
              provider: (.providerID // .provider // "opencode"),
              model: (.modelID // .model // "unknown"),
              session: (.sessionID // ""),
              period: (if (.date // "") != "" then .date elif (.time.created | type) == "number" then ((.time.created / 1000) | floor | gmtime | strftime("%Y-%m-%d")) else ($now | .[0:10]) end),
              cost: .cost,
              input: (.tokens.input // 0),
              output: (.tokens.output // 0),
              cache_read: (.tokens.cache.read // .tokens.cache_read // 0),
              cache_write: (.tokens.cache.write // .tokens.cache_write // 0),
              reasoning: (.tokens.reasoning // 0)
            }]
          | group_by([.period, .provider, .model])
          | [.[] | ({
              provider: .[0].provider,
              model: .[0].model,
              period: .[0].period,
              requests: length,
              sessions: ([.[] | select(.session != "") | .session] | unique | length),
              tokens: {
                input: (([.[].input] | add) // 0),
                output: (([.[].output] | add) // 0),
                cache_read: (([.[].cache_read] | add) // 0),
                cache_write: (([.[].cache_write] | add) // 0),
                reasoning: (([.[].reasoning] | add) // 0),
                total: (([.[] | (.input + .output + .cache_read + .cache_write + .reasoning)] | add) // 0)
              }
            } + (([.[] | select(.cost != null) | .cost]) as $costs | if ($costs | length) > 0 then {cost_usd: ($costs | add)} else {} end))])
      end
    )
  }
  | if (.entries | length) > 0 then
      . + {
        totals: (
          {
            period: "window",
            tokens: {total: (([.entries[].tokens.total] | add) // 0)}
          }
          + (([.entries[] | select(.cost_usd != null) | .cost_usd]) as $all_costs | if ($all_costs | length) > 0 then {cost_usd: ($all_costs | add)} else {} end)
        )
      }
    else
      .
    end'
}

# 1. Explicit fixture/input file override.
if [[ -n "${OPENCODE_INPUT_FILE:-}" ]]; then
  if [[ ! -r "$OPENCODE_INPUT_FILE" ]]; then
    emit_empty "OPENCODE_INPUT_FILE is not readable: $OPENCODE_INPUT_FILE"
    exit 0
  fi
  map_opencode_json "opencode file" < "$OPENCODE_INPUT_FILE"
  exit 0
fi

# 2. Optional CLI stats path when opted in and installed.
if [[ "$use_cli" == "1" ]] && command -v opencode >/dev/null 2>&1; then
  if opencode stats --json | map_opencode_json "opencode stats --json"; then
    exit 0
  fi
fi

# 3. Direct scan of OpenCode local message storage JSON files.
msg_dir="${data_dir}/storage/message"
if [[ -d "$msg_dir" ]]; then
  msg_files=()
  while IFS= read -r -d '' f; do
    msg_files+=("$f")
  done < <(find "$msg_dir" -type f -name '*.json' -mtime "-${max_days}" -print0 2>/dev/null)
  if (( ${#msg_files[@]} > 0 )); then
    jq -s '.' "${msg_files[@]}" | map_opencode_json "opencode storage"
    exit 0
  fi
fi

emit_empty "no OpenCode message telemetry found under ${data_dir}"
