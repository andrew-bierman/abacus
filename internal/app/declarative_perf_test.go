package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

func TestDeclarativeQuotaPollsHTTPProbesAndHubHostsConcurrently(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	probeArrived := make(chan struct{})
	hubArrived := make(chan struct{})

	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(probeArrived)
		select {
		case <-hubArrived:
		case <-time.After(2 * time.Second):
			http.Error(w, "hub poll did not overlap with probe poll", http.StatusGatewayTimeout)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{
			"schema": "abacus.quota.v1",
			"probe": "p1",
			"host": "probe-host",
			"collected_at": %q,
			"entries": [{"provider":"claude","account":"probe-acct","updated_at":%q,"windows":[{"name":"5h","window_minutes":300,"used_pct":25}]}]
		}`, now, now)
	}))
	defer probeSrv.Close()

	hubSrv := httptest.NewServer(probes.NewHostServer(probes.HostServerConfig{
		Host: "hub-host",
		QuotaProducer: func(context.Context) (probes.QuotaPayload, error) {
			close(hubArrived)
			select {
			case <-probeArrived:
			case <-time.After(2 * time.Second):
				return probes.QuotaPayload{}, fmt.Errorf("probe poll did not overlap with hub poll")
			}
			used := 40.0
			return probes.QuotaPayload{
				Schema:      probes.SchemaQuotaV1,
				Host:        "hub-host",
				CollectedAt: now,
				Entries: []probes.QuotaEntry{{
					Provider:  "codex",
					Account:   "hub-acct",
					UpdatedAt: now,
					Windows:   []probes.QuotaWindow{{Name: "5h", WindowMinutes: 300, UsedPct: &used}},
				}},
			}, nil
		},
	}).Handler())
	defer hubSrv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	toml := fmt.Sprintf(`
version = 1

[[probes]]
name = "p1"
contract = "abacus.quota.v1"
url = %q

[hub]
[[hub.hosts]]
name = "hub-host"
url = %q
`, probeSrv.URL, hubSrv.URL)
	if err := os.WriteFile(cfgPath, []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	e := env(t, nil)
	entries := Build(cli.Options{ConfigFile: cfgPath}, e).Detect(context.Background())
	rep := core.ReadAgents(context.Background(), entries)
	if len(rep.RateLimits) != 2 {
		t.Fatalf("expected 2 merged rate limits from overlapped polls, got %+v", rep.RateLimits)
	}
}

func TestMergeRateLimitsAndFetchHubCardsLazyTimestampDedup(t *testing.T) {
	t.Parallel()
	pOld := 20.0
	pNew := 80.0
	merged := mergeRateLimits(
		[]core.RateLimit{
			{Harness: "Claude", Account: "Work", FiveHourPct: &pOld, UpdatedAt: "2026-12-28T10:00:00Z"},
			{Harness: "codex", Account: "personal", FiveHourPct: &pOld, UpdatedAt: "not-a-timestamp"},
		},
		[]core.RateLimit{
			{Harness: "claude", Account: "work", FiveHourPct: &pNew, UpdatedAt: "2026-12-28T12:00:00Z"},
		},
	)
	if len(merged) != 2 {
		t.Fatalf("len(merged) = %d, want 2: %+v", len(merged), merged)
	}
	if merged[0].FiveHourPct == nil || *merged[0].FiveHourPct != 80.0 {
		t.Fatalf("expected newer claude/work reading (80.0), got %+v", merged[0])
	}

	// Single-host FetchHubCards + collision dedup keeps freshest CollectedAt.
	srv := httptest.NewServer(probes.NewHostServer(probes.HostServerConfig{
		Host: "box-1",
		CardsDeckProducer: func(context.Context) ([]probes.CardPayload, error) {
			return []probes.CardPayload{
				{Schema: probes.SchemaCardV1, ID: "status", Host: "box-1", Title: "Older", CollectedAt: "2026-12-28T10:00:00Z", Blocks: []probes.CardBlock{{Type: probes.BlockStat, Label: "A", Value: "1"}}},
				{Schema: probes.SchemaCardV1, ID: "status", Host: "BOX-1", Title: "Newer", CollectedAt: "2026-12-28T11:00:00Z", Blocks: []probes.CardBlock{{Type: probes.BlockStat, Label: "A", Value: "2"}}},
			}, nil
		},
	}).Handler())
	defer srv.Close()

	hosts := buildHubHostClients(core.DeclarativeConfig{
		Version: 1,
		Hub:     core.HubConfig{Hosts: []core.HostConfig{{Name: "box-1", URL: srv.URL}}},
	}, Env{})
	cards := FetchHubCards(context.Background(), hosts)
	if len(cards) != 1 || cards[0].Title != "Newer" {
		t.Fatalf("FetchHubCards dedup = %+v, want single Newer card", cards)
	}
}

func TestParseGitConfigGitHubRemoteStreamingEdgeCases(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config")
	content := "# comment\n; semicolon\n[core]\n\trepositoryformatversion = 0\n" +
		"[remote \"upstream\"]\n\turl = https://github.com/other/repo.git\n" +
		"[REMOTE \"ORIGIN\"]\n\tURL = git@github.com:octocat/hello-world.git\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	owner, repo, ok := parseGitConfigGitHubRemote(cfgPath)
	if !ok || owner != "octocat" || repo != "hello-world" {
		t.Fatalf("parseGitConfigGitHubRemote(origin) = (%q, %q, %v), want octocat/hello-world", owner, repo, ok)
	}

	// Without origin, first valid GitHub remote wins (even without trailing newline).
	cfgNoOrigin := filepath.Join(dir, "config-no-origin")
	if err := os.WriteFile(cfgNoOrigin, []byte("[remote \"fork\"]\n\turl = https://github.com/alice/tool"), 0o644); err != nil {
		t.Fatal(err)
	}
	owner, repo, ok = parseGitConfigGitHubRemote(cfgNoOrigin)
	if !ok || owner != "alice" || repo != "tool" {
		t.Fatalf("parseGitConfigGitHubRemote(no-origin) = (%q, %q, %v), want alice/tool", owner, repo, ok)
	}
}
