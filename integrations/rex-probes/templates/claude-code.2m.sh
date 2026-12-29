#!/usr/bin/env bash
set -euo pipefail

# Abacus rex-probes drop-in template: claude-code (abacus.spend.v1)
# Collects Claude Code token usage and spend without bundling third-party CLIs
# into Abacus. Emits a valid abacus.spend.v1 JSON document on stdout.
#
# Environment knobs:
#   CLAUDE_CONFIG_DIR           Claude Code config root (default: "$HOME/.claude")
#   CLAUDE_CODE_INPUT_FILE      Optional JSON/JSONL fixture path (bypasses auto-discovery)
#   CLAUDE_CODE_PREFER_CCUSAGE  Set to 1 to prefer `ccusage daily --json` when installed (default: 0)
#   CLAUDE_CODE_MAX_DAYS        Lookback window in days when scanning JSONL transcripts (default: 7)
#   ABACUS_HOST                 Host label override (default: hostname -s)
#   ABACUS_NOW                  RFC 3339 timestamp override (default: current UTC time)

now="${ABACUS_NOW:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
host="${ABACUS_HOST:-$(hostname -s)}"
config_dir="${CLAUDE_CONFIG_DIR:-${HOME}/.claude}"
max_days="${CLAUDE_CODE_MAX_DAYS:-7}"
prefer_ccusage="${CLAUDE_CODE_PREFER_CCUSAGE:-0}"

emit_empty() {
  local reason="$1"
  jq -n \
    --arg now "$now" \
    --arg host "$host" \
    --arg err "$reason" \
    '{
      schema: "abacus.spend.v1",
      probe: "claude-code",
      source: "claude-code telemetry",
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
  echo "claude-code adapter requires jq on PATH" >&2
  exit 127
fi

map_structured_json() {
  local src="$1"
  jq --arg now "$now" --arg host "$host" --arg src "$src" '{
    schema: "abacus.spend.v1",
    probe: "claude-code",
    source: $src,
    host: $host,
    currency: "USD",
    collected_at: $now,
    ttl_seconds: 120,
    entries: (
      if (.daily | type) == "array" then
        [.daily[] | ({
          provider: "claude",
          period: (.date // .period // "today"),
          tokens: {
            input: (.inputTokens // .input // 0),
            output: (.outputTokens // .output // 0),
            cache_read: (.cacheReadTokens // .cache_read // 0),
            cache_write: (.cacheCreationTokens // .cache_write // 0),
            total: (.totalTokens // .total // ((.inputTokens // .input // 0) + (.outputTokens // .output // 0) + (.cacheReadTokens // .cache_read // 0) + (.cacheCreationTokens // .cache_write // 0)))
          }
        }
        + (if (.model // "") != "" then {model: .model} else {} end)
        + (if (.totalCost // .cost_usd) != null then {cost_usd: (.totalCost // .cost_usd)} else {} end)
        + (if .sessions != null then {sessions: .sessions} else {} end)
        + (if .requests != null then {requests: .requests} else {} end))]
      elif (.modelUsage | type) == "object" then
        [.modelUsage | to_entries[] | ({
          provider: "claude",
          model: .key,
          period: "total",
          tokens: {
            input: (.value.inputTokens // 0),
            output: (.value.outputTokens // 0),
            cache_read: (.value.cacheReadInputTokens // 0),
            cache_write: (.value.cacheCreationInputTokens // 0),
            total: ((.value.inputTokens // 0) + (.value.outputTokens // 0) + (.value.cacheReadInputTokens // 0) + (.value.cacheCreationInputTokens // 0))
          }
        } + (if .value.costUSD != null then {cost_usd: .value.costUSD} else {} end))]
      else
        []
      end
    )
  }
  + (
    if (.totals | type) == "object" then
      {
        totals: (
          {period: (.totals.period // "today")}
          + (if (.totals.totalCost // .totals.cost_usd) != null then {cost_usd: (.totals.totalCost // .totals.cost_usd)} else {} end)
          + (if (.totals.totalTokens // .totals.tokens.total) != null then {tokens: {total: (.totals.totalTokens // .totals.tokens.total)}} else {} end)
        )
      }
    else
      {}
    end
  )'
}

map_jsonl_stream() {
  jq -s --arg now "$now" --arg host "$host" '
    [.[] | select((.message.usage | type) == "object") | {
      period: ((.timestamp // $now) | tostring | .[0:10]),
      model: (.message.model // "claude"),
      session: (.sessionId // ""),
      cost: .costUSD,
      input: (.message.usage.input_tokens // 0),
      output: (.message.usage.output_tokens // 0),
      cache_read: (.message.usage.cache_read_input_tokens // 0),
      cache_write: (.message.usage.cache_creation_input_tokens // 0)
    }]
    | group_by([.period, .model])
    | [.[] | ({
        provider: "claude",
        model: .[0].model,
        period: .[0].period,
        requests: length,
        sessions: ([.[] | select(.session != "") | .session] | unique | length),
        tokens: {
          input: (([.[].input] | add) // 0),
          output: (([.[].output] | add) // 0),
          cache_read: (([.[].cache_read] | add) // 0),
          cache_write: (([.[].cache_write] | add) // 0),
          total: (([.[] | (.input + .output + .cache_read + .cache_write)] | add) // 0)
        }
      } + (([.[] | select(.cost != null) | .cost]) as $costs | if ($costs | length) > 0 then {cost_usd: ($costs | add)} else {} end))]
    | {
      schema: "abacus.spend.v1",
      probe: "claude-code",
      source: "claude-code jsonl",
      host: $host,
      currency: "USD",
      collected_at: $now,
      ttl_seconds: 120,
      entries: .
    }
    + (
      if length > 0 then
        {
          totals: (
            {
              period: "window",
              tokens: {total: (([.[].tokens.total] | add) // 0)}
            }
            + (([.[] | select(.cost_usd != null) | .cost_usd]) as $all_costs | if ($all_costs | length) > 0 then {cost_usd: ($all_costs | add)} else {} end)
          )
        }
      else
        {}
      end
    )
  '
}

# 1. Explicit fixture/input file override.
if [[ -n "${CLAUDE_CODE_INPUT_FILE:-}" ]]; then
  if [[ ! -r "$CLAUDE_CODE_INPUT_FILE" ]]; then
    emit_empty "CLAUDE_CODE_INPUT_FILE is not readable: $CLAUDE_CODE_INPUT_FILE"
    exit 0
  fi
  if [[ "$CLAUDE_CODE_INPUT_FILE" == *.jsonl ]]; then
    map_jsonl_stream < "$CLAUDE_CODE_INPUT_FILE"
  else
    map_structured_json "claude-code file" < "$CLAUDE_CODE_INPUT_FILE"
  fi
  exit 0
fi

# 2. Optional ccusage fast path when opted in and installed.
if [[ "$prefer_ccusage" == "1" ]] && command -v ccusage >/dev/null 2>&1; then
  if ccusage daily --json | map_structured_json "ccusage daily --json"; then
    exit 0
  fi
fi

# 3. Direct scan of recent Claude Code JSONL transcripts under $CLAUDE_CONFIG_DIR/projects.
projects_dir="${config_dir}/projects"
if [[ -d "$projects_dir" ]]; then
  jsonl_files=()
  while IFS= read -r -d '' f; do
    jsonl_files+=("$f")
  done < <(find "$projects_dir" -type f -name '*.jsonl' -mtime "-${max_days}" -print0 2>/dev/null)
  if (( ${#jsonl_files[@]} > 0 )); then
    cat "${jsonl_files[@]}" | map_jsonl_stream
    exit 0
  fi
fi

# 4. Fallback to Claude Code's stats-cache.json if present.
stats_cache="${config_dir}/stats-cache.json"
if [[ -r "$stats_cache" ]]; then
  map_structured_json "claude-code stats-cache.json" < "$stats_cache"
  exit 0
fi

emit_empty "no Claude Code telemetry found under ${config_dir}"
