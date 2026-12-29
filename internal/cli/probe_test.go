package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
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
