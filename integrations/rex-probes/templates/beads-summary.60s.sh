#!/usr/bin/env bash
set -euo pipefail

# Abacus rex-probes drop-in template: beads-summary (abacus.card.v1)
# Summarizes a local Beads issue queue (`bd list --json`) into a constrained
# abacus.card.v1 card for Abacus's Cards tab and native Apple clients.
#
# Environment knobs:
#   BEADS_DIR         Optional workspace directory containing .beads/
#   BEADS_INPUT_FILE  Optional JSON fixture path (output of `bd list --json`)
#   BEADS_MAX_ROWS    Maximum open/active issues shown in the table (default: 8, capped at 200)
#   ABACUS_HOST       Host label override (default: hostname -s)
#   ABACUS_NOW        RFC 3339 timestamp override (default: current UTC time)

now="${ABACUS_NOW:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
host="${ABACUS_HOST:-$(hostname -s)}"
max_rows="${BEADS_MAX_ROWS:-8}"
if ! [[ "$max_rows" =~ ^[0-9]+$ ]] || (( max_rows < 1 )); then
  max_rows=8
elif (( max_rows > 200 )); then
  max_rows=200
fi

emit_degraded_card() {
  local reason="$1"
  jq -n \
    --arg now "$now" \
    --arg host "$host" \
    --arg err "$reason" \
    '{
      schema: "abacus.card.v1",
      id: "beads-summary",
      title: "Beads Queue",
      subtitle: "Unavailable",
      icon: "checklist",
      tone: "warn",
      probe: "beads-summary",
      source: "bd list --json",
      host: $host,
      collected_at: $now,
      ttl_seconds: 60,
      stale: true,
      error: $err,
      blocks: [
        {
          type: "kv_list",
          title: "Diagnostics",
          items: [
            {key: "Status", value: "Unavailable", tone: "warn"},
            {key: "Reason", value: $err}
          ]
        }
      ],
      actions: [
        {kind: "refresh", label: "Retry Beads", target: "beads-summary"}
      ]
    }'
}

if ! command -v jq >/dev/null 2>&1; then
  echo "beads-summary adapter requires jq on PATH" >&2
  exit 127
fi

map_beads_json() {
  jq --arg now "$now" --arg host "$host" --argjson max_rows "$max_rows" '
    (if type == "array" then . else (.issues // .entries // []) end) as $all
    | ($all | length) as $total
    | ([$all[] | select((.status // "open") == "open")] | length) as $open
    | ([$all[] | select(.status == "in_progress")] | length) as $inprog
    | ([$all[] | select(.status == "blocked" or ((.blocked_by | type) == "array" and (.blocked_by | length) > 0))] | length) as $blocked
    | ([$all[] | select(.status == "closed" or .status == "done")] | length) as $closed
    | ([$all[] | select(.status != "closed" and .status != "done")] | sort_by([(.priority // 4), (.id // "")]) | .[0:$max_rows]) as $top
    | {
      schema: "abacus.card.v1",
      id: "beads-summary",
      title: "Beads Queue",
      subtitle: ((($total - $closed) | tostring) + " active · " + ($total | tostring) + " total"),
      icon: "checklist",
      tone: (if $blocked > 0 then "warn" elif ($total - $closed) == 0 then "ok" else "info" end),
      probe: "beads-summary",
      source: "bd list --json",
      host: $host,
      collected_at: $now,
      ttl_seconds: 60,
      blocks: [
        {
          type: "section",
          title: "Overview",
          blocks: [
            {type: "stat", label: "Open", value: ($open | tostring), tone: "info"},
            {type: "stat", label: "In Progress", value: ($inprog | tostring), tone: "info"},
            {type: "stat", label: "Blocked", value: ($blocked | tostring), tone: (if $blocked > 0 then "warn" else "muted" end)},
            {type: "stat", label: "Closed", value: ($closed | tostring), tone: "ok"}
          ]
        },
        {
          type: "progress",
          label: "Completion",
          progress: $closed,
          max: (if $total > 0 then $total else 1 end),
          display: (($closed | tostring) + "/" + ($total | tostring))
        },
        {
          type: "table",
          title: "Top Active Issues",
          columns: [
            {key: "id", label: "ID", align: "left"},
            {key: "priority", label: "P", align: "center"},
            {key: "status", label: "Status", align: "left"},
            {key: "title", label: "Title", align: "left"}
          ],
          rows: [$top[] | [
            (.id // "-" | tostring),
            ("P" + ((.priority // 2) | tostring)),
            (.status // "open" | tostring),
            (.title // "(untitled)" | tostring)
          ]]
        }
      ],
      actions: [
        {kind: "refresh", label: "Refresh Beads", target: "beads-summary"}
      ]
    }'
}

if [[ -n "${BEADS_INPUT_FILE:-}" ]]; then
  if [[ ! -r "$BEADS_INPUT_FILE" ]]; then
    emit_degraded_card "BEADS_INPUT_FILE is not readable: $BEADS_INPUT_FILE"
    exit 0
  fi
  map_beads_json < "$BEADS_INPUT_FILE"
  exit 0
fi

if ! command -v bd >/dev/null 2>&1; then
  emit_degraded_card "bd CLI not found on PATH"
  exit 0
fi

if [[ -n "${BEADS_DIR:-}" ]]; then
  if [[ ! -d "$BEADS_DIR" ]]; then
    emit_degraded_card "BEADS_DIR does not exist: $BEADS_DIR"
    exit 0
  fi
  if raw="$(cd "$BEADS_DIR" && bd list --json 2>/dev/null)"; then
    printf '%s\n' "$raw" | map_beads_json
    exit 0
  fi
  emit_degraded_card "bd list --json failed in ${BEADS_DIR}"
  exit 0
fi

if raw="$(bd list --json 2>/dev/null)"; then
  printf '%s\n' "$raw" | map_beads_json
  exit 0
fi

emit_degraded_card "bd list --json failed in $(pwd)"
