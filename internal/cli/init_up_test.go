package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
	"github.com/andrew-bierman/abacus/internal/probes"
)

var abacusBinOnce sync.Once

var abacusBin string

// testAbacusBinary builds ./cmd/abacus once, so init tests can run the
// real `adapter tailscale` subprocess discovery uses.
func testAbacusBinary(t *testing.T) string {
	t.Helper()
	abacusBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "abacus-test-bin-*")
		if err != nil {
			t.Fatal(err)
		}
		abacusBin = filepath.Join(dir, "abacus")
		if out, err := exec.Command("go", "build", "-o", abacusBin, "../../cmd/abacus").CombinedOutput(); err != nil {
			t.Fatalf("build abacus: %v\n%s", err, out)
		}
	})
	return abacusBin
}

func TestInitCommand_DryRunAndYes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "config.toml")

	// Mock LookPath detecting git, cswap, and ccusage.
	opts := initOptions{
		LookPath: func(name string) (string, error) {
			switch name {
			case "git", "cswap", "ccusage":
				return "/usr/local/bin/" + name, nil
			default:
				return "", os.ErrNotExist
			}
		},
		Cwd: func() (string, error) { return dir, nil },
	}

	var out, errOut bytes.Buffer
	code := runInitWith([]string{"--dry-run", "--out", outPath}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts)
	if code != core.ExitOK {
		t.Fatalf("dry-run code=%d err=%q", code, errOut.String())
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatal("dry-run should not write config.toml")
	}
	if !strings.Contains(out.String(), "cswap-quota") || !strings.Contains(out.String(), "ccusage-spend") {
		t.Fatalf("expected detected probes in dry-run output: %q", out.String())
	}

	// --yes writes a valid version = 1 config.toml
	out.Reset()
	errOut.Reset()
	code = runInitWith([]string{"--yes", "--out", outPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts)
	if code != core.ExitOK {
		t.Fatalf("--yes code=%d err=%q", code, errOut.String())
	}
	var res struct {
		Written bool `json:"written"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || !res.Written {
		t.Fatalf("unexpected json output: %q (%v)", out.String(), err)
	}
	if _, err := core.LoadDeclarativeConfig(outPath); err != nil {
		t.Fatalf("written config failed validation: %v", err)
	}

	// Interactive cancel writes nothing
	cancelPath := filepath.Join(dir, "cancel.toml")
	out.Reset()
	code = runInitWith([]string{"--out", cancelPath}, Deps{
		In:      strings.NewReader("n\n"),
		Out:     &out,
		Err:     &errOut,
		Version: "t",
	}, opts)
	if code != core.ExitOK {
		t.Fatalf("cancel code=%d", code)
	}
	if _, err := os.Stat(cancelPath); !os.IsNotExist(err) {
		t.Fatal("canceled init should not write file")
	}
}

func TestInitCommand_TailscaleAndMarkdownDiscovery(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "TASKS.md"), []byte("- [ ] [P1] Ship onboarding\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "config.toml")
	opts := initOptions{
		LookPath: func(name string) (string, error) {
			if name == "tailscale" || name == "git" {
				return "/usr/bin/" + name, nil
			}
			return "", os.ErrNotExist
		},
		Cwd: func() (string, error) { return dir, nil },
		TailscaleStatus: func(context.Context) ([]byte, error) {
			return []byte(`{
				"Self": {"DNSName": "nucbox.tailnet.ts.net."},
				"Peer": {
					"p1": {"HostName": "macmini", "DNSName": "macmini.tailnet.ts.net.", "Online": true, "OS": "macOS"},
					"p2": {"HostName": "offline-box", "DNSName": "offline.tailnet.ts.net.", "Online": false, "OS": "linux"},
					"p3": {"HostName": "hetzner-5", "DNSName": "hetzner-5.tailnet.ts.net.", "Online": true, "OS": "linux"}
				}
			}`), nil
		},
		SelfArgv: []string{testAbacusBinary(t)},
	}

	var out, errOut bytes.Buffer
	code := runInitWith([]string{"--tailscale", "--yes", "--out", outPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts)
	if code != core.ExitOK {
		t.Fatalf("tailscale init code=%d err=%q", code, errOut.String())
	}
	cfg, err := core.LoadDeclarativeConfig(outPath)
	if err != nil {
		t.Fatalf("LoadDeclarativeConfig failed: %v", err)
	}
	if cfg.Hub.Mode != "hub" || cfg.Hub.Listen != "0.0.0.0:8443" {
		t.Fatalf("expected hub mode/listen, got %+v", cfg.Hub)
	}
	if len(cfg.Hub.Hosts) != 2 || cfg.Hub.Hosts[0].Name != "hetzner-5" || cfg.Hub.Hosts[1].Name != "macmini" {
		t.Fatalf("expected 2 online tailscale peers [hetzner-5, macmini], got %+v", cfg.Hub.Hosts)
	}
	if len(cfg.Tasks.LocalTasks) != 1 || cfg.Tasks.LocalTasks[0].Kind != "markdown" {
		t.Fatalf("expected markdown localtasks entry, got %+v", cfg.Tasks.LocalTasks)
	}
}

func TestUpCommand_OnceJSONAndQR(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := "version = 1\n[hub]\nmode = \"hub\"\nlisten = \"127.0.0.1:0\"\ntoken_env = \"ABACUS_TEST_TOKEN\"\n"
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := Run([]string{"up", "--config", cfgPath, "--once", "--json"}, Deps{
		Out:     &out,
		Err:     &errOut,
		Version: "t",
		Getenv: func(k string) string {
			if k == "ABACUS_TEST_TOKEN" {
				return "tok-123"
			}
			return ""
		},
	})
	if code != core.ExitOK {
		t.Fatalf("up --once --json code=%d err=%q", code, errOut.String())
	}
	var payload struct {
		URL      string `json:"url"`
		AuthSet  bool   `json:"auth_set"`
		TokenEnv string `json:"token_env"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode up json: %v (%q)", err, out.String())
	}
	if !strings.HasPrefix(payload.URL, "http://127.0.0.1:") || !payload.AuthSet || payload.TokenEnv != "ABACUS_TEST_TOKEN" {
		t.Fatalf("unexpected up payload: %+v", payload)
	}

	// Text mode prints QR code
	out.Reset()
	errOut.Reset()
	code = Run([]string{"up", "--config", cfgPath, "--once"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "Scan to pair host:") {
		t.Fatalf("up text mode failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestTUIHelpListsFactoryAndCardsAndValidTab(t *testing.T) {
	var out, errOut strings.Builder
	code := Run([]string{"tui", "--help"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK {
		t.Fatalf("tui --help exit=%d err=%q", code, errOut.String())
	}
	combined := out.String() + errOut.String()
	if !strings.Contains(combined, "factory") || !strings.Contains(combined, "cards") {
		t.Fatalf("tui --help --tab should list factory and cards, got:\n%s", combined)
	}
	if !core.ValidTab("factory") || !core.ValidTab("cards") {
		t.Fatalf("expected ValidTab to accept factory and cards")
	}
}

func TestBuildTasksProducerServesLocalTasks(t *testing.T) {
	dir := t.TempDir()
	tasksFile := filepath.Join(dir, "tasks.json")
	if err := os.WriteFile(tasksFile, []byte(`[{"id":"lt-1","title":"Wire up /tasks","status":"in_progress","priority":1}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	producer := buildTasksProducer("nucbox", nil, nil, []core.LocalTaskSourceConfig{{Path: tasksFile}}, os.Getenv)
	if producer == nil {
		t.Fatal("expected non-nil tasks producer")
	}
	payload, err := producer(context.Background())
	if err != nil {
		t.Fatalf("tasks producer failed: %v", err)
	}
	if payload.Schema != probes.SchemaTasksV1 || len(payload.Entries) != 1 || payload.Entries[0].ID != "lt-1" {
		t.Fatalf("unexpected tasks payload: %+v", payload)
	}
}

func TestUpCommand_WarnsOnUnsetTokenEnvAndCollectsProbesConcurrently(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := "version = 1\n[hub]\nmode = \"hub\"\nlisten = \"127.0.0.1:0\"\ntoken_env = \"ABACUS_MISSING_TOKEN\"\n"
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := Run([]string{"up", "--config", cfgPath, "--once", "--no-qr"}, Deps{
		Out:     &out,
		Err:     &errOut,
		Version: "t",
		Getenv:  func(string) string { return "" },
	})
	if code != core.ExitOK {
		t.Fatalf("up --once code=%d err=%q", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "ABACUS_MISSING_TOKEN") || !strings.Contains(errOut.String(), "without bearer auth") {
		t.Fatalf("expected unset token_env warning in stderr, got %q", errOut.String())
	}

	// Verify buildQuotaProducer collects multiple probes concurrently in deterministic order.
	p1 := core.ProbeConfig{
		Name:     "p1",
		Contract: probes.SchemaQuotaV1,
		Cmd:      []string{"sh", "-c", `printf '{"schema":"abacus.quota.v1","collected_at":"2026-12-29T00:00:00Z","entries":[{"provider":"claude","account":"a1","windows":[{"name":"5h","used_pct":10}]}]}'`},
	}
	p2 := core.ProbeConfig{
		Name:     "p2",
		Contract: probes.SchemaQuotaV1,
		Cmd:      []string{"sh", "-c", `printf '{"schema":"abacus.quota.v1","collected_at":"2026-12-29T00:00:00Z","entries":[{"provider":"codex","account":"a2","windows":[{"name":"5h","used_pct":20}]}]}'`},
	}
	prod := buildQuotaProducer("nucbox", []core.ProbeConfig{p1, p2}, nil, os.Getenv)
	q, err := prod(context.Background())
	if err != nil || len(q.Entries) != 2 || q.Entries[0].Account != "a1" || q.Entries[1].Account != "a2" {
		t.Fatalf("unexpected concurrent quota entries: (%+v, %v)", q.Entries, err)
	}
}

func TestInitCommand_JoinMergesIntoExistingConfigAndProbesHealthz(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	dir := t.TempDir()
	outPath := filepath.Join(dir, "config.toml")
	existing := `version = 1

[hub]
mode = "local"
listen = "127.0.0.1:8443"
token_env = "ABACUS_HOST_TOKEN"

[[tasks.localtasks]]
name = "work"
path = "` + dir + `"
kind = "tickets"

[[probes]]
name = "cswap-quota"
preset = "cswap"
contract = "abacus.quota.v1"
cmd = ["cswap", "status", "--json"]
ttl = 60
`
	if err := os.WriteFile(outPath, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := initOptions{
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Cwd:      func() (string, error) { return dir, nil },
	}

	joinURL := srv.URL + "?host=macmini&token_env=ABACUS_MACMINI_TOKEN"
	var out, errOut bytes.Buffer
	code := runInitWith([]string{"--join", joinURL, "--yes", "--out", outPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts)
	if code != core.ExitOK {
		t.Fatalf("join code=%d err=%q", code, errOut.String())
	}
	var res struct {
		Written      bool               `json:"written"`
		Merged       bool               `json:"merged"`
		AddedHosts   int                `json:"added_hosts"`
		UpdatedHosts int                `json:"updated_hosts"`
		JoinedHost   *joinedHostSummary `json:"joined_host"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("decode join json: %v (%q)", err, out.String())
	}
	if !res.Written || !res.Merged || res.AddedHosts != 1 || res.JoinedHost == nil || !res.JoinedHost.Reachable {
		t.Fatalf("unexpected join report: %+v", res)
	}

	cfg, err := core.LoadDeclarativeConfig(outPath)
	if err != nil {
		t.Fatalf("merged config failed validation: %v", err)
	}
	if cfg.Hub.Mode != "hub" {
		t.Fatalf("expected mode upgraded to hub, got %q", cfg.Hub.Mode)
	}
	if len(cfg.Hub.Hosts) != 1 || cfg.Hub.Hosts[0].Name != "macmini" || cfg.Hub.Hosts[0].URL != srv.URL || cfg.Hub.Hosts[0].BearerTokenEnv != "ABACUS_MACMINI_TOKEN" {
		t.Fatalf("unexpected merged hosts: %+v", cfg.Hub.Hosts)
	}
	if len(cfg.Tasks.LocalTasks) != 1 || len(cfg.Probes) != 1 || cfg.Probes[0].Name != "cswap-quota" {
		t.Fatalf("merge clobbered existing tasks/probes: tasks=%+v probes=%+v", cfg.Tasks.LocalTasks, cfg.Probes)
	}

	// Joining the same host again updates in place without duplicating.
	out.Reset()
	errOut.Reset()
	code = runInitWith([]string{"--join", srv.URL, "--host", "macmini", "--token-env", "UPDATED_TOKEN", "--yes", "--out", outPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts)
	if code != core.ExitOK {
		t.Fatalf("second join code=%d err=%q", code, errOut.String())
	}
	cfg, err = core.LoadDeclarativeConfig(outPath)
	if err != nil || len(cfg.Hub.Hosts) != 1 || cfg.Hub.Hosts[0].BearerTokenEnv != "UPDATED_TOKEN" {
		t.Fatalf("expected in-place host update, got hosts=%+v err=%v", cfg.Hub.Hosts, err)
	}

	// Reject unsafe pairing URLs and raw secret token_env values.
	for _, bad := range []string{
		"http://user:secret@macmini.ts.net:8443",
		"file:///etc/passwd",
		"http://macmini.ts.net:8443?token_env=not-valid-env!",
		"http://macmini.ts.net:8443?token_env=GITHUB_TOKEN",
	} {
		out.Reset()
		errOut.Reset()
		if got := runInitWith([]string{"--join", bad, "--yes", "--out", outPath}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts); got != core.ExitUsage {
			t.Fatalf("expected ExitUsage for bad join URL %q, got %d", bad, got)
		}
	}
}

func TestInitCommand_TailscaleMobileFilterProbeReachableOnlyAndMerge(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "config.toml")

	tsJSON := []byte(`{
		"Self": {"DNSName": "nucbox.tailnet.ts.net."},
		"Peer": {
			"p1": {"HostName": "macmini", "DNSName": "macmini.tailnet.ts.net.", "Online": true, "OS": "macOS"},
			"p2": {"HostName": "hetzner-5", "DNSName": "hetzner-5.tailnet.ts.net.", "Online": true, "OS": "linux"},
			"p3": {"HostName": "andrew-iphone", "DNSName": "iphone.tailnet.ts.net.", "Online": true, "OS": "iOS"},
			"p4": {"HostName": "tablet", "DNSName": "tablet.tailnet.ts.net.", "Online": true, "OS": "android"},
			"p5": {"HostName": "ip-worker", "DNSName": "", "TailscaleIPs": ["100.64.2.9"], "Online": true, "OS": "linux"}
		}
	}`)

	opts := initOptions{
		LookPath: func(name string) (string, error) {
			if name == "tailscale" {
				return "/usr/bin/tailscale", nil
			}
			return "", os.ErrNotExist
		},
		Cwd:             func() (string, error) { return dir, nil },
		TailscaleStatus: func(context.Context) ([]byte, error) { return tsJSON, nil },
		SelfArgv:        []string{testAbacusBinary(t)},
		ProbeHealth: func(_ context.Context, baseURL string) (bool, time.Duration) {
			if baseURL == "http://macmini.tailnet.ts.net:8443" {
				return true, 12 * time.Millisecond
			}
			return false, 0
		},
	}

	var out, errOut bytes.Buffer
	code := runInitWith([]string{"--tailscale", "--probe-peers", "--reachable-only", "--yes", "--out", outPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts)
	if code != core.ExitOK {
		t.Fatalf("tailscale probe code=%d err=%q", code, errOut.String())
	}
	var res struct {
		Written           bool            `json:"written"`
		SkippedMobile     int             `json:"skipped_mobile"`
		TailscalePeers    []tailscalePeer `json:"tailscale_peers"`
		BootstrapCommands []string        `json:"bootstrap_commands"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("decode json: %v (%q)", err, out.String())
	}
	if !res.Written || res.SkippedMobile != 2 {
		t.Fatalf("expected written=true and skipped_mobile=2, got %+v", res)
	}
	if len(res.TailscalePeers) != 3 {
		t.Fatalf("expected 3 non-mobile compute peers [hetzner-5, ip-worker, macmini], got %+v", res.TailscalePeers)
	}
	if len(res.BootstrapCommands) != 2 {
		t.Fatalf("expected 2 bootstrap commands for unreachable compute peers, got %+v", res.BootstrapCommands)
	}

	cfg, err := core.LoadDeclarativeConfig(outPath)
	if err != nil {
		t.Fatalf("LoadDeclarativeConfig failed: %v", err)
	}
	if len(cfg.Hub.Hosts) != 1 || cfg.Hub.Hosts[0].Name != "macmini" || cfg.Hub.Hosts[0].URL != "http://macmini.tailnet.ts.net:8443" {
		t.Fatalf("--reachable-only should keep only reachable macmini on probed http URL, got %+v", cfg.Hub.Hosts)
	}

	// Running with --tailscale --merge --include-mobile adds the remaining peers without wiping macmini.
	out.Reset()
	errOut.Reset()
	code = runInitWith([]string{"--tailscale", "--include-mobile", "--merge", "--yes", "--out", outPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts)
	if code != core.ExitOK {
		t.Fatalf("tailscale merge code=%d err=%q", code, errOut.String())
	}
	cfg, err = core.LoadDeclarativeConfig(outPath)
	if err != nil {
		t.Fatalf("merged config invalid: %v", err)
	}
	if len(cfg.Hub.Hosts) != 5 {
		t.Fatalf("expected all 5 peers after --include-mobile --merge, got %d: %+v", len(cfg.Hub.Hosts), cfg.Hub.Hosts)
	}
	// The unprobed merge keeps the probed URL of the host already there.
	if cfg.Hub.Hosts[0].Name != "macmini" || cfg.Hub.Hosts[0].URL != "http://macmini.tailnet.ts.net:8443" {
		t.Fatalf("merge replaced a configured host: %+v", cfg.Hub.Hosts[0])
	}
}

func TestUpCommand_EmitsJoinCommandRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := "version = 1\n[hub]\nmode = \"hub\"\nlisten = \"127.0.0.1:0\"\ntoken_env = \"ABACUS_TEST_TOKEN\"\n"
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := Run([]string{"up", "--config", cfgPath, "--once", "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK {
		t.Fatalf("up json code=%d err=%q", code, errOut.String())
	}
	var payload struct {
		URL         string `json:"url"`
		JoinCommand string `json:"join_command"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode up json: %v", err)
	}
	if !strings.Contains(payload.JoinCommand, "init --join '") || !strings.Contains(payload.JoinCommand, "token_env=ABACUS_TEST_TOKEN") {
		t.Fatalf("unexpected join_command: %q", payload.JoinCommand)
	}

	// Extract quoted URL from join_command and verify parseJoinHost round-trips cleanly.
	start := strings.Index(payload.JoinCommand, "'")
	end := strings.LastIndex(payload.JoinCommand, "'")
	if start < 0 || end <= start {
		t.Fatalf("join_command missing quoted URL: %q", payload.JoinCommand)
	}
	joined, err := parseJoinHost(payload.JoinCommand[start+1:end], "", "")
	if err != nil {
		t.Fatalf("parseJoinHost round-trip failed: %v", err)
	}
	if joined.URL != payload.URL || joined.BearerTokenEnv != "ABACUS_TEST_TOKEN" {
		t.Fatalf("round-trip mismatch: got %+v want url=%q", joined, payload.URL)
	}

	// Text mode also surfaces Join from hub hint.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"up", "--config", cfgPath, "--once", "--no-qr"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "Join from hub:") {
		t.Fatalf("expected Join from hub hint in text mode, got code=%d out=%q", code, out.String())
	}
}

func TestUpCommand_FactoryProducerAndEndpoints(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := "version = 1\n[hub]\nmode = \"hub\"\nlisten = \"127.0.0.1:0\"\n"
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := Run([]string{"up", "--config", cfgPath, "--once", "--json"}, Deps{
		Out:     &out,
		Err:     &errOut,
		Version: "t",
	})
	if code != core.ExitOK {
		t.Fatalf("up --once --json code=%d err=%q", code, errOut.String())
	}
	var payload struct {
		Endpoints []string `json:"endpoints"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode up json: %v", err)
	}
	joined := strings.Join(payload.Endpoints, ",")
	if !strings.Contains(joined, "/factory") || !strings.Contains(joined, "/pair") {
		t.Fatalf("expected /factory and /pair in endpoints, got %v", payload.Endpoints)
	}

	// Nil Build yields nil producer (HostServer falls back cleanly to empty snapshot).
	if prod := buildFactoryProducer(Deps{}); prod != nil {
		t.Fatalf("expected nil factory producer when Build is nil")
	}

	// Wired Build produces live FactorySnapshot from Queues, Agents, and Tasks.
	fixedNow := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	prod := buildFactoryProducer(Deps{
		Now: func() time.Time { return fixedNow },
		Build: func(Options) *core.Registry {
			return core.NewRegistry(lambe.NewDemo(), demo.NewTasks(), demo.NewAgents())
		},
	})
	if prod == nil {
		t.Fatal("expected non-nil factory producer")
	}
	snap, err := prod(context.Background())
	if err != nil {
		t.Fatalf("factory producer error: %v", err)
	}
	if snap.HostCount == 0 || snap.CollectedAt != "2026-12-29T15:00:00Z" {
		t.Fatalf("unexpected factory snapshot: %+v", snap)
	}
}

// In demo mode init only plans, against an invented machine: nothing is looked up, opened or written.
func TestInitDemoPlansWithoutReadingThisMachine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	touched := func(string) (string, error) { t.Error("demo init looked a tool up on this machine"); return "", nil }
	opts := initOptions{LookPath: touched, Cwd: func() (string, error) { t.Error("demo init read the working directory"); return "", nil }}
	demoEnv := func(k string) string {
		if k == envDemo {
			return "1"
		}
		return ""
	}
	for _, tc := range []struct {
		name   string
		args   []string
		getenv func(string) string
	}{{"flag", []string{"--dry-run", "--demo"}, nil}, {"env", []string{"--dry-run"}, demoEnv}} {
		var out, errOut bytes.Buffer
		code := runInitWith(tc.args, Deps{Out: &out, Err: &errOut, Version: "t", Getenv: tc.getenv}, opts)
		if code != core.ExitOK || !strings.Contains(out.String(), "# Dry run ("+core.DemoDeclarativeConfigPath+")") || !strings.Contains(out.String(), "[[probes]]") {
			t.Fatalf("%s: code=%d out=%q err=%q", tc.name, code, out.String(), errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := Run([]string{"init", "--dry-run", "--demo", "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"}); code != core.ExitOK ||
		!strings.Contains(out.String(), `"demo": true`) || !strings.Contains(out.String(), `"written": false`) || !strings.Contains(out.String(), `"path": "/demo/bin/`) {
		t.Fatalf("json: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	for _, args := range [][]string{{"init", "--demo"}, {"init", "--demo", "--yes"}, {"init", "--dry-run", "--demo", "--tailscale"},
		{"init", "--dry-run", "--demo", "--join", "https://h.example:8443"}, {"init", "--dry-run", "--demo", "--out", filepath.Join(home, "c.toml")},
		{"init", "--dry-run", "--demo", "--merge"}, {"init", "--dry-run", "--demo", "--force"}} {
		out.Reset()
		errOut.Reset()
		if code := Run(args, Deps{Out: &out, Err: &errOut, Version: "t"}); code != core.ExitFail || !strings.Contains(errOut.String(), "demo") {
			t.Fatalf("%v: code=%d out=%q err=%q", args, code, out.String(), errOut.String())
		}
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("demo init wrote under HOME: %v", entries)
	}
}

// init writes ~/.config/abacus/config.toml; that must not move the app home off ~/.abacus.
func TestInitKeepsTheAppHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", core.HomeEnv} {
		t.Setenv(k, "")
	}
	if err := os.MkdirAll(filepath.Join(home, ".abacus"), 0o700); err != nil {
		t.Fatal(err)
	}
	before, err := core.ResolveHome()
	if err != nil || before.Mode != core.HomeDefault {
		t.Fatalf("%+v %v", before, err)
	}
	var out, errOut bytes.Buffer
	opts := initOptions{LookPath: func(string) (string, error) { return "", os.ErrNotExist }, Cwd: func() (string, error) { return home, nil }}
	if code := runInitWith([]string{"--yes"}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts); code != core.ExitOK {
		t.Fatalf("init: code=%d err=%q", code, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "abacus", "config.toml")); err != nil {
		t.Fatal(err)
	}
	after, err := core.ResolveHome()
	if err != nil || after.Mode != core.HomeDefault || after.ConfigDir != before.ConfigDir {
		t.Fatalf("init moved the app home: before %+v after %+v %v", before, after, err)
	}
}
