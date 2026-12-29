package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

func TestBuildProbesDoctorModule(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(`version = 1

[[tasks.localtasks]]
path = "`+dir+`"

[[hub.hosts]]
name = "macmini"
url = "http://100.64.0.2:8443"

[[probes]]
name = "ccswap"
preset = "ccswap"
`), 0o600); err != nil {
		t.Fatal(err)
	}

	dropinsDir := filepath.Join(dir, "abacus", "probes.d")
	if err := os.MkdirAll(dropinsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dropinsDir, "custom.60s.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho '{}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)

	look := func(name string) (string, error) {
		if name == "ccswap" || name == "ccusage" {
			return "/usr/local/bin/" + name, nil
		}
		return "", errors.New("not found")
	}

	mod := buildProbesDoctorModule(cfgPath, os.Getenv, look)
	if mod.ID != "probes" || len(mod.Checks) != 3 {
		t.Fatalf("unexpected module: %+v", mod)
	}
	if mod.Checks[0].Status != core.StatusOK || !strings.Contains(mod.Checks[0].Detail, "1 localtasks") || !strings.Contains(mod.Checks[0].Detail, "1 hub.hosts") {
		t.Fatalf("unexpected config.toml check: %+v", mod.Checks[0])
	}
	if mod.Checks[1].Status != core.StatusOK || !strings.Contains(mod.Checks[1].Detail, "ccswap (preferred)") {
		t.Fatalf("unexpected companions check: %+v", mod.Checks[1])
	}
	if mod.Checks[2].Status != core.StatusOK || !strings.Contains(mod.Checks[2].Detail, "1 executable drop-in(s)") {
		t.Fatalf("unexpected probes.d check: %+v", mod.Checks[2])
	}

	// Invalid config.toml yields StatusFail.
	badCfg := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(badCfg, []byte("version = 999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	badMod := buildProbesDoctorModule(badCfg, os.Getenv, look)
	if badMod.Checks[0].Status != core.StatusFail {
		t.Fatalf("expected StatusFail for unsupported version, got %+v", badMod.Checks[0])
	}
}

func TestBuildCardsProducerFromProbe(t *testing.T) {
	p := core.ProbeConfig{
		Name:     "fleet-card",
		Contract: probes.SchemaCardV1,
		Cmd:      []string{"sh", "-c", `printf '{"schema":"abacus.card.v1","id":"docker","title":"Docker","collected_at":"2026-12-29T00:00:00Z","blocks":[{"type":"badge","label":"ok","value":"3"}]}'`},
	}
	producer := buildCardsProducer("nucbox", []core.ProbeConfig{p}, nil, os.Getenv)
	if producer == nil {
		t.Fatal("expected non-nil cards producer")
	}
	card, err := producer(context.Background())
	if err != nil {
		t.Fatalf("cards producer failed: %v", err)
	}
	if card.ID != "docker" || card.Title != "Docker" {
		t.Fatalf("unexpected card: %+v", card)
	}
}

func TestBuildProbesDoctorModule_PresetAndEnvChecks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	look := func(string) (string, error) { return "", errors.New("not found") }

	// Unknown probe preset fails config.toml check.
	badPresetCfg := filepath.Join(dir, "bad-preset.toml")
	if err := os.WriteFile(badPresetCfg, []byte("version = 1\n[[probes]]\nname = \"oops\"\npreset = \"not-a-preset\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	badMod := buildProbesDoctorModule(badPresetCfg, os.Getenv, look)
	if badMod.Checks[0].Status != core.StatusFail || !strings.Contains(badMod.Checks[0].Detail, "unknown probe preset") {
		t.Fatalf("expected StatusFail for unknown preset, got %+v", badMod.Checks[0])
	}

	// Referenced token_env vars are checked against getenv.
	envCfg := filepath.Join(dir, "env.toml")
	if err := os.WriteFile(envCfg, []byte(`version = 1
[hub]
token_env = "HUB_TOK"

[[tasks.github]]
repo = "owner/repo"
token_env = "GH_TOK"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	warnMod := buildProbesDoctorModule(envCfg, func(k string) string {
		if k == "HUB_TOK" {
			return "ok"
		}
		return ""
	}, look)
	if len(warnMod.Checks) != 4 || warnMod.Checks[3].Name != "config env" || warnMod.Checks[3].Status != core.StatusWarn || !strings.Contains(warnMod.Checks[3].Detail, "GH_TOK") {
		t.Fatalf("expected StatusWarn for unset GH_TOK, got %+v", warnMod.Checks)
	}

	okMod := buildProbesDoctorModule(envCfg, func(string) string { return "set" }, look)
	if len(okMod.Checks) != 4 || okMod.Checks[3].Status != core.StatusOK {
		t.Fatalf("expected StatusOK when all env vars set, got %+v", okMod.Checks)
	}
}

func TestBuildCardsDeckProducerCollectsAllProbes(t *testing.T) {
	p1 := core.ProbeConfig{
		Name:     "docker-card",
		Contract: probes.SchemaCardV1,
		Cmd:      []string{"sh", "-c", `printf '{"schema":"abacus.card.v1","id":"docker","title":"Docker","collected_at":"2026-12-29T00:00:00Z","blocks":[{"type":"badge","label":"ok","value":"3"}]}'`},
	}
	p2 := core.ProbeConfig{
		Name:     "nvme-card",
		Contract: probes.SchemaCardV1,
		Cmd:      []string{"sh", "-c", `printf '{"schema":"abacus.card.v1","id":"nvme","title":"NVMe","collected_at":"2026-12-29T00:00:00Z","blocks":[{"type":"badge","label":"healthy"}]}'`},
	}
	producer := buildCardsDeckProducer("nucbox", []core.ProbeConfig{p1, p2}, nil, os.Getenv)
	if producer == nil {
		t.Fatal("expected non-nil cards deck producer")
	}
	cards, err := producer(context.Background())
	if err != nil {
		t.Fatalf("cards deck producer failed: %v", err)
	}
	if len(cards) != 2 || cards[0].ID != "docker" || cards[1].ID != "nvme" || cards[0].Host != "nucbox" || cards[1].Host != "nucbox" {
		t.Fatalf("unexpected cards deck: %+v", cards)
	}
}
