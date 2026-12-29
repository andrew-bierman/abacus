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
