package probes

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestPresets_SampleOutputsValidateThroughMapAndSchema(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 29, 0, 10, 0, 0, time.UTC)

	t.Run("cswap", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "cswap", Preset: "cswap"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaQuotaV1 || len(resolved.Cmd) == 0 || resolved.TTLSeconds != 60 {
			t.Fatalf("unexpected resolved preset: %+v", resolved)
		}
		sample := []byte(`{
  "accounts": [
    {
      "alias": "work",
      "plan": "max",
      "active": true,
      "usage_fetched_at": "2026-12-29T00:05:00Z",
      "five_hour": {"pct": 41.2, "resets_at": "2026-12-29T05:00:00Z"},
      "seven_day": {"pct": 19.8, "resets_at": "2027-01-03T00:00:00Z"}
    }
  ]
}`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		q, ok := decoded.(QuotaPayload)
		if !ok || len(q.Entries) != 1 || q.Entries[0].Account != "work" || len(q.Entries[0].Windows) != 2 {
			t.Fatalf("unexpected quota payload: %+v", decoded)
		}
	})

	t.Run("ccusage", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "ccusage", Preset: "ccusage"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaSpendV1 || resolved.TTLSeconds != 120 {
			t.Fatalf("unexpected resolved preset: %+v", resolved)
		}
		sample := []byte(`{
  "daily": [
    {
      "date": "2026-12-29",
      "inputTokens": 1000,
      "outputTokens": 500,
      "cacheReadTokens": 2000,
      "cacheCreationTokens": 100,
      "totalTokens": 3600,
      "totalCost": 1.42
    }
  ],
  "totals": {"totalCost": 1.42, "totalTokens": 3600}
}`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		s, ok := decoded.(SpendPayload)
		if !ok || len(s.Entries) != 1 || *s.Entries[0].CostUSD != 1.42 || s.Totals == nil {
			t.Fatalf("unexpected spend payload: %+v", decoded)
		}
	})

	t.Run("codexbar", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "codexbar", Preset: "codexbar"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		sample := []byte(`{
  "providers": [
    {
      "provider": "codex",
      "account": "andrew",
      "plan": "pro",
      "windows": [
        {"label": "5h", "window_minutes": 300, "remaining_pct": 80.0, "resets_at": "2026-12-29T05:00:00Z"}
      ]
    }
  ]
}`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "macmini")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		q, ok := decoded.(QuotaPayload)
		if !ok || len(q.Entries) != 1 || q.Entries[0].Provider != "codex" {
			t.Fatalf("unexpected codexbar payload: %+v", decoded)
		}
	})

	t.Run("ccswap multi-harness", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "ccswap", Preset: "ccswap"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaQuotaV1 || len(resolved.Cmd) < 2 || (resolved.Cmd[0] != "ccswap" && resolved.Cmd[0] != "cswap") {
			t.Fatalf("unexpected ccswap preset: %+v", resolved)
		}
		sample := []byte(`{
  "accounts": [
    {"provider": "claude", "alias": "personal", "plan": "max", "active": true, "five_hour": {"pct": 30}, "seven_day": {"pct": 12}},
    {"provider": "codex", "alias": "work", "plan": "pro", "windows": [{"name": "5h", "used_pct": 15}]},
    {"provider": "antigravity", "alias": "agy-1", "windows": [{"name": "5h", "used_pct": 45}]},
    {"provider": "opencode-ultra", "alias": "oc", "windows": [{"name": "monthly", "used_pct": 22}]}
  ]
}`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		q, ok := decoded.(QuotaPayload)
		if !ok || len(q.Entries) != 4 {
			t.Fatalf("expected 4 harness entries, got %+v", decoded)
		}
		if q.Entries[0].Provider != "claude" || q.Entries[1].Provider != "codex" || q.Entries[2].Provider != "agy" || q.Entries[3].Provider != "opencode-ultra" {
			t.Fatalf("unexpected providers: %+v", q.Entries)
		}
	})
}

func TestPresets_ListAndFallback(t *testing.T) {
	all := Presets()
	if len(all) != 4 {
		t.Fatalf("expected 4 built-in presets, got %d", len(all))
	}
	for _, p := range all {
		if p.Name == "" || p.Contract == "" || p.Description == "" || len(p.Cmd) == 0 || p.DefaultTTLSeconds <= 0 {
			t.Fatalf("incomplete preset metadata: %+v", p)
		}
	}

	// ccswap falls back to cswap when only cswap is on PATH.
	binDir := t.TempDir()
	cswapPath := binDir + "/cswap"
	if err := writeTestExec(cswapPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "ccswap", Preset: "ccswap"})
	if err != nil {
		t.Fatalf("ResolveProbePreset(ccswap): %v", err)
	}
	if len(resolved.Cmd) == 0 || resolved.Cmd[0] != "cswap" {
		t.Fatalf("expected ccswap to fall back to cswap, got cmd=%v", resolved.Cmd)
	}

	// URL-based probe with a preset resolves contract and TTL without injecting cmd/map.
	urlResolved, err := ResolveProbePreset(core.ProbeConfig{Name: "remote-spend", Preset: "ccusage", URL: "https://example.com/spend"})
	if err != nil {
		t.Fatalf("ResolveProbePreset(url): %v", err)
	}
	if urlResolved.Contract != SchemaSpendV1 || urlResolved.TTLSeconds != 120 || len(urlResolved.Cmd) != 0 || urlResolved.Map != "" {
		t.Fatalf("unexpected URL preset resolution: %+v", urlResolved)
	}
}

func writeTestExec(path string) error {
	return os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755)
}
