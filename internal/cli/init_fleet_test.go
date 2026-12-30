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

func TestInitCommand_JoinPairDiscoveryAndAuthHint(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/pair":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"host":"studio-mac","auth_required":true,"ttl_seconds":45,"endpoints":["/healthz","/pair","/factory"]}`))
		case "/healthz":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	outPath := filepath.Join(dir, "config.toml")
	opts := initOptions{
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Cwd:      func() (string, error) { return dir, nil },
	}

	// Joining a bare IP URL auto-adopts the advertised hostname from /v1/pair and surfaces auth_required.
	var out, errOut bytes.Buffer
	code := runInitWith([]string{"--join", srv.URL, "--yes", "--out", outPath, "--json"}, Deps{
		Out:     &out,
		Err:     &errOut,
		Version: "t",
		Getenv:  func(string) string { return "" },
	}, opts)
	if code != core.ExitOK {
		t.Fatalf("join /v1/pair json code=%d err=%q", code, errOut.String())
	}
	var res struct {
		JoinedHost *joinedHostSummary `json:"joined_host"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("decode json: %v (%q)", err, out.String())
	}
	if res.JoinedHost == nil || !res.JoinedHost.Reachable || !res.JoinedHost.AuthRequired || res.JoinedHost.Name != "studio-mac" {
		t.Fatalf("unexpected pair discovery summary: %+v", res.JoinedHost)
	}
	if !strings.Contains(strings.Join(res.JoinedHost.Endpoints, ","), "/factory") {
		t.Fatalf("expected /factory in discovered endpoints, got %v", res.JoinedHost.Endpoints)
	}

	cfg, err := core.LoadDeclarativeConfig(outPath)
	if err != nil || len(cfg.Hub.Hosts) != 1 || cfg.Hub.Hosts[0].Name != "studio-mac" {
		t.Fatalf("expected config host name upgraded to studio-mac, got hosts=%+v err=%v", cfg.Hub.Hosts, err)
	}

	// Text mode prints export reminder when auth_required=true and token env is unset, while respecting --host override.
	out.Reset()
	errOut.Reset()
	code = runInitWith([]string{"--join", srv.URL, "--host", "custom-alias", "--dry-run", "--out", outPath}, Deps{
		Out:     &out,
		Err:     &errOut,
		Version: "t",
		Getenv:  func(string) string { return "" },
	}, opts)
	if code != core.ExitOK {
		t.Fatalf("join text code=%d err=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Host custom-alias") || !strings.Contains(out.String(), "export ABACUS_HOST_TOKEN=") {
		t.Fatalf("expected custom-alias + auth export hint, got:\n%s", out.String())
	}
}

func TestInitCommand_PrefersCCSwapOverCSwap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "config.toml")
	opts := initOptions{
		LookPath: func(name string) (string, error) {
			if name == "ccswap" || name == "cswap" || name == "git" {
				return "/usr/local/bin/" + name, nil
			}
			return "", os.ErrNotExist
		},
		Cwd: func() (string, error) { return dir, nil },
	}

	var out, errOut bytes.Buffer
	code := runInitWith([]string{"--dry-run", "--out", outPath}, Deps{Out: &out, Err: &errOut, Version: "t"}, opts)
	if code != core.ExitOK {
		t.Fatalf("dry-run code=%d err=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), `name = "ccswap-quota"`) || strings.Contains(out.String(), `name = "cswap-quota"`) {
		t.Fatalf("expected ccswap-quota preferred over cswap-quota, got:\n%s", out.String())
	}
}
