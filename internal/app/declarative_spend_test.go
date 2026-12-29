package app

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

func TestFetchHubSpendAggregatesHealthyAndTracksUnreachable(t *testing.T) {
	costA := 12.50
	tokA := int64(150000)
	srvA := httptest.NewServer(probes.NewHostServer(probes.HostServerConfig{
		Host: "nucbox",
		SpendProducer: func(context.Context) (probes.SpendPayload, error) {
			return probes.SpendPayload{
				Schema:      probes.SchemaSpendV1,
				Host:        "nucbox",
				Currency:    "USD",
				CollectedAt: "2026-12-28T23:55:00Z",
				Entries: []probes.SpendEntry{
					{Provider: "claude", Period: "2026-12-28", CostUSD: &costA, Tokens: &probes.TokenUsage{Total: &tokA}},
				},
			}, nil
		},
	}).Handler())
	defer srvA.Close()

	costB := 7.25
	tokB := int64(80000)
	srvB := httptest.NewServer(probes.NewHostServer(probes.HostServerConfig{
		Host: "hetzner-5",
		SpendProducer: func(context.Context) (probes.SpendPayload, error) {
			return probes.SpendPayload{
				Schema:      probes.SchemaSpendV1,
				Host:        "hetzner-5",
				Currency:    "USD",
				CollectedAt: "2026-12-28T23:55:00Z",
				Entries:     []probes.SpendEntry{},
				Totals:      &probes.SpendTotals{Period: "today", CostUSD: &costB, Tokens: &probes.TokenUsage{Total: &tokB}},
			}, nil
		},
	}).Handler())
	defer srvB.Close()

	srvDown := httptest.NewServer(probes.NewHostServer(probes.HostServerConfig{}).Handler())
	srvDown.Close()

	cfg := core.DeclarativeConfig{
		Version: 1,
		Hub: core.HubConfig{
			Hosts: []core.HostConfig{
				{Name: "nucbox", URL: srvA.URL},
				{Name: "hetzner-5", URL: srvB.URL},
				{Name: "offline-box", URL: srvDown.URL},
			},
		},
	}
	hosts := BuildHubSpendHosts(cfg, Env{})
	if len(hosts) != 3 {
		t.Fatalf("len(hosts) = %d, want 3", len(hosts))
	}

	got := FetchHubSpend(context.Background(), hosts)
	if got.TotalUSD != 19.75 {
		t.Fatalf("TotalUSD = %v, want 19.75", got.TotalUSD)
	}
	if got.TotalTokens != 230000 {
		t.Fatalf("TotalTokens = %d, want 230000", got.TotalTokens)
	}
	if len(got.Hosts) != 2 || got.Hosts[0].Host != "hetzner-5" || got.Hosts[1].Host != "nucbox" {
		t.Fatalf("Hosts = %+v, want [hetzner-5 nucbox]", got.Hosts)
	}
	if len(got.Unreachable) != 1 || got.Unreachable[0] != "offline-box" {
		t.Fatalf("Unreachable = %v, want [offline-box]", got.Unreachable)
	}

	fleetCard := got.Card("2026-12-28T23:55:00Z")
	if err := fleetCard.Validate(); err != nil {
		t.Fatalf("HubSpendSummary.Card invalid: %v", err)
	}
	if fleetCard.ID != "fleet-spend" || len(fleetCard.Blocks) < 4 {
		t.Fatalf("unexpected fleetCard: %+v", fleetCard)
	}

	cards := FetchHubSpendCards(context.Background(), hosts)
	if len(cards) != 2 || cards[0].Host != "hetzner-5" || cards[1].Host != "nucbox" {
		t.Fatalf("FetchHubSpendCards = %+v, want 2 cards [hetzner-5, nucbox]", cards)
	}

	spendMap := FormatHostSpendMap(got)
	if spendMap["nucbox"] != "$12.50 · 150.0K" || spendMap["hetzner-5"] != "$7.25 · 80.0K" {
		t.Fatalf("FormatHostSpendMap = %+v", spendMap)
	}
}
