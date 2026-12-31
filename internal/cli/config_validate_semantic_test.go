package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func findIssue(issues []ValidationIssue, code string) (ValidationIssue, bool) {
	for _, issue := range issues {
		if issue.Code == code {
			return issue, true
		}
	}
	return ValidationIssue{}, false
}

func TestValidateDeclarativeConfigSemantic_DuplicatesAndTTL(t *testing.T) {
	t.Parallel()
	cfg := core.DeclarativeConfig{Version: 1, Probes: []core.ProbeConfig{
		{Name: "Quota", TTLSeconds: 90000},
		{Name: " quota "},
		{Name: "spend", TTLSeconds: 7200},
	}}
	issues := ValidateDeclarativeConfigSemantic(cfg, nil)
	if issue, ok := findIssue(issues, "duplicate-name"); !ok || issue.Severity != SeverityError || !strings.Contains(issue.Path, "probes[1]") {
		t.Fatalf("expected duplicate-name error at probes[1], got %+v", issues)
	}
	if issue, ok := findIssue(issues, "ttl-bounds"); !ok || issue.Severity != SeverityError {
		t.Fatalf("expected ttl-bounds error for 90000s, got %+v", issues)
	}
	// The 7200s probe is only a warning, not an error.
	ttlWarnings := 0
	for _, issue := range issues {
		if issue.Code == "ttl-bounds" && issue.Severity == SeverityWarning {
			ttlWarnings++
		}
	}
	if ttlWarnings != 1 {
		t.Fatalf("expected one ttl warning, got %+v", issues)
	}
}

func TestValidateDeclarativeConfigSemantic_HostOverlapAndMode(t *testing.T) {
	t.Parallel()
	cfg := core.DeclarativeConfig{Version: 1, Hub: core.HubConfig{
		Mode:   "client",
		Listen: "127.0.0.1:8443",
		Hosts: []core.HostConfig{
			{Name: "a", URL: "https://hub.example:443"},
			{Name: "b", URL: "https://HUB.example."},
			{Name: "self", URL: "http://127.0.0.1:8443"},
		},
	}}
	issues := ValidateDeclarativeConfigSemantic(cfg, nil)
	if issue, ok := findIssue(issues, "host-overlap"); !ok || !strings.Contains(issue.Message, "duplicates") {
		t.Fatalf("expected host-overlap duplicate (default port, case, trailing dot), got %+v", issues)
	}
	if _, ok := findIssue(issues, "hub-mode"); !ok {
		t.Fatalf("expected hub-mode warning for client with listen, got %+v", issues)
	}
	// Self-reference is reported as its own overlap error.
	self := false
	for _, issue := range issues {
		if issue.Code == "host-overlap" && strings.Contains(issue.Message, "self") {
			self = true
		}
	}
	if !self {
		t.Fatalf("expected self-reference overlap, got %+v", issues)
	}
}

func TestValidateDeclarativeConfigSemantic_SSRFURLs(t *testing.T) {
	t.Parallel()
	cfg := core.DeclarativeConfig{Version: 1, Probes: []core.ProbeConfig{
		{Name: "loopback", URL: "http://127.0.0.1:9000/quota.json"},
		{Name: "shorthand", URL: "http://2130706433:9000/quota.json"},
		{Name: "metadata", URL: "http://169.254.169.254/latest/meta-data/"},
		{Name: "localhost", URL: "http://localhost:9000/quota.json"},
		{Name: "unspecified", URL: "http://0.0.0.0:9000/quota.json"},
		{Name: "ok", URL: "https://probes.example:8443/quota.json"},
	}, Hub: core.HubConfig{Hosts: []core.HostConfig{
		{Name: "meta-host", URL: "http://169.254.1.2:8443"},
	}}}
	issues := ValidateDeclarativeConfigSemantic(cfg, nil)
	for _, want := range []string{"probes[0].url", "probes[1].url", "probes[2].url", "probes[3].url", "probes[4].url", "hub.hosts[0].url"} {
		found := false
		for _, issue := range issues {
			if issue.Path == want && issue.Severity == SeverityError {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected SSRF error at %s, got %+v", want, issues)
		}
	}
	for _, issue := range issues {
		if issue.Path == "probes[5].url" {
			t.Fatalf("public probe URL should pass, got %+v", issue)
		}
	}
}

func TestValidateDeclarativeConfigSemantic_WildcardListenSelfOverlap(t *testing.T) {
	t.Parallel()
	for _, listen := range []string{":8443", "0.0.0.0:8443", "[::]:8443", "127.0.0.2:8443"} {
		cfg := core.DeclarativeConfig{Version: 1, Hub: core.HubConfig{
			Mode:   "hub",
			Listen: listen,
			Hosts: []core.HostConfig{
				{Name: "self", URL: "http://127.0.0.1:8443"},
			},
		}}
		issues := ValidateDeclarativeConfigSemantic(cfg, nil)
		self := false
		for _, issue := range issues {
			if issue.Code == "host-overlap" && strings.Contains(issue.Message, "own listen") {
				self = true
			}
		}
		if !self {
			t.Fatalf("listen %q: expected self-overlap with 127.0.0.1:8443, got %+v", listen, issues)
		}
	}
	// A wildcard listen does not make an unrelated public host on the same
	// port the hub itself.
	cfg := core.DeclarativeConfig{Version: 1, Hub: core.HubConfig{
		Mode:   "hub",
		Listen: "0.0.0.0:8443",
		Hosts: []core.HostConfig{
			{Name: "peer", URL: "https://peer.example:8443"},
		},
	}}
	for _, issue := range ValidateDeclarativeConfigSemantic(cfg, nil) {
		if issue.Code == "host-overlap" {
			t.Fatalf("public peer should not be flagged as self, got %+v", issue)
		}
	}
}

func TestValidateDeclarativeConfigSemantic_UnsetEnvViaGetenv(t *testing.T) {
	t.Parallel()
	cfg := core.DeclarativeConfig{Version: 1, Hub: core.HubConfig{
		TokenEnv: "ABACUS_HOST_TOKEN",
		Hosts: []core.HostConfig{
			{Name: "peer", URL: "https://peer.example:8443", BearerTokenEnv: "PEER_TOKEN"},
		},
	}}
	issues := ValidateDeclarativeConfigSemantic(cfg, func(string) string { return "" })
	unset := 0
	for _, issue := range issues {
		if issue.Code == "unset-env" {
			unset++
		}
	}
	if unset != 2 {
		t.Fatalf("expected 2 unset-env warnings, got %+v", issues)
	}
	issues = ValidateDeclarativeConfigSemantic(cfg, func(k string) string { return "secret" })
	for _, issue := range issues {
		if issue.Code == "unset-env" {
			t.Fatalf("set env vars should not warn, got %+v", issue)
		}
	}
}

func TestConfigValidate_SchemaVersionHintReachableViaCLI(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "no-version.toml")
	if err := os.WriteFile(path, []byte("[hub]\nmode = \"local\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := Run([]string{"config", "validate", path}, Deps{Out: &out, Err: &errOut, Version: "t", Getenv: func(string) string { return "" }})
	if code != core.ExitFail {
		t.Fatalf("expected failure for missing version, code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "schema-version") || !strings.Contains(errOut.String(), "version is unset") {
		t.Fatalf("expected schema-version hint on stderr, got %q", errOut.String())
	}
	// An unsupported version surfaces the semantic error, not just core's.
	path2 := filepath.Join(dir, "v2.toml")
	if err := os.WriteFile(path2, []byte("version = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = Run([]string{"config", "validate", path2}, Deps{Out: &out, Err: &errOut, Version: "t", Getenv: func(string) string { return "" }})
	if code != core.ExitFail || !strings.Contains(errOut.String(), "unsupported schema version 2") {
		t.Fatalf("expected unsupported schema version 2, code=%d err=%q", code, errOut.String())
	}
}

func TestValidateDeclarativeConfigSemantic_InlineSecretAndVersionHint(t *testing.T) {
	t.Parallel()
	cfg := core.DeclarativeConfig{Probes: []core.ProbeConfig{
		{Name: "p", Cmd: []string{"curl", "-H", "Authorization: Bearer ghp_abc123"}},
	}}
	issues := ValidateDeclarativeConfigSemantic(cfg, nil)
	if issue, ok := findIssue(issues, "inline-secret"); !ok || issue.Severity != SeverityWarning {
		t.Fatalf("expected inline-secret warning, got %+v", issues)
	}
	if _, ok := findIssue(issues, "schema-version"); !ok {
		t.Fatalf("expected schema-version hint for unset version, got %+v", issues)
	}
}
