#!/usr/bin/env bash
set -euo pipefail

# Abacus rex-probes drop-in template: gemini-cli (abacus.spend.v1)
# Aggregates local Gemini CLI chat session token telemetry into abacus.spend.v1.
# Zero bundled binaries; runs entirely on the host via rex-probes / probes.d.
#
# Environment knobs:
#   GEMINI_CLI_HOME        Gemini CLI home directory (default: "$HOME/.gemini")
#   GEMINI_CLI_INPUT_FILE  Optional JSON fixture path (single session, {sessions:[]}, or {daily:[]})
#   GEMINI_CLI_MAX_DAYS    Lookback window in days when scanning chat sessions (default: 7)
#   ABACUS_HOST            Host label override (default: hostname -s)
#   ABACUS_NOW             RFC 3339 timestamp override (default: current UTC time)

now="${ABACUS_NOW:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
host="${ABACUS_HOST:-$(hostname -s)}"
gemini_home="${GEMINI_CLI_HOME:-${HOME}/.gemini}"
max_days="${GEMINI_CLI_MAX_DAYS:-7}"

emit_empty() {
  local reason="$1"
  jq -n \
    --arg now "$now" \
    --arg host "$host" \
    --arg err "$reason" \
    '{
      schema: "abacus.spend.v1",
      probe: "gemini-cli",
      source: "gemini-cli sessions",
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
  echo "gemini-cli adapter requires jq on PATH" >&2
  exit 127
fi

map_gemini_json() {
  jq --arg now "$now" --arg host "$host" '{
    schema: "abacus.spend.v1",
    probe: "gemini-cli",
    source: "gemini-cli sessions",
    host: $host,
    currency: "USD",
    collected_at: $now,
    ttl_seconds: 120,
    entries: (
      if (.daily | type) == "array" then
        [.daily[] | ({
          provider: "gemini",
          period: (.date // .period // "today"),
          tokens: {
            input: (.input // 0),
            output: (.output // 0),
            cache_read: (.cached // .cache_read // 0),
            reasoning: (.thoughts // .reasoning // 0),
            total: (.total // ((.input // 0) + (.output // 0) + (.cached // .cache_read // 0) + (.thoughts // .reasoning // 0)))
          }
        }
        + (if (.model // "") != "" then {model: .model} else {} end)
        + (if .cost_usd != null then {cost_usd: .cost_usd} else {} end)
        + (if .sessions != null then {sessions: .sessions} else {} end)
        + (if .requests != null then {requests: .requests} else {} end))]
      else
        ((if (.sessions | type) == "array" then .sessions else [.] end)
          | [.[] | (.startTime // $now | tostring | .[0:10]) as $day | (.sessionId // "") as $sid | (.messages // [])[] | select((.tokens | type) == "object") | {
              day: $day,
              sid: $sid,
              model: (.model // "gemini"),
              input: (.tokens.input // 0),
              output: (.tokens.output // 0),
              cached: (.tokens.cached // 0),
              thoughts: (.tokens.thoughts // 0),
              total: (.tokens.total // ((.tokens.input // 0) + (.tokens.output // 0) + (.tokens.cached // 0) + (.tokens.thoughts // 0)))
            }]
          | group_by([.day, .model])
          | [.[] | {
              provider: "gemini",
              model: .[0].model,
              period: .[0].day,
              requests: length,
              sessions: ([.[] | select(.sid != "") | .sid] | unique | length),
              tokens: {
                input: (([.[].input] | add) // 0),
                output: (([.[].output] | add) // 0),
                cache_read: (([.[].cached] | add) // 0),
                reasoning: (([.[].thoughts] | add) // 0),
                total: (([.[].total] | add) // 0)
              }
            }])
      end
    )
  }
  | if (.entries | length) > 0 then
      . + {
        totals: {
          period: "window",
          tokens: {total: (([.entries[].tokens.total] | add) // 0)}
        }
      }
    else
      .
    end'
}

# 1. Explicit fixture/input file override.
if [[ -n "${GEMINI_CLI_INPUT_FILE:-}" ]]; then
  if [[ ! -r "$GEMINI_CLI_INPUT_FILE" ]]; then
    emit_empty "GEMINI_CLI_INPUT_FILE is not readable: $GEMINI_CLI_INPUT_FILE"
    exit 0
  fi
  map_gemini_json < "$GEMINI_CLI_INPUT_FILE"
  exit 0
fi

# 2. Scan recent Gemini CLI session files under $GEMINI_CLI_HOME/tmp/*/chats/session-*.json.
sessions_root="${gemini_home}/tmp"
if [[ -d "$sessions_root" ]]; then
  session_files=()
  while IFS= read -r -d '' f; do
    session_files+=("$f")
  done < <(find "$sessions_root" -type f -path '*/chats/session-*.json' -mtime "-${max_days}" -print0 2>/dev/null)
  if (( ${#session_files[@]} > 0 )); then
    jq -s '{sessions: .}' "${session_files[@]}" | map_gemini_json
    exit 0
  fi
fi

emit_empty "no Gemini CLI session files found under ${gemini_home}"
