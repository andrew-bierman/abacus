package gc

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

// fakeGC writes a gc script answering the documented shapes from testdata.
func fakeGC(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in
version) cat "$GC_FIXTURE_DIR/version.json" ;;
doctor) cat "$GC_FIXTURE_DIR/doctor.json" ;;
agent) cat "$GC_FIXTURE_DIR/agent-list.json" ;;
ready) cat "$GC_FIXTURE_DIR/ready.json" ;;
esac
`
	p := filepath.Join(dir, "gc")
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BIN", p)
	t.Setenv("GC_FIXTURE_DIR", "testdata")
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
	fakeGC(t)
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
	if v.Version != "v1.6.0" || v.APIVersion != 1 {
		t.Fatalf("version = %+v", v)
	}
	if !v.Caps["lanes"] || !v.Caps["attention"] || !v.Caps["runs"] || !v.Caps["read_only"] {
		t.Fatalf("capabilities = %v", v.Caps)
	}
	if v.Caps["actions"] {
		t.Fatalf("gc is read-only, actions must be false: %v", v.Caps)
	}
}

func TestRunDoctorMapsStatusesAndExits1(t *testing.T) {
	fakeGC(t)
	code := 0
	out := captureStdout(t, func() { code = Run([]string{"doctor", "-json"}) })
	if code != 1 {
		t.Fatalf("doctor exit = %d, want 1 (one error check)", code)
	}
	var checks []map[string]any
	if err := json.Unmarshal([]byte(out), &checks); err != nil {
		t.Fatalf("doctor JSON: %v\n%s", err, out)
	}
	if len(checks) != 3 {
		t.Fatalf("checks = %v", checks)
	}
	if checks[0]["status"] != "ok" || checks[1]["status"] != "warn" || checks[2]["status"] != "fail" {
		t.Fatalf("statuses = %v", checks)
	}
	if checks[1]["fix"] != "gc doctor --fix" {
		t.Fatalf("fix_hint not mapped: %v", checks[1])
	}
	if !strings.Contains(checks[2]["detail"].(string), "no pid file") {
		t.Fatalf("details not joined into detail: %v", checks[2])
	}
}

func TestRunDoctorCleanExits0(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "gc")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nprintf '%s\\n' '{\"results\":[{\"name\":\"x\",\"status\":\"ok\",\"message\":\"fine\"}]}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BIN", p)
	code := 0
	captureStdout(t, func() { code = Run([]string{"doctor", "-json"}) })
	if code != 0 {
		t.Fatalf("doctor exit = %d, want 0", code)
	}
}

// apiServer serves the documented /v0/cities and /v0/city/{city}/runs shapes.
func apiServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v0/cities", func(w http.ResponseWriter, r *http.Request) {
		b, _ := os.ReadFile("testdata/cities.json")
		w.Write(b)
	})
	mux.HandleFunc("/v0/city/my-city/runs", func(w http.ResponseWriter, r *http.Request) {
		b, _ := os.ReadFile("testdata/runs.json")
		w.Write(b)
	})
	mux.HandleFunc("/v0/city/cold-city/runs", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"runs":[],"status_counts":{}}`))
	})
	return httptest.NewServer(mux)
}

func TestRunRunsFromHTTP(t *testing.T) {
	fakeGC(t)
	srv := apiServer(t)
	defer srv.Close()
	t.Setenv("GC_API_URL", srv.URL)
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
	if doc.Runs[0].ID != "run-1" || doc.Runs[0].State != "active" || doc.Runs[0].Workflow != "build" || doc.Runs[0].Machine != "my-city" {
		t.Fatalf("first run = %+v", doc.Runs[0])
	}
}

func TestRunLanesFromHTTP(t *testing.T) {
	fakeGC(t)
	srv := apiServer(t)
	defer srv.Close()
	t.Setenv("GC_API_URL", srv.URL)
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
			Offline      bool   `json:"offline,omitempty"`
			Items        []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"lanes"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("lanes JSON: %v\n%s", err, out)
	}
	if len(doc.Lanes) != 2 {
		t.Fatalf("lanes = %+v", doc)
	}
	// my-city first (blocked > active), cold-city offline.
	if doc.Lanes[0].Host != "my-city" || doc.Lanes[0].ActiveCount != 1 || doc.Lanes[0].BlockedCount != 2 {
		t.Fatalf("my-city lane = %+v", doc.Lanes[0])
	}
	if doc.Lanes[1].Host != "cold-city" || !doc.Lanes[1].Offline {
		t.Fatalf("cold-city lane = %+v", doc.Lanes[1])
	}
}

func TestRunLanesFallbackToAgentList(t *testing.T) {
	fakeGC(t)
	t.Setenv("GC_API_URL", "")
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
	if len(doc.Lanes) != 1 || doc.Lanes[0].Host != "my-city" || doc.Lanes[0].ActiveCount != 1 || len(doc.Lanes[0].Items) != 2 {
		t.Fatalf("lanes = %+v", doc)
	}
	if doc.Lanes[0].Items[1].State != "suspended" {
		t.Fatalf("second item = %+v", doc.Lanes[0].Items[1])
	}
}

func TestRunAttentionDerived(t *testing.T) {
	fakeGC(t)
	srv := apiServer(t)
	defer srv.Close()
	t.Setenv("GC_API_URL", srv.URL)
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
	// failed run-2, waiting run-3, blocked ready ISS-1.
	if len(doc.Attention) != 3 {
		t.Fatalf("attention = %+v", doc.Attention)
	}
	if doc.Attention[0].Kind != "failed" || doc.Attention[0].ID != "run-2" {
		t.Fatalf("first attention = %+v", doc.Attention[0])
	}
}

func TestRunActIsReadOnly(t *testing.T) {
	fakeGC(t)
	if code := Run([]string{"act", "stop", "run-1", "--json"}); code != 2 {
		t.Fatalf("act exit = %d, want 2", code)
	}
}

// The adapter passes scripts/factory-conformance.sh against a fake gc and a
// stub supervisor API: version, doctor, lanes, attention and runs.
func TestFactoryConformanceWithFakeGC(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	fakeGC(t)
	srv := apiServer(t)
	defer srv.Close()
	bin := filepath.Join(t.TempDir(), "abacus-adapter")
	if out, err := exec.Command("go", "build", "-o", bin, "..").CombinedOutput(); err != nil {
		t.Fatalf("go build adapter: %v\n%s", err, out)
	}
	script := filepath.Join("..", "..", "..", "scripts", "factory-conformance.sh")
	cmd := exec.Command("sh", script, bin)
	cmd.Env = append(os.Environ(), "GC_BIN="+os.Getenv("GC_BIN"), "GC_FIXTURE_DIR=testdata", "GC_API_URL="+srv.URL)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("factory-conformance.sh: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ok   runs --json") {
		t.Fatalf("conformance output:\n%s", out)
	}
}
