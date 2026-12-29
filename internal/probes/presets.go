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
