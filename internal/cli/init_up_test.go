package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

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
