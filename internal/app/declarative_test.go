package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func TestDeclarativeConfigWiresLocalTasksAndRespectsFlagPrecedence(t *testing.T) {
	tasksDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tasksDir, "tasks.json"), []byte(`[
		{"id":"CFG-1","title":"Configured local task","status":"open","priority":1}
	]`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	toml := fmt.Sprintf(`
version = 1

[[tasks.localtasks]]
name = "configured"
path = %q
kind = "json"
`, tasksDir)
	if err := os.WriteFile(cfgPath, []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	// Default DeclarativeConfigPath loads config.toml automatically when present.
	e := env(t, nil)
	e.DeclarativeConfigPath = cfgPath
	prov := core.ResolveProviders(Build(cli.Options{}, e).Detect(context.Background()))
	if prov.Source == nil {
		t.Fatal("expected config.toml [[tasks.localtasks]] to wire TaskSource")
	}
	snap, err := prov.Source.Snapshot(context.Background())
	if err != nil || len(snap.Issues) != 1 || snap.Issues[0].ID != "CFG-1" {
		t.Fatalf("config.toml localtasks snapshot = (%+v, %v), want CFG-1", snap.Issues, err)
	}

	// Explicit --repo flag still wins over config.toml [[tasks.localtasks]].
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"number":99,"title":"Flag wins","state":"open","created_at":"2026-12-28T10:00:00Z","updated_at":"2026-12-28T10:00:00Z"}]`))
	}))
	defer ghSrv.Close()

	eFlag := env(t, map[string]string{"ABACUS_GITHUB_BASE_URL": ghSrv.URL})
	eFlag.DeclarativeConfigPath = cfgPath
	provFlag := core.ResolveProviders(Build(cli.Options{Repo: "octocat/hello-world"}, eFlag).Detect(context.Background()))
	snapFlag, err := provFlag.Source.Snapshot(context.Background())
	if err != nil || len(snapFlag.Issues) != 1 || snapFlag.Issues[0].ID != "#99" {
		t.Fatalf("--repo must win over config.toml: (%+v, %v)", snapFlag.Issues, err)
	}
}

func TestDeclarativeConfigWiresGitHubTasksViaCLIConfigFlag(t *testing.T) {
	var sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"number":42,"title":"Declarative GitHub issue","state":"open","labels":[{"name":"P0"}],"created_at":"2026-12-28T10:00:00Z","updated_at":"2026-12-28T12:00:00Z"}
		]`))
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	toml := `
version = 1

[[tasks.github]]
name = "upstream"
repo = "octocat/hello-world"
token_env = "MY_GH_PAT"
include_closed = true
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	e := env(t, map[string]string{
		"ABACUS_GITHUB_BASE_URL": srv.URL,
		"MY_GH_PAT":              "tok_test_123",
	})
	var out, errOut bytes.Buffer
	code := cli.Run([]string{"tasks", "list", "--config", cfgPath, "--json"}, cli.Deps{
		Out: &out, Err: &errOut,
		Build: func(o cli.Options) *core.Registry { return Build(o, e) },
	})
	if code != core.ExitOK {
		t.Fatalf("tasks list --config exit %d: stderr=%q stdout=%q", code, errOut.String(), out.String())
	}
	if sawAuth != "Bearer tok_test_123" {
		t.Errorf("Authorization header = %q, want Bearer tok_test_123", sawAuth)
	}
	var rep core.TaskListReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(rep.Rows) != 1 || rep.Rows[0].ID != "#42" {
		t.Fatalf("rows = %+v, want #42", rep.Rows)
	}
}

func TestDeclarativeConfigWiresHTTPProbesIntoQuotaRateLimitsWithCacheAndPartialFailure(t *testing.T) {
	var hits atomic.Int32
	var sawBearer string
	now := time.Now().UTC().Format(time.RFC3339)

	healthySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		sawBearer = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{
			"schema": "abacus.quota.v1",
			"probe": "macmini-cswap",
			"host": "macmini-andrew",
			"collected_at": %q,
			"ttl_seconds": 120,
			"entries": [{
				"provider": "claude",
				"account": "work",
				"plan": "max",
				"updated_at": %q,
				"windows": [
					{"name": "5h", "window_minutes": 300, "used_pct": 38.5, "pace": {"expected_pct": 30.0, "ahead_of_pace": true}},
					{"name": "7d", "window_minutes": 10080, "used_pct": 54.0}
				]
			}]
		}`, now, now)
	}))
	defer healthySrv.Close()

	failingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer failingSrv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	toml := fmt.Sprintf(`
version = 1

[[probes]]
name = "broken-host"
contract = "abacus.quota.v1"
url = %q
ttl = 60

[[probes]]
name = "macmini"
contract = "abacus.quota.v1"
url = %q
bearer_token_env = "PROBE_SECRET"
ttl = 120
`, failingSrv.URL, healthySrv.URL)
	if err := os.WriteFile(cfgPath, []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	e := env(t, map[string]string{"PROBE_SECRET": "probe_tok_xyz"})
	entries := Build(cli.Options{ConfigFile: cfgPath}, e).Detect(context.Background())

	// First read fetches from healthy HTTP probe despite failing peer.
	rep1 := core.ReadAgents(context.Background(), entries)
	if sawBearer != "Bearer probe_tok_xyz" {
		t.Errorf("probe Authorization = %q, want Bearer probe_tok_xyz", sawBearer)
	}
	if len(rep1.RateLimits) != 1 {
		t.Fatalf("got %d rate limits, want 1: %+v", len(rep1.RateLimits), rep1.RateLimits)
	}
	rl := rep1.RateLimits[0]
	if rl.Harness != "claude" || rl.Account != "work" || rl.SourceHost != "macmini-andrew" {
		t.Errorf("unexpected rate limit identity: %+v", rl)
	}
	if rl.FiveHourPct == nil || *rl.FiveHourPct != 38.5 || rl.SevenDayPct == nil || *rl.SevenDayPct != 54.0 {
		t.Errorf("unexpected window pcts: 5h=%v 7d=%v", rl.FiveHourPct, rl.SevenDayPct)
	}
	if rl.FiveHourAheadOfPace == nil || !*rl.FiveHourAheadOfPace {
		t.Errorf("expected pace projection ahead_of_pace=true: %+v", rl)
	}

	// Second read hits HTTPFetcher TTL cache (still 1 HTTP request).
	rep2 := core.ReadAgents(context.Background(), entries)
	if len(rep2.RateLimits) != 1 || hits.Load() != 1 {
		t.Errorf("expected cached second read (hits=%d, limits=%d)", hits.Load(), len(rep2.RateLimits))
	}
}

func TestDeclarativeConfigMissingDefaultIsSilentAndInvalidExplicitWarns(t *testing.T) {
	var warns []string
	e := env(t, nil)
	e.DeclarativeConfigPath = filepath.Join(t.TempDir(), "does-not-exist.toml")
	e.Warn = func(s string) { warns = append(warns, s) }
	_ = Build(cli.Options{}, e)
	if len(warns) != 0 {
		t.Errorf("missing default config.toml should not warn, got %v", warns)
	}

	badPath := filepath.Join(t.TempDir(), "bad.toml")
	if err := os.WriteFile(badPath, []byte("version = 99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = Build(cli.Options{ConfigFile: badPath}, e)
	if len(warns) == 0 || !strings.Contains(warns[0], "config.toml") {
		t.Errorf("expected warning for invalid --config file, got %v", warns)
	}
}

func TestBuildHTTPProbeFetchersResolvesPresets(t *testing.T) {
	cfg := core.DeclarativeConfig{
		Version: 1,
		Probes: []core.ProbeConfig{
			{Name: "spend-http", Preset: "ccusage", URL: "https://example.com/spend"},
			{Name: "quota-http", Preset: "codexbar", URL: "https://example.com/quota"},
		},
	}
	fetchers := buildHTTPProbeFetchers(cfg, env(t, nil))
	if len(fetchers) != 1 || fetchers[0].name != "quota-http" {
		t.Fatalf("expected only quota-http fetcher (ccusage resolves to spend), got %+v", fetchers)
	}
}
