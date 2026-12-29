package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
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

func TestUpCommand_OnceJSONAndQR(t *testing.T) {
	t.Parallel()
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
