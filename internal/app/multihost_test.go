package app

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

func TestMultiHostFanOut_ResilientAndDeduplicated(t *testing.T) {
	t.Parallel()

	srvA := httptest.NewServer(probes.NewHostServer(probes.HostServerConfig{
		Host: "macmini",
		QuotaProducer: func(context.Context) (probes.QuotaPayload, error) {
			return probes.QuotaPayload{
				Schema:      probes.SchemaQuotaV1,
				Host:        "macmini",
				CollectedAt: "2026-12-29T01:40:00Z",
				Entries: []probes.QuotaEntry{
					{Provider: "claude", Account: "personal", UpdatedAt: "2026-12-29T01:39:00Z", Windows: []probes.QuotaWindow{{Name: "5h", UsedPct: ptrF(20)}}},
				},
			}, nil
		},
		TasksProducer: func(context.Context) (probes.TasksPayload, error) {
			return probes.TasksPayload{
				Schema:      probes.SchemaTasksV1,
				Host:        "macmini",
				CollectedAt: "2026-12-29T01:40:00Z",
				Entries: []probes.TaskEntry{
					{ID: "t-1", Title: "Mac task", Priority: ptrI(1), UpdatedAt: "2026-12-29T01:30:00Z"},
				},
			}, nil
		},
		SpendProducer: func(context.Context) (probes.SpendPayload, error) {
			return probes.SpendPayload{
				Schema:      probes.SchemaSpendV1,
				Host:        "macmini",
				Currency:    "USD",
				CollectedAt: "2026-12-29T01:40:00Z",
				Entries: []probes.SpendEntry{
					{Provider: "claude", Period: "2026-12-29", CostUSD: ptrF(4.25), Tokens: &probes.TokenUsage{Total: ptrI64(42000)}},
				},
			}, nil
		},
	}).Handler())
	defer srvA.Close()

	srvB := httptest.NewServer(probes.NewHostServer(probes.HostServerConfig{
		Host: "nucbox",
		QuotaProducer: func(context.Context) (probes.QuotaPayload, error) {
			return probes.QuotaPayload{
				Schema:      probes.SchemaQuotaV1,
				Host:        "nucbox",
				CollectedAt: "2026-12-29T01:41:00Z",
				Entries: []probes.QuotaEntry{
					// Fresher reading for same claude/personal account
					{Provider: "claude", Account: "personal", UpdatedAt: "2026-12-29T01:41:00Z", Windows: []probes.QuotaWindow{{Name: "5h", UsedPct: ptrF(35)}}},
					{Provider: "codex", Account: "work", UpdatedAt: "2026-12-29T01:41:00Z", Windows: []probes.QuotaWindow{{Name: "5h", UsedPct: ptrF(10)}}},
				},
			}, nil
		},
		TasksProducer: func(context.Context) (probes.TasksPayload, error) {
			return probes.TasksPayload{
				Schema:      probes.SchemaTasksV1,
				Host:        "nucbox",
				CollectedAt: "2026-12-29T01:41:00Z",
				Entries: []probes.TaskEntry{
					{ID: "t-2", Title: "Linux task", Priority: ptrI(0)},
				},
			}, nil
		},
	}).Handler())
	defer srvB.Close()

	// Closed server simulates partial host downtime.
	srvDown := httptest.NewServer(probes.NewHostServer(probes.HostServerConfig{}).Handler())
	srvDown.Close()

	cfg := core.DeclarativeConfig{
		Version: 1,
		Hub: core.HubConfig{
			Mode: "client",
			Hosts: []core.HostConfig{
				{Name: "macmini", URL: srvA.URL},
				{Name: "nucbox", URL: srvB.URL},
				{Name: "offline", URL: srvDown.URL},
			},
		},
	}

	hosts := buildHubHostClients(cfg, Env{})
	if len(hosts) != 3 {
		t.Fatalf("expected 3 host clients, got %d", len(hosts))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Rate limits: deduplicated (fresher nucbox reading 35% wins for claude/personal) + codex/work.
	limits := FetchHubRateLimits(ctx, hosts)
	if len(limits) != 2 {
		t.Fatalf("expected 2 deduplicated limits, got %+v", limits)
	}
	if limits[0].Harness != "claude" || *limits[0].FiveHourPct != 35 {
		t.Fatalf("expected fresher claude/personal=35%%, got %+v", limits[0])
	}

	// Tasks: merges healthy hosts and records offline host in Unread.
	snap := FetchHubTasks(ctx, hosts)
	if len(snap.Issues) != 2 || len(snap.Unread) != 1 || snap.Unread[0] != "offline" {
		t.Fatalf("unexpected tasks fanout: issues=%+v unread=%v", snap.Issues, snap.Unread)
	}
	if snap.Issues[0].ID != "t-2" || snap.Issues[1].ID != "t-1" {
		t.Fatalf("expected priority-sorted issues [t-2, t-1], got %+v", snap.Issues)
	}

	// Cards: returns 2 cards from healthy hosts, skipping offline host.
	cards := FetchHubCards(ctx, hosts)
	if len(cards) != 2 {
		t.Fatalf("expected 2 cards from healthy hosts, got %d", len(cards))
	}

	// BuildHubFeeds returns nil when no [[hub.hosts]] are configured or in Demo mode.
	if got := BuildHubFeeds(cli.Options{Demo: true}, Env{}); got != nil {
		t.Fatalf("expected nil HubFeeds in Demo mode, got %+v", got)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf("version = 1\n\n[[hub.hosts]]\nname = \"macmini\"\nurl = %q\n", srvA.URL)), 0o600); err != nil {
		t.Fatal(err)
	}
	feeds := BuildHubFeeds(cli.Options{ConfigFile: cfgPath}, Env{})
	if feeds == nil || feeds.ReadTasks == nil || feeds.ReadCards == nil {
		t.Fatalf("expected non-nil HubFeeds, got %+v", feeds)
	}
	if gotTasks := feeds.ReadTasks(ctx); len(gotTasks.Issues) != 1 || gotTasks.Issues[0].ID != "t-1" {
		t.Fatalf("unexpected HubFeeds.ReadTasks: %+v", gotTasks)
	}
	if gotCards := feeds.ReadCards(ctx); len(gotCards) != 1 || gotCards[0].Host != "macmini" {
		t.Fatalf("unexpected HubFeeds.ReadCards: %+v", gotCards)
	}
	if gotSpend := feeds.ReadHostSpend(ctx); gotSpend["macmini"] == "" {
		t.Fatalf("unexpected HubFeeds.ReadHostSpend: %+v", gotSpend)
	}
}

func ptrF(v float64) *float64 { return &v }
func ptrI(v int) *int         { return &v }
func ptrI64(v int64) *int64   { return &v }
