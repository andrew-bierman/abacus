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

func TestConfigValidate_RejectsUnknownStandalonePresetAndInvalidGoJQMap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Unknown standalone preset (no cmd/url) fails fast with available presets.
	badPresetPath := filepath.Join(dir, "bad-preset.toml")
	badPreset := `version = 1

[[probes]]
name = "typo-probe"
preset = "does-not-exist"
`
	if err := os.WriteFile(badPresetPath, []byte(badPreset), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := Run([]string{"config", "validate", badPresetPath}, Deps{Out: &out, Err: &errOut, Version: "t", Getenv: func(string) string { return "" }})
	if code != core.ExitFail || !strings.Contains(errOut.String(), "unknown probe preset") {
		t.Fatalf("expected unknown preset failure, code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// Invalid inline gojq map fails fast in both text and JSON modes.
	badMapPath := filepath.Join(dir, "bad-map.toml")
	badMap := `version = 1

[[probes]]
name = "broken-jq"
contract = "abacus.card.v1"
cmd = ["echo", "{}"]
map = "{schema: \"abacus.card.v1\", broken: }"
`
	if err := os.WriteFile(badMapPath, []byte(badMap), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = Run([]string{"config", "validate", "--json", badMapPath}, Deps{Out: &out, Err: &errOut, Version: "t", Getenv: func(string) string { return "" }})
	if code != core.ExitFail {
		t.Fatalf("expected invalid gojq map failure, code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	var payload struct {
		Valid bool   `json:"valid"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode json: %v (%q)", err, out.String())
	}
	if payload.Valid || !strings.Contains(payload.Error, "invalid gojq map") {
		t.Fatalf("unexpected json error payload: %+v", payload)
	}

	// Valid gojq map using $now and $host variables succeeds.
	goodMapPath := filepath.Join(dir, "good-map.toml")
	goodMap := `version = 1

[[probes]]
name = "valid-card"
contract = "abacus.card.v1"
cmd = ["echo", "{\"ok\":true}"]
map = "{schema: \"abacus.card.v1\", id: \"ok\", title: \"OK\", host: $host, collected_at: $now, blocks: []}"
`
	if err := os.WriteFile(goodMapPath, []byte(goodMap), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = Run([]string{"config", "validate", "--json", goodMapPath}, Deps{Out: &out, Err: &errOut, Version: "t", Getenv: func(string) string { return "" }})
	if code != core.ExitOK {
		t.Fatalf("expected valid gojq map success, code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestConfigValidate_ReportsUnsetTokenEnvAndExposedListenerWarnings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "fleet.toml")
	cfg := `version = 1

[hub]
mode = "hub"
listen = "0.0.0.0:8443"

[[hub.hosts]]
name = "macmini"
url = "https://macmini.tailnet.ts.net:8443"
bearer_token_env = "ABACUS_HOST_TOKEN"

[[probes]]
name = "ccswap-quota"
preset = "ccswap"
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// Unset token env + exposed non-loopback listener produce non-fatal warnings.
	var out, errOut bytes.Buffer
	code := Run([]string{"config", "validate", "--json", cfgPath}, Deps{
		Out:     &out,
		Err:     &errOut,
		Version: "t",
		Getenv:  func(string) string { return "" },
	})
	if code != core.ExitOK {
		t.Fatalf("expected valid config with warnings, code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	var payload struct {
		Valid    bool     `json:"valid"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode json: %v (%q)", err, out.String())
	}
	if !payload.Valid {
		t.Fatalf("expected valid=true, got %+v", payload)
	}
	joined := strings.Join(payload.Warnings, "\n")
	if !strings.Contains(joined, "ABACUS_HOST_TOKEN") || !strings.Contains(joined, "non-loopback") {
		t.Fatalf("expected token and listener warnings, got: %v", payload.Warnings)
	}

	// Text mode prints valid summary on stdout and warnings on stderr.
	out.Reset()
	errOut.Reset()
	code = Run([]string{"config", "validate", cfgPath}, Deps{
		Out:     &out,
		Err:     &errOut,
		Version: "t",
		Getenv: func(k string) string {
			if k == "ABACUS_HOST_TOKEN" {
				return "secret"
			}
			return ""
		},
	})
	if code != core.ExitOK || !strings.Contains(out.String(), "valid: ") {
		t.Fatalf("text mode: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if strings.Contains(errOut.String(), "references unset env ABACUS_HOST_TOKEN") {
		t.Fatalf("did not expect warning for set token env, got err=%q", errOut.String())
	}
	if !strings.Contains(errOut.String(), "non-loopback") {
		t.Fatalf("expected non-loopback warning on stderr, got err=%q", errOut.String())
	}
}

func TestCollectDeclarativeConfigWarnings_ListenerClassification(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		listen       string
		tokenEnv     string
		env          string
		wantExposure bool
	}{
		{name: "ipv4 loopback", listen: "127.0.0.1:8443"},
		{name: "ipv6 loopback", listen: "[::1]:8443"},
		{name: "localhost", listen: "localhost:8443"},
		{name: "ipv4 wildcard", listen: "0.0.0.0:8443", wantExposure: true},
		{name: "ipv6 wildcard", listen: "[::]:8443", wantExposure: true},
		{name: "empty host", listen: ":8443", wantExposure: true},
		{name: "remote hostname", listen: "hub.example.ts.net:8443", wantExposure: true},
		{name: "token env unset", listen: "0.0.0.0:8443", tokenEnv: "ABACUS_HOST_TOKEN", wantExposure: true},
		{name: "token env set", listen: "0.0.0.0:8443", tokenEnv: "ABACUS_HOST_TOKEN", env: "secret"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := core.DeclarativeConfig{}
			cfg.Hub.Listen = tc.listen
			cfg.Hub.TokenEnv = tc.tokenEnv
			warnings := collectDeclarativeConfigWarnings(cfg, func(k string) string {
				if k == tc.tokenEnv {
					return tc.env
				}
				return ""
			})
			gotExposure := false
			for _, w := range warnings {
				if strings.Contains(w, "non-loopback") {
					gotExposure = true
				}
			}
			if gotExposure != tc.wantExposure {
				t.Fatalf("listen=%q tokenEnv=%q env=%q: exposure warning=%v, want %v; warnings=%v",
					tc.listen, tc.tokenEnv, tc.env, gotExposure, tc.wantExposure, warnings)
			}
		})
	}
}
