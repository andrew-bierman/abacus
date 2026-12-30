package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

	// Unset bearer_token_env and unknown probe preset yield actionable StatusWarn.
	warnCfg := filepath.Join(dir, "warn.toml")
	if err := os.WriteFile(warnCfg, []byte(`version = 1

[hub]
token_env = "ABACUS_DOCTOR_HUB_TOK"

[[hub.hosts]]
name = "macmini"
url = "http://100.64.0.2:8443"
bearer_token_env = "ABACUS_DOCTOR_MAC_TOK"

[[probes]]
name = "mystery"
preset = "does-not-exist"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	warnMod := buildProbesDoctorModule(warnCfg, func(string) string { return "" }, look)
	if warnMod.Checks[0].Status != core.StatusWarn {
		t.Fatalf("expected StatusWarn for unset tokens & bad preset, got %+v", warnMod.Checks[0])
	}
	if !strings.Contains(warnMod.Checks[0].Detail, "$ABACUS_DOCTOR_HUB_TOK") ||
		!strings.Contains(warnMod.Checks[0].Detail, "$ABACUS_DOCTOR_MAC_TOK") ||
		!strings.Contains(warnMod.Checks[0].Detail, "invalid probe preset(s)") {
		t.Fatalf("missing expected warning details: %s", warnMod.Checks[0].Detail)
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

func TestBuildCardsDeckProducerRunsConcurrently(t *testing.T) {
	p1 := core.ProbeConfig{
		Name:     "slow-1",
		Contract: probes.SchemaCardV1,
		Cmd:      []string{"sh", "-c", `sleep 0.08; printf '{"schema":"abacus.card.v1","id":"c1","title":"C1","collected_at":"2026-12-29T00:00:00Z","blocks":[{"type":"badge","label":"ok"}]}'`},
	}
	p2 := core.ProbeConfig{
		Name:     "slow-2",
		Contract: probes.SchemaCardV1,
		Cmd:      []string{"sh", "-c", `sleep 0.08; printf '{"schema":"abacus.card.v1","id":"c2","title":"C2","collected_at":"2026-12-29T00:00:00Z","blocks":[{"type":"badge","label":"ok"}]}'`},
	}
	p3 := core.ProbeConfig{
		Name:     "slow-3",
		Contract: probes.SchemaCardV1,
		Cmd:      []string{"sh", "-c", `sleep 0.08; printf '{"schema":"abacus.card.v1","id":"c3","title":"C3","collected_at":"2026-12-29T00:00:00Z","blocks":[{"type":"badge","label":"ok"}]}'`},
	}
	producer := buildCardsDeckProducer("nucbox", []core.ProbeConfig{p1, p2, p3}, nil, os.Getenv)
	start := time.Now()
	cards, err := producer(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("cards deck producer failed: %v", err)
	}
	if len(cards) != 3 || cards[0].ID != "c1" || cards[1].ID != "c2" || cards[2].ID != "c3" {
		t.Fatalf("unexpected cards order: %+v", cards)
	}
	if elapsed >= 220*time.Millisecond {
		t.Fatalf("expected concurrent execution (<220ms for 3x80ms), took %v", elapsed)
	}
}

func TestCheckProbeCompanionsRunsLookupsConcurrently(t *testing.T) {
	allEntered := make(chan struct{})
	var count int
	var mu sync.Mutex
	lookPath := func(name string) (string, error) {
		mu.Lock()
		count++
		if count == 4 {
			close(allEntered)
		}
		mu.Unlock()
		select {
		case <-allEntered:
		case <-time.After(2 * time.Second):
			return "", os.ErrNotExist
		}
		if name == "ccswap" || name == "ccusage" {
			return "/usr/local/bin/" + name, nil
		}
		return "", os.ErrNotExist
	}

	chk := checkProbeCompanions(lookPath)
	if chk.Status != core.StatusOK {
		t.Fatalf("expected StatusOK, got %v (%s)", chk.Status, chk.Detail)
	}
	if !strings.Contains(chk.Detail, "ccswap (preferred)") || !strings.Contains(chk.Detail, "ccusage") {
		t.Fatalf("unexpected detail: %s", chk.Detail)
	}
}
