package probes

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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

	t.Run("tailscale card", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "tailscale", Preset: "tailscale"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaCardV1 || len(resolved.Cmd) == 0 || resolved.TTLSeconds != 60 {
			t.Fatalf("unexpected tailscale preset: %+v", resolved)
		}
		sample := []byte(`{
  "BackendState": "Running",
  "Version": "1.78.1",
  "Self": {"HostName": "nucbox", "DNSName": "nucbox.tailnet.ts.net.", "TailscaleIPs": ["100.64.0.1"], "Online": true},
  "Peer": {
    "k1": {"HostName": "macmini", "DNSName": "macmini.tailnet.ts.net.", "OS": "macOS", "TailscaleIPs": ["100.64.0.2"], "Online": true},
    "k2": {"HostName": "hetzner-5", "DNSName": "hetzner-5.tailnet.ts.net.", "OS": "linux", "TailscaleIPs": ["100.64.0.3"], "Online": false}
  }
}`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		card, ok := decoded.(CardPayload)
		if !ok || card.ID != "tailscale-fleet" || card.Tone != "ok" || len(card.Blocks) != 5 || len(card.Actions) != 2 {
			t.Fatalf("unexpected tailscale card: %+v", decoded)
		}
		table := card.Blocks[4]
		if table.Type != BlockTable || len(table.Rows) != 2 || table.Rows[0][0] != "macmini" || table.Rows[0][3] != "online" || table.Rows[1][3] != "offline" {
			t.Fatalf("unexpected tailscale peer table: %+v", table)
		}

		// Empty/degraded status still validates cleanly without copy action.
		emptyMapped, err := ApplyProbeMapWithVars(context.Background(), []byte(`{"BackendState":"Stopped"}`), resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("empty tailscale map: %v", err)
		}
		emptyDecoded, err := DecodeEnvelope(emptyMapped)
		if err != nil {
			t.Fatalf("empty tailscale decode: %v", err)
		}
		emptyCard := emptyDecoded.(CardPayload)
		if emptyCard.Tone != "warn" || len(emptyCard.Actions) != 1 {
			t.Fatalf("unexpected empty tailscale card: %+v", emptyCard)
		}
	})

	t.Run("docker card", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "docker", Preset: "docker"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaCardV1 {
			t.Fatalf("unexpected docker contract: %+v", resolved)
		}
		sample := []byte(`{
  "Name": "nucbox",
  "ServerVersion": "27.4.1",
  "Driver": "overlay2",
  "NCPU": 16,
  "MemTotal": 68719476736,
  "Containers": 9,
  "ContainersRunning": 6,
  "ContainersPaused": 1,
  "ContainersStopped": 2,
  "Images": 14
}`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		card, ok := decoded.(CardPayload)
		if !ok || card.ID != "docker-engine" || len(card.Blocks) != 6 {
			t.Fatalf("unexpected docker card: %+v", decoded)
		}
		if card.Blocks[4].Type != BlockProgress || card.Blocks[4].Display != "6 / 9" {
			t.Fatalf("unexpected docker progress block: %+v", card.Blocks[4])
		}

		// Zero containers omits progress block cleanly.
		zeroMapped, err := ApplyProbeMapWithVars(context.Background(), []byte(`{}`), resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("zero docker map: %v", err)
		}
		zeroDecoded, err := DecodeEnvelope(zeroMapped)
		if err != nil {
			t.Fatalf("zero docker decode: %v", err)
		}
		if len(zeroDecoded.(CardPayload).Blocks) != 5 {
			t.Fatalf("expected 5 blocks when Containers == 0, got %+v", zeroDecoded)
		}

		down := []byte(`{"ContainersRunning":0,"ServerErrors":["Cannot connect to the Docker daemon"]}`)
		if _, err := ApplyProbeMapWithVars(context.Background(), down, resolved.Map, fixedNow, "nucbox"); err == nil || !strings.Contains(err.Error(), "Cannot connect") {
			t.Fatalf("unreachable daemon must not render as an idle engine, got err=%v", err)
		}
	})

	t.Run("gh-runs card", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "gh-runs", Preset: "gh-runs"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaCardV1 {
			t.Fatalf("unexpected gh-runs contract: %+v", resolved)
		}
		sample := []byte(`[
  {"databaseId": 101, "displayTitle": "feat: factory", "status": "completed", "conclusion": "success", "headBranch": "main", "workflowName": "CI"},
  {"databaseId": 102, "displayTitle": "fix: qr", "status": "in_progress", "conclusion": "", "headBranch": "feat/qr", "workflowName": "CI"},
  {"databaseId": 103, "displayTitle": "refactor: parse", "status": "completed", "conclusion": "failure", "headBranch": "feat/parse", "workflowName": "CI"}
]`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		card, ok := decoded.(CardPayload)
		if !ok || card.ID != "gh-actions-runs" || card.Tone != "fail" || len(card.Blocks) != 5 {
			t.Fatalf("unexpected gh-runs card: %+v", decoded)
		}
		if card.Blocks[4].Type != BlockTable || len(card.Blocks[4].Rows) != 3 {
			t.Fatalf("unexpected gh-runs table: %+v", card.Blocks[4])
		}
	})

	t.Run("gh-prs card", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "gh-prs", Preset: "gh-prs"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaCardV1 || resolved.TTLSeconds != 60 {
			t.Fatalf("unexpected gh-prs preset: %+v", resolved)
		}
		sample := []byte(`[
  {"number": 544, "title": "feat: pair discovery", "headRefName": "feat/pair", "isDraft": false, "reviewDecision": "APPROVED", "mergeStateStatus": "CLEAN", "statusCheckRollup": [{"conclusion": "SUCCESS", "status": "COMPLETED"}]},
  {"number": 545, "title": "feat: card blocks", "headRefName": "feat/blocks", "isDraft": false, "reviewDecision": "", "mergeStateStatus": "BLOCKED", "statusCheckRollup": [{"conclusion": "", "status": "QUEUED"}]},
  {"number": 546, "title": "fix: conflict", "headRefName": "fix/c", "isDraft": false, "reviewDecision": "", "mergeStateStatus": "DIRTY", "statusCheckRollup": []},
  {"number": 547, "title": "wip: draft", "headRefName": "wip/d", "isDraft": true, "reviewDecision": "", "mergeStateStatus": "CLEAN", "statusCheckRollup": []}
]`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		card, ok := decoded.(CardPayload)
		if !ok || card.ID != "gh-open-prs" || card.Tone != "fail" || len(card.Blocks) != 6 {
			t.Fatalf("unexpected gh-prs card: %+v", decoded)
		}
		table := card.Blocks[5]
		if table.Type != BlockTable || len(table.Rows) != 4 {
			t.Fatalf("unexpected gh-prs table: %+v", table)
		}
		if table.Rows[0][3] != "passing" || table.Rows[1][3] != "pending" || table.Rows[2][3] != "conflict" || table.Rows[3][3] != "draft" {
			t.Fatalf("unexpected gh-prs status classifications: %+v", table.Rows)
		}

		// Empty PR list stays muted/clear and valid.
		emptyMapped, err := ApplyProbeMapWithVars(context.Background(), []byte(`[]`), resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("empty gh-prs map: %v", err)
		}
		emptyDecoded, err := DecodeEnvelope(emptyMapped)
		if err != nil {
			t.Fatalf("empty gh-prs decode: %v", err)
		}
		if emptyDecoded.(CardPayload).Tone != "muted" {
			t.Fatalf("expected muted tone for empty gh-prs, got %+v", emptyDecoded)
		}
	})

	t.Run("brew-outdated card", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "brew-outdated", Preset: "brew-outdated"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaCardV1 || resolved.TTLSeconds != 300 {
			t.Fatalf("unexpected brew-outdated preset: %+v", resolved)
		}
		sample := []byte(`{
  "formulae": [{"name": "gh", "installed_versions": ["2.60.0"], "current_version": "2.63.0"}],
  "casks": [{"name": "ghostty", "installed_versions": ["1.0.0"], "current_version": "1.1.0"}]
}`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "macmini")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		card, ok := decoded.(CardPayload)
		if !ok || card.ID != "brew-outdated" || card.Tone != "warn" || len(card.Blocks) != 4 {
			t.Fatalf("unexpected brew-outdated card: %+v", decoded)
		}
		table := card.Blocks[3]
		if table.Type != BlockTable || len(table.Rows) != 2 || table.Rows[0][1] != "formula" || table.Rows[1][1] != "cask" {
			t.Fatalf("unexpected brew-outdated table: %+v", table)
		}

		// Up-to-date output omits table cleanly with tone=ok.
		cleanMapped, err := ApplyProbeMapWithVars(context.Background(), []byte(`{"formulae":[],"casks":[]}`), resolved.Map, fixedNow, "macmini")
		if err != nil {
			t.Fatalf("clean brew map: %v", err)
		}
		cleanDecoded, err := DecodeEnvelope(cleanMapped)
		if err != nil {
			t.Fatalf("clean brew decode: %v", err)
		}
		cleanCard := cleanDecoded.(CardPayload)
		if cleanCard.Tone != "ok" || len(cleanCard.Blocks) != 3 {
			t.Fatalf("expected ok tone and 3 blocks when up to date, got %+v", cleanCard)
		}
	})

	t.Run("systemd-failed card", func(t *testing.T) {
		t.Parallel()
		resolved, err := ResolveProbePreset(core.ProbeConfig{Name: "systemd-failed", Preset: "systemd-failed"})
		if err != nil {
			t.Fatalf("ResolveProbePreset: %v", err)
		}
		if resolved.Contract != SchemaCardV1 || resolved.TTLSeconds != 60 {
			t.Fatalf("unexpected systemd-failed preset: %+v", resolved)
		}
		sample := []byte(`[
  {"unit": "caddy.service", "load": "loaded", "active": "failed", "sub": "failed", "description": "Caddy web server"}
]`)
		mapped, err := ApplyProbeMapWithVars(context.Background(), sample, resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("ApplyProbeMapWithVars: %v", err)
		}
		decoded, err := DecodeEnvelope(mapped)
		if err != nil {
			t.Fatalf("DecodeEnvelope: %v", err)
		}
		card, ok := decoded.(CardPayload)
		if !ok || card.ID != "systemd-failed" || card.Tone != "fail" || len(card.Blocks) != 3 {
			t.Fatalf("unexpected systemd-failed card: %+v", decoded)
		}
		if card.Blocks[2].Type != BlockTable || len(card.Blocks[2].Rows) != 1 || card.Blocks[2].Rows[0][0] != "caddy.service" {
			t.Fatalf("unexpected systemd-failed table: %+v", card.Blocks[2])
		}

		// Zero failed units yields healthy ok card without empty table.
		okMapped, err := ApplyProbeMapWithVars(context.Background(), []byte(`[]`), resolved.Map, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("healthy systemd map: %v", err)
		}
		okDecoded, err := DecodeEnvelope(okMapped)
		if err != nil {
			t.Fatalf("healthy systemd decode: %v", err)
		}
		okCard := okDecoded.(CardPayload)
		if okCard.Tone != "ok" || len(okCard.Blocks) != 2 {
			t.Fatalf("expected healthy ok card with 2 blocks, got %+v", okCard)
		}
	})
}

func TestPresets_ListAndFallback(t *testing.T) {
	all := Presets()
	if len(all) != 14 {
		t.Fatalf("expected 14 built-in presets, got %d", len(all))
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

func TestRexToolPresets_FixturesAndEmpty(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 29, 0, 10, 0, 0, time.UTC)

	cases := []struct {
		name      string
		fixture   string
		wantBin   string
		autostart bool
		wantTone  string
		wantRows  int
		wantCell  string
	}{
		{
			name:     "rex-fleet",
			fixture:  "rex-fleet-health.json",
			wantBin:  "fleet",
			wantTone: "fail",
			wantRows: 2,
			wantCell: "hetzner-5",
		},
		{
			name:      "rex-ledger",
			fixture:   "rex-ledger-list.json",
			wantBin:   "rex",
			autostart: true,
			wantTone:  "warn",
			wantRows:  2,
			wantCell:  "go test ./internal/probes/",
		},
		{
			name:      "rex-status",
			fixture:   "rex-status-triage.json",
			wantBin:   "rex",
			autostart: true,
			wantTone:  "warn",
			wantRows:  3,
			wantCell:  "abacus",
		},
		{
			name:      "rex-worktree-ops",
			fixture:   "rex-worktree-ops-ports.json",
			wantBin:   "rex",
			autostart: true,
			wantTone:  "warn",
			wantRows:  2,
			wantCell:  "feat-x",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resolved, err := ResolveProbePreset(core.ProbeConfig{Preset: tc.name})
			if err != nil {
				t.Fatalf("ResolveProbePreset(%s): %v", tc.name, err)
			}
			if resolved.Contract != SchemaCardV1 || resolved.TTLSeconds != 60 || len(resolved.Cmd) == 0 {
				t.Fatalf("unexpected resolved preset: %+v", resolved)
			}
			if resolved.Cmd[0] != tc.wantBin {
				t.Fatalf("expected binary %q, got %q (cmd=%v)", tc.wantBin, resolved.Cmd[0], resolved.Cmd)
			}
			if tc.autostart && (len(resolved.Cmd) < 2 || resolved.Cmd[1] != "--autostart=false") {
				t.Fatalf("expected --autostart=false as first arg to rex, got %v", resolved.Cmd)
			}

			raw, err := os.ReadFile(filepath.Join("testdata", tc.fixture))
			if err != nil {
				t.Fatalf("read fixture %s: %v", tc.fixture, err)
			}
			mapped, err := ApplyProbeMapWithVars(context.Background(), raw, resolved.Map, fixedNow, "nucbox")
			if err != nil {
				t.Fatalf("ApplyProbeMapWithVars: %v", err)
			}
			decoded, err := DecodeEnvelope(mapped)
			if err != nil {
				t.Fatalf("DecodeEnvelope: %v", err)
			}
			card, ok := decoded.(CardPayload)
			if !ok {
				t.Fatalf("expected CardPayload, got %T", decoded)
			}
			if card.ID != tc.name || card.Title != tc.name || card.Tone != tc.wantTone {
				t.Fatalf("unexpected card header: id=%q title=%q tone=%q", card.ID, card.Title, card.Tone)
			}
			if len(card.Blocks) != 2 || card.Blocks[0].Type != BlockKVList || card.Blocks[1].Type != BlockTable {
				t.Fatalf("expected [kv_list, table], got %+v", card.Blocks)
			}
			if got := len(card.Blocks[1].Rows); got != tc.wantRows || got > 20 {
				t.Fatalf("expected %d rows (max 20), got %d", tc.wantRows, got)
			}
			if card.Blocks[1].Rows[0][0] != tc.wantCell {
				t.Fatalf("expected first cell %q, got %q", tc.wantCell, card.Blocks[1].Rows[0][0])
			}

			// No results must still give a valid muted card with zero rows. Rex prints an empty
			// Lua table as {} and not [], so each *-empty.json fixture is the tool's real
			// zero-result document; a bare {} covers a document with every field missing.
			emptyRaw, err := os.ReadFile(filepath.Join("testdata", strings.TrimSuffix(tc.fixture, ".json")+"-empty.json"))
			if err != nil {
				t.Fatalf("read empty fixture: %v", err)
			}
			for label, in := range map[string][]byte{"empty fixture": emptyRaw, "bare object": []byte(`{}`)} {
				emptyMapped, err := ApplyProbeMapWithVars(context.Background(), in, resolved.Map, fixedNow, "nucbox")
				if err != nil {
					t.Fatalf("%s: ApplyProbeMapWithVars: %v", label, err)
				}
				emptyDecoded, err := DecodeEnvelope(emptyMapped)
				if err != nil {
					t.Fatalf("%s: DecodeEnvelope: %v", label, err)
				}
				emptyCard, ok := emptyDecoded.(CardPayload)
				if !ok || emptyCard.Tone != "muted" || len(emptyCard.Blocks) != 2 || len(emptyCard.Blocks[1].Rows) != 0 {
					t.Fatalf("%s: unexpected empty card: %+v", label, emptyDecoded)
				}
			}
		})
	}
}
