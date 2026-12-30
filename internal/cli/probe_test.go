package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/tui"
)

func TestProbeTestCommand_HTTPWithGojqMapAndValidation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/raw" {
			_, _ = w.Write([]byte(`{"accounts":[{"alias":"personal","pct":55}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"schema":"abacus.quota.v1","entries":[]}`)) // missing collected_at
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := `version = 1

[[probes]]
name = "mapped-quota"
contract = "abacus.quota.v1"
url = "` + srv.URL + `/raw"
map = "{schema: \"abacus.quota.v1\", collected_at: $now, entries: [.accounts[] | {provider: \"claude\", account: .alias, windows: [{name: \"5h\", used_pct: .pct}]}]}"

[[probes]]
name = "bad-quota"
contract = "abacus.quota.v1"
url = "` + srv.URL + `/bad"
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mapped probe passes schema validation
	var out, errOut bytes.Buffer
	code := Run([]string{"probe", "test", "mapped-quota", "--config", cfgPath}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "PASS mapped-quota (abacus.quota.v1, 1 entries)") {
		t.Fatalf("mapped-quota failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// --json output
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "mapped-quota", "--config", cfgPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK {
		t.Fatalf("json mode failed: code=%d err=%q", code, errOut.String())
	}
	var res struct {
		Valid   bool   `json:"valid"`
		Schema  string `json:"schema"`
		Entries int    `json:"entries"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || !res.Valid || res.Schema != "abacus.quota.v1" || res.Entries != 1 {
		t.Fatalf("unexpected json: %q (%v)", out.String(), err)
	}

	// Invalid schema fails cleanly
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "bad-quota", "--config", cfgPath}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitFail || !strings.Contains(errOut.String(), "FAIL bad-quota:") {
		t.Fatalf("expected FAIL for bad-quota, got code=%d err=%q", code, errOut.String())
	}

	// Missing probe name fails cleanly
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "nope", "--config", cfgPath}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitFail || !strings.Contains(errOut.String(), "not found") {
		t.Fatalf("expected not found error, got code=%d err=%q", code, errOut.String())
	}

	// One-line preset config validates cleanly via LoadDeclarativeConfig
	presetCfgPath := filepath.Join(dir, "preset.toml")
	if err := os.WriteFile(presetCfgPath, []byte("version = 1\n[[probes]]\nname = \"ccusage\"\npreset = \"ccusage\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := core.LoadDeclarativeConfig(presetCfgPath); err != nil {
		t.Fatalf("1-line preset config failed LoadDeclarativeConfig: %v", err)
	}
}

func TestProbePresetsAndListCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run([]string{"probe", "presets", "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK {
		t.Fatalf("probe presets --json failed: code=%d err=%q", code, errOut.String())
	}
	var presetsRes struct {
		Presets []struct {
			Name     string `json:"name"`
			Contract string `json:"contract"`
		} `json:"presets"`
	}
	if err := json.Unmarshal(out.Bytes(), &presetsRes); err != nil || len(presetsRes.Presets) < 4 {
		t.Fatalf("unexpected probe presets json: %q (%v)", out.String(), err)
	}

	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "presets"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "ccswap") || !strings.Contains(out.String(), "ccusage") {
		t.Fatalf("probe presets text failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("version = 1\n[[probes]]\nname = \"spend\"\npreset = \"ccusage\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "list", "--config", cfgPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK {
		t.Fatalf("probe list --json failed: code=%d err=%q", code, errOut.String())
	}
	var listRes struct {
		Probes []core.ProbeConfig `json:"probes"`
	}
	if err := json.Unmarshal(out.Bytes(), &listRes); err != nil || len(listRes.Probes) != 1 || listRes.Probes[0].Contract != "abacus.spend.v1" {
		t.Fatalf("unexpected probe list json: %q (%v)", out.String(), err)
	}
}

func TestProbeTestAll_JSONAndTextAndUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok" {
			_, _ = w.Write([]byte(`{"accounts":[{"alias":"personal","pct":40}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"schema":"abacus.quota.v1","entries":[]}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := `version = 1

[[probes]]
name = "good"
contract = "abacus.quota.v1"
url = "` + srv.URL + `/ok"
map = '{schema: "abacus.quota.v1", probe: "good", host: $host, collected_at: $now, entries: [.accounts[] | {provider: "claude", account: .alias, windows: [{name: "5h", window_minutes: 300, used_pct: .pct}]}]}'

[[probes]]
name = "bad"
contract = "abacus.quota.v1"
url = "` + srv.URL + `/bad"
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := Run([]string{"probe", "test", "--all", "--config", cfgPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitFail {
		t.Fatalf("expected ExitFail when one probe fails, got %d (out=%q err=%q)", code, out.String(), errOut.String())
	}
	var res struct {
		OK      bool `json:"ok"`
		Results []struct {
			Name  string `json:"name"`
			Valid bool   `json:"valid"`
			Error string `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || res.OK || len(res.Results) != 2 {
		t.Fatalf("unexpected probe test --all json: %q (%v)", out.String(), err)
	}
	if !res.Results[0].Valid || res.Results[1].Valid {
		t.Fatalf("expected [good=true, bad=false], got %+v", res.Results)
	}

	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "--all", "--config", cfgPath}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitFail || !strings.Contains(out.String(), "PASS  good") || !strings.Contains(out.String(), "FAIL  bad") {
		t.Fatalf("unexpected probe test --all text: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// Combining --all with a positional probe name is a usage error.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "--all", "good", "--config", cfgPath}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitUsage {
		t.Fatalf("expected ExitUsage when --all and name both passed, got %d", code)
	}

	// Empty config reports cleanly with ExitOK.
	emptyCfg := filepath.Join(dir, "empty.toml")
	if err := os.WriteFile(emptyCfg, []byte("version = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "--all", "--config", emptyCfg}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "no [[probes]] configured") {
		t.Fatalf("unexpected empty probe test --all output: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestProbeRenderCommand_StdinFileHTTPAndValidation(t *testing.T) {
	cardJSON := `{
		"schema": "abacus.card.v1",
		"id": "docker-fleet",
		"title": "Docker Fleet",
		"host": "nucbox",
		"collected_at": "2026-12-29T12:00:00Z",
		"blocks": [
			{"type": "stat", "label": "Running", "value": "6", "unit": "containers", "tone": "ok"},
			{"type": "badge", "label": "Healthy", "tone": "ok"}
		]
	}`

	// 1. Stdin rendering with --ascii and --width.
	var out, errOut bytes.Buffer
	code := Run([]string{"probe", "render", "-", "--width", "70", "--ascii"}, Deps{
		In:          strings.NewReader(cardJSON),
		RenderCards: tui.RenderProbeCardsFor,
		Out:         &out,
		Err:         &errOut,
		Version:     "t",
	})
	if code != core.ExitOK {
		t.Fatalf("probe render stdin code=%d err=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Docker Fleet") || !strings.Contains(out.String(), "Running") {
		t.Fatalf("expected rendered card output, got:\n%s", out.String())
	}

	// 2. Local JSON deck file rendering.
	dir := t.TempDir()
	deckPath := filepath.Join(dir, "cards.json")
	deckJSON := `[` + cardJSON + `,{"schema":"abacus.card.v1","id":"nvme","title":"NVMe Health","host":"macmini","collected_at":"2026-12-29T12:00:00Z","blocks":[{"type":"badge","label":"SMART OK","tone":"ok"}]}]`
	if err := os.WriteFile(deckPath, []byte(deckJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "render", deckPath, "--width", "110", "--ascii"}, Deps{RenderCards: tui.RenderProbeCardsFor, Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "Docker Fleet") || !strings.Contains(out.String(), "NVMe Health") {
		t.Fatalf("probe render file deck failed: code=%d err=%q out:\n%s", code, errOut.String(), out.String())
	}

	// 3. Live HTTP /cards endpoint with bearer token env var.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-xyz" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(cardJSON))
	}))
	defer srv.Close()

	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "render", srv.URL + "/cards", "--bearer-env", "CARD_TOK", "--ascii"}, Deps{
		RenderCards: tui.RenderProbeCardsFor,
		Out:         &out,
		Err:         &errOut,
		Version:     "t",
		Getenv: func(k string) string {
			if k == "CARD_TOK" {
				return "tok-xyz"
			}
			return ""
		},
	})
	if code != core.ExitOK || !strings.Contains(out.String(), "Docker Fleet") {
		t.Fatalf("probe render HTTP failed: code=%d err=%q out:\n%s", code, errOut.String(), out.String())
	}

	// 3b. Configured [[probes]] card entry via --config and probe test support.
	cfgPath := filepath.Join(dir, "cards.toml")
	cfgTOML := "version = 1\n\n[[probes]]\nname = \"docker-card\"\ncontract = \"abacus.card.v1\"\nurl = \"" + srv.URL + "/cards\"\nbearer_token_env = \"CARD_TOK\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfgTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "render", "docker-card", "--config", cfgPath, "--ascii"}, Deps{
		RenderCards: tui.RenderProbeCardsFor,
		Out:         &out,
		Err:         &errOut,
		Version:     "t",
		Getenv: func(k string) string {
			if k == "CARD_TOK" {
				return "tok-xyz"
			}
			return ""
		},
	})
	if code != core.ExitOK || !strings.Contains(out.String(), "Docker Fleet") {
		t.Fatalf("probe render configured probe failed: code=%d err=%q out:\n%s", code, errOut.String(), out.String())
	}
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "docker-card", "--config", cfgPath}, Deps{
		RenderCards: tui.RenderProbeCardsFor,
		Out:         &out,
		Err:         &errOut,
		Version:     "t",
		Getenv: func(k string) string {
			if k == "CARD_TOK" {
				return "tok-xyz"
			}
			return ""
		},
	})
	if code != core.ExitOK || !strings.Contains(out.String(), "PASS docker-card (abacus.card.v1, 2 entries)") {
		t.Fatalf("probe test card probe failed: code=%d err=%q out=%q", code, errOut.String(), out.String())
	}

	// 4. Invalid card payload fails validation cleanly; out-of-range --width returns ExitUsage.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "render", "-"}, Deps{
		In:          strings.NewReader(`{"schema":"wrong.v1","id":"x","title":"bad"}`),
		RenderCards: tui.RenderProbeCardsFor,
		Out:         &out,
		Err:         &errOut,
		Version:     "t",
	})
	if code != core.ExitFail {
		t.Fatalf("expected ExitFail for invalid card schema, got %d", code)
	}

	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "render", "-", "--width", "10"}, Deps{
		In:          strings.NewReader(cardJSON),
		RenderCards: tui.RenderProbeCardsFor,
		Out:         &out,
		Err:         &errOut,
		Version:     "t",
	})
	if code != core.ExitUsage {
		t.Fatalf("expected ExitUsage for --width 10, got %d", code)
	}
}

func TestProbeDropins_ListTestAllAndRender(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell drop-in scripts")
	}

	dir := t.TempDir()
	dropinDir := filepath.Join(dir, "probes.d")
	if err := os.MkdirAll(dropinDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cardScript := "#!/bin/sh\ncat <<'EOF'\n{\"schema\":\"abacus.card.v1\",\"id\":\"gpu-node\",\"title\":\"GPU Fleet\",\"host\":\"nucbox\",\"collected_at\":\"2026-12-30T00:00:00Z\",\"blocks\":[{\"type\":\"badge\",\"label\":\"online\",\"tone\":\"ok\"},{\"type\":\"stat\",\"label\":\"VRAM\",\"value\":\"18\",\"unit\":\"GiB\",\"tone\":\"info\"}]}\nEOF\n"
	gpuPath := filepath.Join(dropinDir, "gpu.45s.sh")
	if err := os.WriteFile(gpuPath, []byte(cardScript), 0o755); err != nil {
		t.Fatal(err)
	}
	quotaScript := "#!/bin/sh\ncat <<'EOF'\n{\"schema\":\"abacus.quota.v1\",\"probe\":\"custom-q\",\"collected_at\":\"2026-12-30T00:00:00Z\",\"entries\":[{\"provider\":\"claude\",\"windows\":[{\"name\":\"5h\",\"used_pct\":25}]}]}\nEOF\n"
	if err := os.WriteFile(filepath.Join(dropinDir, "custom-q.30s.sh"), []byte(quotaScript), 0o755); err != nil {
		t.Fatal(err)
	}
	brokenPath := filepath.Join(dropinDir, "broken.30s.sh")
	if err := os.WriteFile(brokenPath, []byte("#!/bin/sh\necho '{\"schema\":\"abacus.card.v1\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Group/world-writable script must be ignored by DiscoverDropins.
	unsafePath := filepath.Join(dropinDir, "unsafe.60s.sh")
	if err := os.WriteFile(unsafePath, []byte(cardScript), 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(unsafePath, 0o777)

	// 1. Works even when config.toml does not exist yet.
	missingCfg := filepath.Join(dir, "config.toml")
	var out, errOut bytes.Buffer
	code := Run([]string{"probe", "list", "--config", missingCfg, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK {
		t.Fatalf("probe list drop-in only failed: code=%d err=%q", code, errOut.String())
	}
	var listRes struct {
		Probes  []core.ProbeConfig `json:"probes"`
		Dropins []struct {
			Name       string `json:"name"`
			Path       string `json:"path"`
			TTLSeconds int    `json:"ttl_seconds"`
		} `json:"dropins"`
	}
	if err := json.Unmarshal(out.Bytes(), &listRes); err != nil {
		t.Fatalf("decode list json: %v (%q)", err, out.String())
	}
	if len(listRes.Dropins) != 3 {
		t.Fatalf("expected 3 safe drop-ins (ignoring unsafe), got %+v", listRes.Dropins)
	}
	var foundGPU bool
	for _, dr := range listRes.Dropins {
		if dr.Name == "unsafe" {
			t.Fatalf("unsafe 0777 drop-in should have been ignored: %+v", dr)
		}
		if dr.Name == "gpu" && dr.TTLSeconds == 45 && dr.Path == gpuPath {
			foundGPU = true
		}
	}
	if !foundGPU {
		t.Fatalf("expected gpu drop-in with ttl=45, got %+v", listRes.Dropins)
	}

	// Text mode lists drop-ins cleanly.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "list", "--config", missingCfg}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "gpu") || !strings.Contains(out.String(), "drop-in") || !strings.Contains(out.String(), "ttl=45s") {
		t.Fatalf("probe list text failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// 2. Single drop-in probe test passes without config.toml.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "gpu", "--config", missingCfg}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "PASS gpu (abacus.card.v1, 2 entries)") {
		t.Fatalf("probe test gpu failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// 3. probe render renders a drop-in card script directly.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "render", "gpu", "--config", missingCfg, "--ascii"}, Deps{
		RenderCards: tui.RenderProbeCardsFor,
		Out:         &out,
		Err:         &errOut,
		Version:     "t",
	})
	if code != core.ExitOK || !strings.Contains(out.String(), "GPU Fleet") || !strings.Contains(out.String(), "VRAM") {
		t.Fatalf("probe render drop-in failed: code=%d err=%q out:\n%s", code, errOut.String(), out.String())
	}

	// 4. probe render reports actual schema on non-card drop-in.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "render", "custom-q", "--config", missingCfg, "--ascii"}, Deps{
		RenderCards: tui.RenderProbeCardsFor,
		Out:         &out,
		Err:         &errOut,
		Version:     "t",
	})
	if code != core.ExitFail || !strings.Contains(errOut.String(), `returned "abacus.quota.v1", not "abacus.card.v1"`) {
		t.Fatalf("expected clear schema mismatch error, got code=%d err=%q", code, errOut.String())
	}

	// 5. probe test --all runs both configured [[probes]] and probes.d drop-ins.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"schema":"abacus.quota.v1","probe":"http-q","collected_at":"2026-12-30T00:00:00Z","entries":[]}`))
	}))
	defer srv.Close()
	if err := os.WriteFile(missingCfg, []byte("version = 1\n\n[[probes]]\nname = \"http-q\"\ncontract = \"abacus.quota.v1\"\nurl = \""+srv.URL+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "--all", "--config", missingCfg, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitFail {
		t.Fatalf("expected ExitFail with broken drop-in, got %d (out=%q err=%q)", code, out.String(), errOut.String())
	}
	var allRes struct {
		OK      bool `json:"ok"`
		Results []struct {
			Name  string `json:"name"`
			Valid bool   `json:"valid"`
		} `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &allRes); err != nil || allRes.OK || len(allRes.Results) != 4 {
		t.Fatalf("unexpected probe test --all json: %q (%v)", out.String(), err)
	}

	// Removing broken drop-in turns --all green across config + drop-ins.
	if err := os.Remove(brokenPath); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = Run([]string{"probe", "test", "--all", "--config", missingCfg}, Deps{Out: &out, Err: &errOut, Version: "t"})
	if code != core.ExitOK || !strings.Contains(out.String(), "PASS  http-q") || !strings.Contains(out.String(), "PASS  gpu") {
		t.Fatalf("expected all green after removing broken drop-in: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

// A probe command is the user's own program and keeps its environment, except the variables
// config.toml names as abacus's own bearer tokens and the loader variables.
func TestProbeCommandRunsWithoutAbacusTokens(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("needs /bin/sh")
	}
	for k, v := range map[string]string{"T_HUB": "hub-secret", "T_HOST": "host-secret", "T_PROBE": "probe-secret",
		"ABACUS_HOST_TOKEN": "default-secret", "LD_PRELOAD_T": "kept-not-loader", "BASH_ENV": "/nonexistent-rc", "T_OTHER": "kept"} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	script := `printf '{"schema":"abacus.quota.v1","collected_at":"2026-12-30T00:00:00Z","entries":[{"provider":"p","account":"%s","windows":[]}]}' "$T_HUB|$T_HOST|$T_PROBE|$ABACUS_HOST_TOKEN|$BASH_ENV|$T_OTHER|${HOME:+home}|${PATH:+path}"`
	toml := `version = 1

[hub]
mode = "hub"
token_env = "T_HUB"

[[hub.hosts]]
name = "other"
url = "https://other.example:8443"
bearer_token_env = "T_HOST"

[[probes]]
name = "remote"
contract = "abacus.quota.v1"
url = "https://probe.example/quota"
bearer_token_env = "T_PROBE"

[[probes]]
name = "env"
contract = "abacus.quota.v1"
cmd = ["/bin/sh", "-c", ` + strconv.Quote(script) + `]
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	const want = `"account": "|||||kept|home|path"`
	var out, errOut bytes.Buffer
	if code := Run([]string{"probe", "test", "env", "--config", cfgPath, "--json"}, Deps{Out: &out, Err: &errOut, Version: "t"}); code != core.ExitOK || !strings.Contains(out.String(), want) {
		t.Fatalf("probe test: code=%d out=%s err=%s", code, out.String(), errOut.String())
	}

	// The same through the producer `abacus up` serves from.
	cfg, err := core.LoadDeclarativeConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	produce := withoutProbeEnv(buildQuotaProducer("h", cfg.Probes[1:], nil, os.Getenv), probeTokenEnv(cfg, "T_HUB"))
	payload, err := produce(context.Background())
	if err != nil || len(payload.Entries) != 1 || payload.Entries[0].Account != "|||||kept|home|path" {
		t.Fatalf("up producer: %+v %v", payload, err)
	}
}

// probe list in demo mode is the built-in presets: config.toml is never opened.
func TestProbeListDemoListsThePresetsWithoutAConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no config.toml anywhere: a read would fail
	t.Setenv("XDG_CONFIG_HOME", "")
	var out, errOut bytes.Buffer
	if code := Run([]string{"probe", "list", "--demo"}, Deps{Out: &out, Err: &errOut, Version: "t"}); code != core.ExitOK || !strings.Contains(out.String(), "ccusage") || errOut.Len() != 0 {
		t.Fatalf("text: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	demoEnv := func(k string) string {
		if k == envDemo {
			return "1"
		}
		return ""
	}
	if code := Run([]string{"probe", "list", "--json"}, Deps{Out: &out, Err: &errOut, Version: "t", Getenv: demoEnv}); code != core.ExitOK ||
		!strings.Contains(out.String(), `"demo": true`) || !strings.Contains(out.String(), core.DemoDeclarativeConfigPath) {
		t.Fatalf("json: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	for _, args := range [][]string{{"probe", "test", "cswap", "--demo"}, {"probe", "render", "cswap", "--demo"}} {
		out.Reset()
		errOut.Reset()
		if code := Run(args, Deps{Out: &out, Err: &errOut, Version: "t"}); code != core.ExitFail || !strings.Contains(errOut.String(), "not available in demo mode") {
			t.Fatalf("%v: code=%d err=%q", args, code, errOut.String())
		}
	}
	errOut.Reset()
	if code := Run([]string{"probe", "list", "--demo", "--config", "/x.toml"}, Deps{Out: &out, Err: &errOut, Version: "t"}); code != core.ExitUsage {
		t.Fatalf("--config with demo: code=%d err=%q", code, errOut.String())
	}
}
