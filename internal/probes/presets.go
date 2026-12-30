package probes

import (
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Preset defines a zero-config built-in host telemetry probe (command, gojq map, contract, TTL).
type Preset struct {
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	Contract          string   `json:"contract"`
	Cmd               []string `json:"cmd"`
	Map               string   `json:"map,omitempty"`
	DefaultTTLSeconds int      `json:"ttl_seconds"`
}

const ccswapMapExpr = `{
  schema: "abacus.quota.v1",
  probe: "ccswap",
  source: "ccswap list --json",
  host: $host,
  collected_at: $now,
  ttl_seconds: 60,
  entries: [(if type == "array" then . else (.accounts // .entries // []) end)[] | {
    provider: ((.provider // .harness // "claude") | if . == "antigravity" then "agy" else . end),
    account: (.alias // .email // .name // ""),
    plan: (.plan // ""),
    active: .active,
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
          (if .five_hour.pct != null then {name: "5h", window_minutes: 300, used_pct: .five_hour.pct, resets_at: (.five_hour.resets_at // "")} else empty end),
          (if .seven_day.pct != null then {name: "7d", window_minutes: 10080, used_pct: .seven_day.pct, resets_at: (.seven_day.resets_at // "")} else empty end)
        ]
      end
    )
  }]
}`

var builtinPresets = map[string]Preset{
	"ccswap": {
		Name:              "ccswap",
		Description:       "Multi-harness quota & rate-limit windows via ccswap (falls back to cswap)",
		Contract:          SchemaQuotaV1,
		Cmd:               []string{"ccswap", "list", "--json"},
		DefaultTTLSeconds: 60,
		Map:               ccswapMapExpr,
	},
	"cswap": {
		Name:              "cswap",
		Description:       "Claude/multi-harness quota & rate-limit windows via cswap (prefers ccswap)",
		Contract:          SchemaQuotaV1,
		Cmd:               []string{"cswap", "list", "--json"},
		DefaultTTLSeconds: 60,
		Map:               ccswapMapExpr,
	},
	"ccusage": {
		Name:              "ccusage",
		Description:       "Daily Claude token & USD spend breakdown via ccusage",
		Contract:          SchemaSpendV1,
		Cmd:               []string{"ccusage", "daily", "--json"},
		DefaultTTLSeconds: 120,
		Map: `{
  schema: "abacus.spend.v1",
  probe: "ccusage",
  source: "ccusage daily --json",
  host: $host,
  currency: "USD",
  collected_at: $now,
  ttl_seconds: 120,
  entries: [(.daily // [])[] | {
    provider: "claude",
    period: .date,
    cost_usd: .totalCost,
    tokens: {
      input: .inputTokens,
      output: .outputTokens,
      cache_read: .cacheReadTokens,
      cache_write: .cacheCreationTokens,
      total: .totalTokens
    }
  }],
  totals: (if .totals != null then {period: "today", cost_usd: .totals.totalCost, tokens: {total: .totals.totalTokens}} else null end)
}`,
	},
	"codexbar": {
		Name:              "codexbar",
		Description:       "Provider quota & rate-limit windows via codexbar",
		Contract:          SchemaQuotaV1,
		Cmd:               []string{"codexbar", "status", "--json"},
		DefaultTTLSeconds: 60,
		Map: `{
  schema: "abacus.quota.v1",
  probe: "codexbar",
  source: "codexbar status --json",
  host: $host,
  collected_at: $now,
  ttl_seconds: 60,
  entries: [(.providers // [])[] | {
    provider: .provider,
    account: (.account // ""),
    plan: (.plan // ""),
    updated_at: (.updated_at // $now),
    windows: [(.windows // [])[] | {
      name: (.label // .name),
      window_minutes: (.window_minutes // 0),
      used_pct: .used_pct,
      remaining_pct: .remaining_pct,
      resets_at: (.resets_at // "")
    }]
  }]
}`,
	},
	"tailscale": {
		Name:              "tailscale",
		Description:       "Tailnet self status and online/offline peers as an abacus.card.v1 card",
		Contract:          SchemaCardV1,
		Cmd:               []string{"tailscale", "status", "--json"},
		DefaultTTLSeconds: 60,
		// Phones report HostName "localhost", so peers are named by their MagicDNS label first.
		Map: `def peer_name: if (.DNSName // "") != "" then (.DNSName | split(".")[0]) elif (.HostName // "") != "" then (.HostName | tostring) else "peer" end;
  ((.Peer // {}) | to_entries | map(.value) | sort_by([(if .Online == true then 0 else 1 end), (peer_name | ascii_downcase)])) as $peers
| ([$peers[] | select(.Online == true)] | length) as $online
| (($peers | length) - $online) as $offline
| (if (.BackendState // "") != "" then (.BackendState | tostring) else "unknown" end) as $state
| (if $state == "Running" then "ok" else "warn" end) as $stateTone
| ((.Self // {}) as $self |
    (if ($self.DNSName // "") != "" then ($self.DNSName | tostring | rtrimstr("."))
     elif ($self.HostName // "") != "" then ($self.HostName | tostring)
     else $host end) as $selfName
  | ((($self.TailscaleIPs // [])[0] // "-") | tostring) as $selfIP
  | {
      schema: "abacus.card.v1",
      id: "tailscale-fleet",
      title: "Tailnet Fleet",
      subtitle: $selfName,
      icon: "network",
      tone: $stateTone,
      probe: "tailscale",
      source: "tailscale status --json",
      host: $host,
      collected_at: $now,
      ttl_seconds: 60,
      blocks: [
        {
          type: "badge",
          label: $state,
          value: (if (.Version // "") != "" then ("v" + (.Version | tostring)) else "" end),
          tone: $stateTone
        },
        {
          type: "stat",
          label: "Online",
          value: ($online | tostring),
          unit: "peers",
          tone: (if $online > 0 then "ok" else "muted" end)
        },
        {
          type: "stat",
          label: "Offline",
          value: ($offline | tostring),
          unit: "peers",
          tone: (if $offline > 0 then "warn" else "muted" end)
        },
        {
          type: "kv_list",
          title: "Local Node",
          items: [
            {key: "Self", value: $selfName, copyable: true},
            {key: "Tailscale IP", value: $selfIP, copyable: true}
          ]
        },
        {
          type: "table",
          title: "Peers",
          columns: [
            {key: "host", label: "Host"},
            {key: "os", label: "OS"},
            {key: "ip", label: "IP"},
            {key: "status", label: "Status", align: "right"}
          ],
          rows: [$peers[:24][] | [
            peer_name,
            (if (.OS // "") != "" then (.OS | tostring) else "-" end),
            (((.TailscaleIPs // [])[0] // "-") | tostring),
            (if .Online == true then "online" else "offline" end)
          ]]
        }
      ],
      actions: (
        [{kind: "refresh", label: "Refresh", target: "tailscale"}]
        + (if $selfIP != "-" then [{kind: "copy", label: "Copy Tailscale IP", value: $selfIP}] else [] end)
      )
    }
  )`,
	},
	"docker": {
		Name:              "docker",
		Description:       "Docker engine container counts and host resources as an abacus.card.v1 card",
		Contract:          SchemaCardV1,
		Cmd:               []string{"docker", "info", "--format", "{{json .}}"},
		DefaultTTLSeconds: 60,
		// "docker info" exits 0 with zeroed counts when the daemon is unreachable.
		Map: `if ((.ServerErrors // []) | length) > 0 then error("docker daemon unreachable: " + (.ServerErrors[0] | tostring)) else . end
| (.ContainersRunning // 0) as $running
| (.ContainersPaused // 0) as $paused
| (.ContainersStopped // 0) as $stopped
| (.Containers // ($running + $paused + $stopped)) as $total
| (.Images // 0) as $images
| (if (.MemTotal // 0) > 0 then (((.MemTotal / 1073741824) | floor | tostring) + " GiB") else "-" end) as $mem
| {
    schema: "abacus.card.v1",
    id: "docker-engine",
    title: "Docker Engine",
    subtitle: (if (.Name // "") != "" then (.Name | tostring) else $host end),
    icon: "shippingbox",
    tone: (if $running > 0 then "ok" else "muted" end),
    probe: "docker",
    source: "docker info --format {{json .}}",
    host: $host,
    collected_at: $now,
    ttl_seconds: 60,
    blocks: (
      [
        {
          type: "badge",
          label: (if $running > 0 then "running" else "idle" end),
          value: (if (.ServerVersion // "") != "" then ("v" + (.ServerVersion | tostring)) else "" end),
          tone: (if $running > 0 then "ok" else "muted" end)
        },
        {
          type: "stat",
          label: "Running",
          value: ($running | tostring),
          unit: "containers",
          tone: (if $running > 0 then "ok" else "muted" end)
        },
        {
          type: "stat",
          label: "Stopped",
          value: ($stopped | tostring),
          unit: "containers",
          tone: (if $stopped > 0 then "warn" else "muted" end)
        },
        {
          type: "stat",
          label: "Images",
          value: ($images | tostring),
          tone: "info"
        }
      ]
      + (if $total > 0 then [{
          type: "progress",
          label: "Active containers",
          progress: $running,
          max: $total,
          display: (($running | tostring) + " / " + ($total | tostring)),
          tone: (if $running > 0 then "ok" else "muted" end)
        }] else [] end)
      + [
        {
          type: "kv_list",
          title: "Engine",
          items: [
            {key: "Version", value: (if (.ServerVersion // "") != "" then (.ServerVersion | tostring) else "-" end)},
            {key: "CPUs", value: ((.NCPU // 0) | tostring)},
            {key: "Memory", value: $mem},
            {key: "Storage", value: (if (.Driver // "") != "" then (.Driver | tostring) else "-" end)}
          ]
        }
      ]
    ),
    actions: [{kind: "refresh", label: "Refresh", target: "docker"}]
  }`,
	},
	"gh-runs": {
		Name:              "gh-runs",
		Description:       "Recent GitHub Actions workflow runs as an abacus.card.v1 card",
		Contract:          SchemaCardV1,
		Cmd:               []string{"gh", "run", "list", "--limit", "8", "--json", "databaseId,displayTitle,status,conclusion,headBranch,workflowName"},
		DefaultTTLSeconds: 60,
		Map: `(if type == "array" then . else [] end) as $runs
| ([$runs[] | select(.conclusion == "success")] | length) as $passing
| ([$runs[] | select(.conclusion == "failure" or .conclusion == "timed_out" or .conclusion == "startup_failure")] | length) as $failing
| ([$runs[] | select(.status == "in_progress" or .status == "queued" or .status == "waiting" or .status == "pending" or .status == "requested")] | length) as $active
| (if $failing > 0 then "fail" elif $active > 0 then "warn" elif $passing > 0 then "ok" else "muted" end) as $tone
| (if $failing > 0 then "failing" elif $active > 0 then "running" elif $passing > 0 then "passing" else "idle" end) as $label
| {
    schema: "abacus.card.v1",
    id: "gh-actions-runs",
    title: "GitHub Actions",
    subtitle: "Recent workflow runs",
    icon: "bolt",
    tone: $tone,
    probe: "gh-runs",
    source: "gh run list --json",
    host: $host,
    collected_at: $now,
    ttl_seconds: 60,
    blocks: [
      {
        type: "badge",
        label: $label,
        value: (($runs | length | tostring) + " runs"),
        tone: $tone
      },
      {
        type: "stat",
        label: "Passing",
        value: ($passing | tostring),
        tone: (if $passing > 0 then "ok" else "muted" end)
      },
      {
        type: "stat",
        label: "Failing",
        value: ($failing | tostring),
        tone: (if $failing > 0 then "fail" else "muted" end)
      },
      {
        type: "stat",
        label: "Active",
        value: ($active | tostring),
        tone: (if $active > 0 then "info" else "muted" end)
      },
      {
        type: "table",
        title: "Recent Runs",
        columns: [
          {key: "workflow", label: "Workflow"},
          {key: "branch", label: "Branch"},
          {key: "run", label: "Run"},
          {key: "result", label: "Result", align: "right"}
        ],
        rows: [$runs[:20][] | [
          (if (.workflowName // "") != "" then (.workflowName | tostring) else "workflow" end),
          (if (.headBranch // "") != "" then (.headBranch | tostring) else "-" end),
          (if (.displayTitle // "") != "" then (.displayTitle | tostring) else ("#" + ((.databaseId // 0) | tostring)) end),
          (if (.conclusion // "") != "" then (.conclusion | tostring) elif (.status // "") != "" then (.status | tostring) else "unknown" end)
        ]]
      }
    ],
    actions: [{kind: "refresh", label: "Refresh", target: "gh-runs"}]
  }`,
	},
	"gh-prs": {
		Name:              "gh-prs",
		Description:       "Open GitHub pull requests with CI and merge state as an abacus.card.v1 card",
		Contract:          SchemaCardV1,
		Cmd:               []string{"gh", "pr", "list", "--limit", "10", "--json", "number,title,headRefName,isDraft,reviewDecision,mergeStateStatus,statusCheckRollup"},
		DefaultTTLSeconds: 60,
		Map: `def check_fail:
  ((.conclusion // "") | ascii_upcase) as $c | ((.state // "") | ascii_upcase) as $s |
  ($c == "FAILURE" or $c == "TIMED_OUT" or $c == "STARTUP_FAILURE" or $c == "ACTION_REQUIRED" or $s == "FAILURE" or $s == "ERROR");
def check_pending:
  ((.status // "") | ascii_upcase) as $st | ((.state // "") | ascii_upcase) as $s |
  ($st == "IN_PROGRESS" or $st == "QUEUED" or $st == "PENDING" or $st == "WAITING" or $st == "REQUESTED" or $s == "PENDING");
def pr_status:
  (.statusCheckRollup // []) as $checks |
  if any($checks[]; check_fail) then "failing"
  elif ((.mergeStateStatus // "") | ascii_upcase) == "DIRTY" or ((.mergeStateStatus // "") | ascii_upcase) == "CONFLICTING" then "conflict"
  elif ((.reviewDecision // "") | ascii_upcase) == "CHANGES_REQUESTED" then "changes"
  elif any($checks[]; check_pending) then "pending"
  elif (.isDraft == true) then "draft"
  elif ($checks | length) > 0 then "passing"
  else "open" end;
(if type == "array" then . else [] end) as $prs
| ([$prs[] | . + {_status: pr_status}]) as $enriched
| ([$enriched[] | select(._status == "failing" or ._status == "conflict")] | length) as $failing
| ([$enriched[] | select(._status == "pending" or ._status == "changes")] | length) as $pending
| ([$enriched[] | select(._status == "passing")] | length) as $passing
| ([$enriched[] | select(._status == "draft")] | length) as $drafts
| (if $failing > 0 then "fail" elif $pending > 0 then "warn" elif $passing > 0 then "ok" else "muted" end) as $tone
| (if $failing > 0 then "needs fix" elif $pending > 0 then "in review" elif ($enriched | length) > 0 then "ready" else "clear" end) as $label
| {
    schema: "abacus.card.v1",
    id: "gh-open-prs",
    title: "GitHub Pull Requests",
    subtitle: "Open pull requests",
    icon: "arrow.triangle.pull",
    tone: $tone,
    probe: "gh-prs",
    source: "gh pr list --json",
    host: $host,
    collected_at: $now,
    ttl_seconds: 60,
    blocks: [
      {
        type: "badge",
        label: $label,
        value: (($enriched | length | tostring) + " open"),
        tone: $tone
      },
      {
        type: "stat",
        label: "Passing",
        value: ($passing | tostring),
        tone: (if $passing > 0 then "ok" else "muted" end)
      },
      {
        type: "stat",
        label: "Failing",
        value: ($failing | tostring),
        tone: (if $failing > 0 then "fail" else "muted" end)
      },
      {
        type: "stat",
        label: "Pending",
        value: ($pending | tostring),
        tone: (if $pending > 0 then "warn" else "muted" end)
      },
      {
        type: "stat",
        label: "Drafts",
        value: ($drafts | tostring),
        tone: "muted"
      },
      {
        type: "table",
        title: "Open Pull Requests",
        columns: [
          {key: "pr", label: "PR"},
          {key: "branch", label: "Branch"},
          {key: "title", label: "Title"},
          {key: "status", label: "Status", align: "right"}
        ],
        rows: [$enriched[:20][] | [
          ("#" + ((.number // 0) | tostring)),
          (if (.headRefName // "") != "" then (.headRefName | tostring) else "-" end),
          (if (.title // "") != "" then (.title | tostring) else "untitled" end),
          ._status
        ]]
      }
    ],
    actions: [{kind: "refresh", label: "Refresh", target: "gh-prs"}]
  }`,
	},
	"brew-outdated": {
		Name:              "brew-outdated",
		Description:       "Outdated Homebrew formulae and casks as an abacus.card.v1 card",
		Contract:          SchemaCardV1,
		Cmd:               []string{"brew", "outdated", "--json=v2"},
		DefaultTTLSeconds: 300,
		Map: `def first_installed:
  if (.installed_versions | type) == "array" then ((.installed_versions[0] // "-") | tostring)
  elif (.installed_versions // "") != "" then (.installed_versions | tostring)
  else "-" end;
(.formulae // []) as $formulae
| (.casks // []) as $casks
| (($formulae | length) + ($casks | length)) as $total
| (if $total > 0 then "warn" else "ok" end) as $tone
| (if $total > 0 then "updates available" else "up to date" end) as $label
| {
    schema: "abacus.card.v1",
    id: "brew-outdated",
    title: "Homebrew",
    subtitle: "Outdated formulae & casks",
    icon: "shippingbox",
    tone: $tone,
    probe: "brew-outdated",
    source: "brew outdated --json=v2",
    host: $host,
    collected_at: $now,
    ttl_seconds: 300,
    blocks: (
      [
        {
          type: "badge",
          label: $label,
          value: (($total | tostring) + " outdated"),
          tone: $tone
        },
        {
          type: "stat",
          label: "Formulae",
          value: (($formulae | length) | tostring),
          tone: (if ($formulae | length) > 0 then "warn" else "ok" end)
        },
        {
          type: "stat",
          label: "Casks",
          value: (($casks | length) | tostring),
          tone: (if ($casks | length) > 0 then "warn" else "ok" end)
        }
      ]
      + (if $total > 0 then [{
          type: "table",
          title: "Outdated Packages",
          columns: [
            {key: "name", label: "Package"},
            {key: "kind", label: "Kind"},
            {key: "installed", label: "Installed"},
            {key: "current", label: "Latest", align: "right"}
          ],
          rows: (
            ([$formulae[] | [(.name // "-" | tostring), "formula", first_installed, ((.current_version // "-") | tostring)]]
            + [$casks[] | [(.name // "-" | tostring), "cask", first_installed, ((.current_version // "-") | tostring)]])[:24]
          )
        }] else [] end)
    ),
    actions: [{kind: "refresh", label: "Refresh", target: "brew-outdated"}]
  }`,
	},
	"systemd-failed": {
		Name:              "systemd-failed",
		Description:       "Failed systemd units on Linux hosts as an abacus.card.v1 card",
		Contract:          SchemaCardV1,
		Cmd:               []string{"systemctl", "list-units", "--failed", "--output=json"},
		DefaultTTLSeconds: 60,
		Map: `(if type == "array" then . else [] end) as $units
| ($units | length) as $failed
| (if $failed > 0 then "fail" else "ok" end) as $tone
| (if $failed > 0 then "degraded" else "healthy" end) as $label
| {
    schema: "abacus.card.v1",
    id: "systemd-failed",
    title: "Systemd Units",
    subtitle: ("Failed services on " + $host),
    icon: "server.rack",
    tone: $tone,
    probe: "systemd-failed",
    source: "systemctl list-units --failed --output=json",
    host: $host,
    collected_at: $now,
    ttl_seconds: 60,
    blocks: (
      [
        {
          type: "badge",
          label: $label,
          value: (($failed | tostring) + " failed"),
          tone: $tone
        },
        {
          type: "stat",
          label: "Failed",
          value: ($failed | tostring),
          unit: "units",
          tone: $tone
        }
      ]
      + (if $failed > 0 then [{
          type: "table",
          title: "Failed Units",
          columns: [
            {key: "unit", label: "Unit"},
            {key: "active", label: "Active"},
            {key: "sub", label: "Sub"},
            {key: "description", label: "Description"}
          ],
          rows: [$units[:24][] | [
            (if (.unit // "") != "" then (.unit | tostring) else "-" end),
            (if (.active // "") != "" then (.active | tostring) else "-" end),
            (if (.sub // "") != "" then (.sub | tostring) else "-" end),
            (if (.description // "") != "" then (.description | tostring) else "-" end)
          ]]
        }] else [] end)
    ),
    actions: [{kind: "refresh", label: "Refresh", target: "systemd-failed"}]
  }`,
	},
}

// LookupPreset returns a built-in probe preset by name.
func LookupPreset(name string) (Preset, bool) {
	p, ok := builtinPresets[strings.ToLower(strings.TrimSpace(name))]
	return p, ok
}

// PresetNames returns the sorted list of built-in preset names.
func PresetNames() []string {
	out := make([]string, 0, len(builtinPresets))
	for k := range builtinPresets {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Presets returns all built-in probe presets sorted by name.
func Presets() []Preset {
	names := PresetNames()
	out := make([]Preset, 0, len(names))
	for _, n := range names {
		p := builtinPresets[n]
		p.Cmd = append([]string(nil), p.Cmd...)
		out = append(out, p)
	}
	return out
}

// ResolveProbePreset expands a ProbeConfig's preset defaults (contract, cmd, map, ttl)
// without overriding any fields the user explicitly configured.
func ResolveProbePreset(cfg core.ProbeConfig) (core.ProbeConfig, error) {
	presetName := strings.TrimSpace(cfg.Preset)
	if presetName == "" || strings.EqualFold(presetName, "custom") {
		return cfg, nil
	}
	preset, ok := LookupPreset(presetName)
	if !ok {
		if len(cfg.Cmd) > 0 || strings.TrimSpace(cfg.URL) != "" {
			return cfg, nil
		}
		return cfg, fmt.Errorf("unknown probe preset %q (available: %s)", cfg.Preset, strings.Join(PresetNames(), ", "))
	}

	if cfg.Name == "" {
		cfg.Name = preset.Name
	}
	if cfg.Contract == "" {
		cfg.Contract = preset.Contract
	}
	if len(cfg.Cmd) == 0 && strings.TrimSpace(cfg.URL) == "" {
		switch {
		case strings.EqualFold(presetName, "cswap"):
			if _, err := exec.LookPath("ccswap"); err == nil {
				cfg.Cmd = []string{"ccswap", "list", "--json"}
			} else {
				cfg.Cmd = append([]string(nil), preset.Cmd...)
			}
		case strings.EqualFold(presetName, "ccswap"):
			if _, err := exec.LookPath("ccswap"); err == nil {
				cfg.Cmd = append([]string(nil), preset.Cmd...)
			} else if _, err := exec.LookPath("cswap"); err == nil {
				cfg.Cmd = []string{"cswap", "list", "--json"}
			} else {
				cfg.Cmd = append([]string(nil), preset.Cmd...)
			}
		default:
			cfg.Cmd = append([]string(nil), preset.Cmd...)
		}
	}
	if strings.TrimSpace(cfg.Map) == "" && strings.TrimSpace(cfg.URL) == "" {
		cfg.Map = preset.Map
	}
	if cfg.TTLSeconds == 0 {
		cfg.TTLSeconds = preset.DefaultTTLSeconds
	}
	return cfg, nil
}
