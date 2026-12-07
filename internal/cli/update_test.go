package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func releaseArchive(t *testing.T, ver, content string) (name string, data []byte) {
	t.Helper()
	name = fmt.Sprintf("abacus_%s_%s_%s.tar.gz", ver, runtime.GOOS, runtime.GOARCH)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: strings.TrimSuffix(name, ".tar.gz") + "/abacus", Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte(content))
	_ = tw.Close()
	_ = zw.Close()
	return name, buf.Bytes()
}

// releaseServer serves one release (tag vX.Y.Z) the way GitHub does; sumOf overrides the published checksum.
func releaseServer(t *testing.T, ver, content, sumOf string) *httptest.Server {
	t.Helper()
	name, data := releaseArchive(t, ver, content)
	if sumOf == "" {
		s := sha256.Sum256(data)
		sumOf = hex.EncodeToString(s[:])
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/andrew-bierman/abacus/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/andrew-bierman/abacus/releases/tag/v"+ver, http.StatusFound)
	})
	base := "/andrew-bierman/abacus/releases/download/v" + ver + "/"
	mux.HandleFunc(base+"SHA256SUMS", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintf(w, "%s  %s\n", sumOf, name) })
	mux.HandleFunc(base+name, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func runUpdateCmd(srv *httptest.Server, exe, current string, args ...string) (int, string, string) {
	var o, e bytes.Buffer
	d := cli.Deps{Out: &o, Err: &e, Version: current, Exe: func() (string, error) { return exe, nil }}
	if srv != nil {
		d.Update = cli.UpdateSource{DownloadURL: srv.URL}
	}
	code := cli.Run(append([]string{"update"}, args...), d)
	return code, o.String(), e.String()
}

func fakeBinary(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "abacus")
	if err := os.WriteFile(p, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUpdateReplacesTheBinary(t *testing.T) {
	exe := fakeBinary(t)
	srv := releaseServer(t, "1.2.0", "new", "")
	code, out, errOut := runUpdateCmd(srv, exe, "1.1.0")
	if code != core.ExitOK || !strings.Contains(out, "Updated abacus 1.1.0 to 1.2.0") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if got := readFile(t, exe); got != "new" {
		t.Errorf("binary is %q", got)
	}
	if fi, _ := os.Stat(exe); fi.Mode().Perm() != 0o755 {
		t.Errorf("mode %v", fi.Mode())
	}
	if ents, _ := os.ReadDir(filepath.Dir(exe)); len(ents) != 1 {
		t.Errorf("temp files left behind: %v", ents)
	}
}

func TestUpdateRefusesAChecksumMismatchAndKeepsTheOldBinary(t *testing.T) {
	exe := fakeBinary(t)
	srv := releaseServer(t, "1.2.0", "tampered", strings.Repeat("0", 64))
	code, _, errOut := runUpdateCmd(srv, exe, "1.1.0")
	if code != core.ExitFail || !strings.Contains(errOut, "checksum mismatch") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if got := readFile(t, exe); got != "old" {
		t.Errorf("binary changed to %q", got)
	}
	if ents, _ := os.ReadDir(filepath.Dir(exe)); len(ents) != 1 {
		t.Errorf("temp files left behind: %v", ents)
	}
}

func TestUpdateWhenAlreadyCurrentChangesNothing(t *testing.T) {
	exe := fakeBinary(t)
	srv := releaseServer(t, "1.2.0", "new", "")
	for _, cur := range []string{"1.2.0", "v1.2.0"} {
		code, out, _ := runUpdateCmd(srv, exe, cur)
		if code != core.ExitOK || !strings.Contains(out, "already installed") || readFile(t, exe) != "old" {
			t.Errorf("%s: code=%d out=%q", cur, code, out)
		}
	}
}

func TestUpdateCheckReportsOnly(t *testing.T) {
	exe := fakeBinary(t)
	srv := releaseServer(t, "1.2.0", "new", "")
	for cur, want := range map[string]string{
		"1.1.0": "An update is available: v1.2.0",
		"1.2.0": "is the latest release",
		"1.3.0": "is newer than the latest",
		"dev":   "development build",
	} {
		code, out, errOut := runUpdateCmd(srv, exe, cur, "--check")
		if code != core.ExitOK || !strings.Contains(out, want) {
			t.Errorf("%s: code=%d out=%q err=%q", cur, code, out, errOut)
		}
	}
	if readFile(t, exe) != "old" {
		t.Error("--check changed the binary")
	}
}

func TestUpdateRefusesAHomebrewInstall(t *testing.T) {
	for _, p := range []string{"/opt/homebrew/bin/abacus", "/usr/local/Cellar/abacus/1.0.0/bin/abacus", "/home/linuxbrew/.linuxbrew/bin/abacus"} {
		code, out, errOut := runUpdateCmd(nil, p, "1.1.0") // no server: it must refuse before any request
		if code != core.ExitFail || out != "" || !strings.Contains(errOut, "brew upgrade abacus") {
			t.Errorf("%s: code=%d out=%q err=%q", p, code, out, errOut)
		}
	}
}

func TestUpdateRefusesTheEngineInsideTheMacApp(t *testing.T) {
	for _, p := range []string{"/Applications/Abacus.app/Contents/Helpers/abacus", "/Users/me/Downloads/Abacus.app/Contents/Helpers/abacus"} {
		code, out, errOut := runUpdateCmd(nil, p, "1.1.0") // refuses before any request
		if code != core.ExitFail || out != "" || !strings.Contains(errOut, "inside the Abacus app") || !strings.Contains(errOut, "Check for Updates") {
			t.Errorf("%s: code=%d out=%q err=%q", p, code, out, errOut)
		}
	}
}

func TestUpdateRefusesAnUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	exe := fakeBinary(t)
	if err := os.Chmod(filepath.Dir(exe), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(exe), 0o755) })
	srv := releaseServer(t, "1.2.0", "new", "")
	code, _, errOut := runUpdateCmd(srv, exe, "1.1.0")
	if code != core.ExitFail || !strings.Contains(errOut, "cannot write next to") || !strings.Contains(errOut, "nothing was changed") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if readFile(t, exe) != "old" {
		t.Error("binary changed")
	}
}

func TestUpdateVersionPin(t *testing.T) {
	exe := fakeBinary(t)
	srv := releaseServer(t, "1.0.5", "pinned", "")
	if code, _, e := runUpdateCmd(srv, exe, "1.1.0", "--version", "v1.0.5"); code != core.ExitOK || readFile(t, exe) != "pinned" {
		t.Fatalf("code=%d err=%q", code, e)
	}
	if code, _, e := runUpdateCmd(srv, exe, "1.1.0", "--version", "v9.9.9"); code != core.ExitFail || !strings.Contains(e, "no release v9.9.9") {
		t.Errorf("missing release: code=%d err=%q", code, e)
	}
	for _, bad := range []string{"latest", "1.2", "../x"} {
		if code, _, _ := runUpdateCmd(srv, exe, "1.1.0", "--version", bad); code != core.ExitUsage {
			t.Errorf("--version %s: code=%d", bad, code)
		}
	}
}

func TestUpdateIsNotAvailableInDemoMode(t *testing.T) {
	exe := fakeBinary(t)
	srv := releaseServer(t, "1.2.0", "new", "")
	if code, _, _ := runUpdateCmd(srv, exe, "1.1.0", "--demo"); code != core.ExitFail || readFile(t, exe) != "old" {
		t.Errorf("code=%d", code)
	}
}

func TestUpdateLatestNeedsNoAPI(t *testing.T) {
	srv := releaseServer(t, "1.2.0", "new", "")
	code, out, e := runUpdateCmd(srv, "", "1.1.0", "--check")
	if code != core.ExitOK || !strings.Contains(out, "v1.2.0") {
		t.Fatalf("code=%d out=%q err=%q", code, out, e)
	}
}

func TestUpdateRateLimitSaysSo(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(status)
		}))
		code, _, e := runUpdateCmd(srv, "", "1.1.0", "--check")
		srv.Close()
		if code != core.ExitFail || !strings.Contains(e, "GitHub rate limit reached; try again later") || !strings.Contains(e, "120") {
			t.Errorf("status %d: code=%d err=%q", status, code, e)
		}
	}
}
