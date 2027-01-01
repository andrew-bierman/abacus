package omnigent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeOmnigent writes an omnigent script answering the documented shapes
// from testdata: --version, diagnose --json, host status --sessions --json.
func fakeOmnigent(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in
--version) printf '%s\n' 'omnigent 0.27.0 (built 2026-12-22T23:59:02Z)' ;;
diagnose) cat "$OMNIGENT_FIXTURE_DIR/diagnose.json" ;;
host) cat "$OMNIGENT_FIXTURE_DIR/host-status.json" ;;
esac
`
	p := filepath.Join(dir, "omnigent")
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMNIGENT_BIN", p)
	t.Setenv("OMNIGENT_FIXTURE_DIR", "testdata")
	return p
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	buf := make([]byte, 1<<16)
	n, _ := r.Read(buf)
	return string(buf[:n])
}

func TestRunVersionClaimsReadOnly(t *testing.T) {
	fakeOmnigent(t)
	out := captureStdout(t, func() {
		if code := Run([]string{"version", "--json"}); code != 0 {
			t.Fatalf("version exit = %d", code)
		}
	})
	var v struct {
		Version    string          `json:"version"`
		APIVersion int             `json:"api_version"`
		Caps       map[string]bool `json:"capabilities"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("version JSON: %v\n%s", err, out)
	}
	if v.Version != "0.27.0" || v.APIVersion != 1 {
		t.Fatalf("version = %+v", v)
	}
	if !v.Caps["lanes"] || !v.Caps["attention"] || !v.Caps["runs"] || !v.Caps["read_only"] {
		t.Fatalf("capabilities = %v", v.Caps)
	}
	if v.Caps["actions"] {
		t.Fatalf("omnigent is read-only, actions must be false: %v", v.Caps)
	}
}

func TestRunDoctorFromDiagnose(t *testing.T) {
	fakeOmnigent(t)
	out := captureStdout(t, func() {
		if code := Run([]string{"doctor", "-json"}); code != 0 {
			t.Fatalf("doctor exit = %d", code)
		}
	})
	var checks []map[string]any
	if err := json.Unmarshal([]byte(out), &checks); err != nil {
		t.Fatalf("doctor JSON: %v\n%s", err, out)
	}
	if len(checks) != 2 || checks[0]["status"] != "ok" || checks[1]["status"] != "ok" {
		t.Fatalf("checks = %v", checks)
	}
	if !strings.Contains(checks[0]["detail"].(string), "0.27.0") {
		t.Fatalf("cli check = %v", checks[0])
	}
}

// apiServer serves the documented GET /v1/sessions and GET /v1/info shapes.
func apiServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		b, _ := os.ReadFile("testdata/sessions.json")
		w.Write(b)
	})
	mux.HandleFunc("/v1/info", func(w http.ResponseWriter, r *http.Request) {
		b, _ := os.ReadFile("testdata/info.json")
		w.Write(b)
	})
	return httptest.NewServer(mux)
}

func TestRunRunsFromHTTP(t *testing.T) {
	fakeOmnigent(t)
	srv := apiServer(t)
	defer srv.Close()
	t.Setenv("OMNIGENT_SERVER_URL", srv.URL)
	out := captureStdout(t, func() {
		if code := Run([]string{"runs", "--json"}); code != 0 {
			t.Fatalf("runs exit = %d", code)
		}
	})
	var doc struct {
		SchemaVersion int `json:"schema_version"`
		Runs          []struct {
			ID       string `json:"id"`
			State    string `json:"state"`
			Workflow string `json:"workflow,omitempty"`
			Machine  string `json:"machine,omitempty"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("runs JSON: %v\n%s", err, out)
	}
	if doc.SchemaVersion != 1 || len(doc.Runs) != 3 {
		t.Fatalf("runs = %+v", doc)
	}
	if doc.Runs[0].ID != "conv_run1" || doc.Runs[0].State != "running" || doc.Runs[0].Workflow != "claude" || doc.Runs[0].Machine != "host_a1" {
		t.Fatalf("first run = %+v", doc.Runs[0])
	}
}

func TestRunLanesFromHTTP(t *testing.T) {
	fakeOmnigent(t)
	srv := apiServer(t)
	defer srv.Close()
	t.Setenv("OMNIGENT_SERVER_URL", srv.URL)
	out := captureStdout(t, func() {
		if code := Run([]string{"lanes", "--json"}); code != 0 {
			t.Fatalf("lanes exit = %d", code)
		}
	})
	var doc struct {
		Lanes []struct {
			Host         string `json:"host"`
			ActiveCount  int    `json:"active_count"`
			BlockedCount int    `json:"blocked_count"`
			Items        []struct {
				ID    string `json:"id"`
				State string `json:"state"`
			} `json:"items"`
		} `json:"lanes"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("lanes JSON: %v\n%s", err, out)
	}
	if len(doc.Lanes) != 2 {
		t.Fatalf("lanes = %+v", doc)
	}
	// host_a1 first (blocked 1 > host_b2's 1? both 1 blocked, host_a1 active 1 wins).
	if doc.Lanes[0].Host != "host_a1" || doc.Lanes[0].ActiveCount != 1 || doc.Lanes[0].BlockedCount != 1 {
		t.Fatalf("host_a1 lane = %+v", doc.Lanes[0])
	}
	if doc.Lanes[1].Host != "host_b2" || doc.Lanes[1].BlockedCount != 1 {
		t.Fatalf("host_b2 lane = %+v", doc.Lanes[1])
	}
}

func TestRunLanesFallbackToHostStatus(t *testing.T) {
	fakeOmnigent(t)
	t.Setenv("OMNIGENT_SERVER_URL", "")
	out := captureStdout(t, func() {
		if code := Run([]string{"lanes", "--json"}); code != 0 {
			t.Fatalf("lanes exit = %d", code)
		}
	})
	var doc struct {
		Lanes []struct {
			Host        string `json:"host"`
			ActiveCount int    `json:"active_count"`
			Items       []struct {
				ID    string `json:"id"`
				State string `json:"state"`
			} `json:"items"`
		} `json:"lanes"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("lanes JSON: %v\n%s", err, out)
	}
	if len(doc.Lanes) != 2 || doc.Lanes[0].Host != "host_a1" || doc.Lanes[0].ActiveCount != 1 || len(doc.Lanes[0].Items) != 2 {
		t.Fatalf("lanes = %+v", doc)
	}
}

func TestRunAttentionDerived(t *testing.T) {
	fakeOmnigent(t)
	srv := apiServer(t)
	defer srv.Close()
	t.Setenv("OMNIGENT_SERVER_URL", srv.URL)
	out := captureStdout(t, func() {
		if code := Run([]string{"attention", "--json"}); code != 0 {
			t.Fatalf("attention exit = %d", code)
		}
	})
	var doc struct {
		Attention []struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"attention"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("attention JSON: %v\n%s", err, out)
	}
	// needs-input (pending elicitations) first, then failed, then blocked.
	if len(doc.Attention) != 3 {
		t.Fatalf("attention = %+v", doc.Attention)
	}
	if doc.Attention[0].Kind != "needs-input" || doc.Attention[0].ID != "conv_wait1" {
		t.Fatalf("first attention = %+v", doc.Attention[0])
	}
	if doc.Attention[1].Kind != "failed" || doc.Attention[1].ID != "conv_fail1" {
		t.Fatalf("second attention = %+v", doc.Attention[1])
	}
	if doc.Attention[2].Kind != "blocked" || doc.Attention[2].ID != "conv_wait1" {
		t.Fatalf("third attention = %+v", doc.Attention[2])
	}
}

func TestRunDoctorWithServerInfo(t *testing.T) {
	fakeOmnigent(t)
	srv := apiServer(t)
	defer srv.Close()
	t.Setenv("OMNIGENT_SERVER_URL", srv.URL)
	out := captureStdout(t, func() {
		if code := Run([]string{"doctor", "-json"}); code != 0 {
			t.Fatalf("doctor exit = %d", code)
		}
	})
	var checks []map[string]any
	if err := json.Unmarshal([]byte(out), &checks); err != nil {
		t.Fatalf("doctor JSON: %v\n%s", err, out)
	}
	if len(checks) != 3 || checks[2]["name"] != "server-info" || checks[2]["status"] != "ok" {
		t.Fatalf("checks = %v", checks)
	}
	if !strings.Contains(checks[2]["detail"].(string), "factory available") {
		t.Fatalf("server-info detail = %v", checks[2])
	}
}

func TestRunActIsReadOnly(t *testing.T) {
	fakeOmnigent(t)
	if code := Run([]string{"act", "stop", "conv_run1", "--json"}); code != 2 {
		t.Fatalf("act exit = %d, want 2", code)
	}
}

// The adapter passes scripts/factory-conformance.sh against a fake omnigent
// and a stub server API: version, doctor, lanes, attention and runs.
func TestFactoryConformanceWithFakeOmnigent(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	fakeOmnigent(t)
	srv := apiServer(t)
	defer srv.Close()
	bin := filepath.Join(t.TempDir(), "abacus-adapter")
	if out, err := exec.Command("go", "build", "-o", bin, "..").CombinedOutput(); err != nil {
		t.Fatalf("go build adapter: %v\n%s", err, out)
	}
	script := filepath.Join("..", "..", "..", "scripts", "factory-conformance.sh")
	cmd := exec.Command("sh", script, bin)
	cmd.Env = append(os.Environ(), "OMNIGENT_BIN="+os.Getenv("OMNIGENT_BIN"), "OMNIGENT_FIXTURE_DIR=testdata", "OMNIGENT_SERVER_URL="+srv.URL)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("factory-conformance.sh: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ok   runs --json") {
		t.Fatalf("conformance output:\n%s", out)
	}
}
