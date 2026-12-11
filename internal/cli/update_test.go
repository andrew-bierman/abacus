package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
// Its attestations endpoint answers with one bundle the test Verify accepts.
func releaseServer(t *testing.T, ver, content, sumOf string) *httptest.Server {
	t.Helper()
	return releaseServerAttesting(t, ver, content, sumOf, "ok")
}

// releaseServerAttesting is releaseServer with a chosen answer from the attestations endpoint: "ok" (one good bundle),
// "bad" (one bundle the test Verify rejects), "none" (404), "empty" (200, no attestations), "limit" (403).
func releaseServerAttesting(t *testing.T, ver, content, sumOf, att string) *httptest.Server {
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
	mux.HandleFunc("/repos/andrew-bierman/abacus/attestations/", func(w http.ResponseWriter, r *http.Request) {
		attDigest := strings.TrimPrefix(r.URL.Path, "/repos/andrew-bierman/abacus/attestations/")
		attDigests = append(attDigests, attDigest)
		switch att {
		case "none":
			http.NotFound(w, r)
		case "empty":
			fmt.Fprint(w, `{"attestations":[]}`)
		case "limit":
			w.WriteHeader(http.StatusForbidden)
		case "malformed":
			fmt.Fprint(w, `{broken`)
		default:
			fmt.Fprintf(w, `{"attestations":[{"bundle":{"verdict":%q}}]}`, att)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// attDigests records the digest each attestations request asked for; verified records (sha256, tag) per Verify call.
var attDigests, verified []string

// testVerify stands in for the Sigstore check (internal/attest tests that with a real bundle): it accepts the bundle
// the "ok" server sends and rejects any other.
func testVerify(b []byte, sha, tag string) error {
	verified = append(verified, sha+" "+tag)
	if !strings.Contains(string(b), `"ok"`) {
		return fmt.Errorf("signature is not valid")
	}
	return nil
}

func runUpdateCmd(srv *httptest.Server, exe, current string, args ...string) (int, string, string) {
	return runUpdateWith(srv, cli.UpdateSource{Verify: testVerify, GH: func(context.Context, string, string) error { return errors.New("gh is not installed") }}, exe, current, args...)
}

func runUpdateWith(srv *httptest.Server, src cli.UpdateSource, exe, current string, args ...string) (int, string, string) {
	var o, e bytes.Buffer
	d := cli.Deps{Out: &o, Err: &e, Version: current, Exe: func() (string, error) { return exe, nil }}
	if srv != nil {
		src.DownloadURL, src.APIURL = srv.URL, srv.URL
		d.Update = src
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
	for _, args := range [][]string{nil, {"--checksum-only"}} {
		resetAttestationLog()
		exe := fakeBinary(t)
		srv := releaseServer(t, "1.2.0", "tampered", strings.Repeat("0", 64))
		code, _, errOut := runUpdateCmd(srv, exe, "1.1.0", args...)
		if code != core.ExitFail || !strings.Contains(errOut, "checksum mismatch") {
			t.Fatalf("args=%v: code=%d err=%q", args, code, errOut)
		}
		if got := readFile(t, exe); got != "old" {
			t.Errorf("args=%v: binary changed to %q", args, got)
		}
		if len(attDigests) != 0 {
			t.Errorf("args=%v: requested attestations after a checksum mismatch: %v", args, attDigests)
		}
		if ents, _ := os.ReadDir(filepath.Dir(exe)); len(ents) != 1 {
			t.Errorf("args=%v: temp files left behind: %v", args, ents)
		}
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

func resetAttestationLog() { attDigests, verified = nil, nil }

func archiveSum(t *testing.T, ver, content string) string {
	t.Helper()
	_, data := releaseArchive(t, ver, content)
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// A good attestation is looked up by the archive's own digest and verified for that digest and the release tag.
func TestUpdateVerifiesTheAttestationOfTheDownloadedArchive(t *testing.T) {
	resetAttestationLog()
	exe := fakeBinary(t)
	srv := releaseServer(t, "1.2.0", "new", "")
	code, out, errOut := runUpdateCmd(srv, exe, "1.1.0")
	if code != core.ExitOK || !strings.Contains(out, "Verified the build attestation") || readFile(t, exe) != "new" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	sum := archiveSum(t, "1.2.0", "new")
	if len(attDigests) != 1 || attDigests[0] != "sha256:"+sum {
		t.Errorf("attestations asked for %v, want sha256:%s", attDigests, sum)
	}
	if len(verified) != 1 || verified[0] != sum+" v1.2.0" {
		t.Errorf("verified %v, want %s v1.2.0", verified, sum)
	}
}

func TestUpdateRefusesABadAttestationAndChecksumOnlyDoesNotOverrideIt(t *testing.T) {
	for _, args := range [][]string{nil, {"--checksum-only"}} {
		exe := fakeBinary(t)
		srv := releaseServerAttesting(t, "1.2.0", "new", "", "forged")
		code, out, errOut := runUpdateCmd(srv, exe, "1.1.0", args...)
		if len(args) == 0 {
			if code != core.ExitFail || out == "" || !strings.Contains(errOut, "does not verify") || !strings.Contains(errOut, "nothing was changed") || readFile(t, exe) != "old" {
				t.Errorf("code=%d out=%q err=%q", code, out, errOut)
			}
			if !strings.Contains(errOut, "--checksum-only does not override") {
				t.Errorf("the message should say the flag does not override: %q", errOut)
			}
			continue
		}
		// --checksum-only never looks at attestations at all: a person asked for the sha256 check alone.
		if code != core.ExitOK || !strings.Contains(out, "Skipping the build attestation check") || readFile(t, exe) != "new" {
			t.Errorf("--checksum-only: code=%d out=%q err=%q", code, out, errOut)
		}
	}
}

func TestUpdateWithoutAnAttestationIsRefusedUntilChecksumOnly(t *testing.T) {
	for _, mode := range []string{"none", "empty"} {
		exe := fakeBinary(t)
		srv := releaseServerAttesting(t, "0.14.0", "new", "", mode)
		code, _, errOut := runUpdateCmd(srv, exe, "0.13.0")
		if code != core.ExitFail || !strings.Contains(errOut, "has no build attestation") || !strings.Contains(errOut, "--checksum-only --version v0.14.0") || readFile(t, exe) != "old" {
			t.Fatalf("%s: code=%d err=%q", mode, code, errOut)
		}
		if ents, _ := os.ReadDir(filepath.Dir(exe)); len(ents) != 1 {
			t.Errorf("%s: temp files left behind: %v", mode, ents)
		}
		code, out, errOut := runUpdateCmd(srv, exe, "0.13.0", "--checksum-only")
		if code != core.ExitOK || !strings.Contains(out, "Skipping the build attestation check") || readFile(t, exe) != "new" {
			t.Errorf("%s: --checksum-only: code=%d out=%q err=%q", mode, code, out, errOut)
		}
	}
}

// When the attestations API cannot answer, gh (if present) verifies the same attestation; if it cannot either, the
// update is refused.
func TestUpdateFallsBackToGhWhenTheAttestationsAPIIsLimited(t *testing.T) {
	stubDir := t.TempDir()
	argsPath := filepath.Join(stubDir, "args")
	archivePath := filepath.Join(stubDir, "archive")
	const stub = `#!/bin/sh
printf '%s\n' "$@" > "$ABACUS_TEST_GH_ARGS" || exit 1
cat "$3" > "$ABACUS_TEST_GH_ARCHIVE" || exit 1
exit "$ABACUS_TEST_GH_EXIT"
`
	if err := os.WriteFile(filepath.Join(stubDir, "gh"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ABACUS_TEST_GH_ARGS", argsPath)
	t.Setenv("ABACUS_TEST_GH_ARCHIVE", archivePath)
	t.Setenv("ABACUS_TEST_GH_EXIT", "0")

	exe := fakeBinary(t)
	srv := releaseServerAttesting(t, "1.2.0", "new", "", "limit")
	src := cli.UpdateSource{Verify: testVerify}
	code, out, errOut := runUpdateWith(srv, src, exe, "1.1.0")
	if code != core.ExitOK || !strings.Contains(out, "Verified the build attestation with gh") || readFile(t, exe) != "new" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	installDir, err := filepath.EvalSymlinks(filepath.Dir(exe))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(readFile(t, argsPath), "\n"), "\n")
	if len(args) < 3 || filepath.Dir(args[2]) != installDir || !strings.HasPrefix(filepath.Base(args[2]), ".abacus-update-archive-") {
		t.Fatalf("gh did not receive the downloaded archive path: %q", args)
	}
	want := []string{
		"attestation", "verify", args[2],
		"--repo", "andrew-bierman/abacus",
		"--cert-identity", "https://github.com/andrew-bierman/abacus/.github/workflows/release.yml@refs/tags/v1.2.0",
		"--source-ref", "refs/tags/v1.2.0",
		"--predicate-type", "https://slsa.dev/provenance/v1",
	}
	if !slices.Equal(args, want) {
		t.Errorf("gh args = %q, want %q", args, want)
	}
	_, downloaded := releaseArchive(t, "1.2.0", "new")
	if readFile(t, archivePath) != string(downloaded) {
		t.Error("gh did not receive the downloaded archive contents")
	}

	t.Setenv("ABACUS_TEST_GH_EXIT", "1")
	exe = fakeBinary(t)
	code, _, errOut = runUpdateWith(srv, src, exe, "1.1.0")
	if code != core.ExitFail || !strings.Contains(errOut, "cannot check the build attestation") || !strings.Contains(errOut, "rate limit") || readFile(t, exe) != "old" {
		t.Errorf("code=%d err=%q", code, errOut)
	}
}

func TestUpdateRefusesMalformedAttestationJSON(t *testing.T) {
	exe := fakeBinary(t)
	srv := releaseServerAttesting(t, "1.2.0", "new", "", "malformed")
	code, _, errOut := runUpdateCmd(srv, exe, "1.1.0")
	if code != core.ExitFail || !strings.Contains(errOut, "cannot check the build attestation") || !strings.Contains(errOut, "not readable") || readFile(t, exe) != "old" {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if ents, _ := os.ReadDir(filepath.Dir(exe)); len(ents) != 1 {
		t.Errorf("temp files left behind: %v", ents)
	}
}

func TestUpdateCheckSkipsAssetsAndAttestations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/andrew-bierman/abacus/releases/latest" {
			t.Errorf("--check made an unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/andrew-bierman/abacus/releases/tag/v1.2.0", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	exe := fakeBinary(t)
	code, out, errOut := runUpdateCmd(srv, exe, "1.1.0", "--check")
	if code != core.ExitOK || !strings.Contains(out, "An update is available: v1.2.0") || readFile(t, exe) != "old" {
		t.Errorf("code=%d out=%q err=%q", code, out, errOut)
	}
}

// TestUpdateCheckNextStepByInstallKind: --check names the step that works for who owns the binary.
func TestUpdateCheckNextStepByInstallKind(t *testing.T) {
	srv := releaseServer(t, "1.2.0", "new", "")
	for _, c := range []struct{ exe, want, not string }{
		{"/opt/homebrew/bin/abacus", "Run `brew upgrade abacus` to install it.", "abacus update"},
		{"/usr/local/Cellar/abacus/1.1.0/bin/abacus", "Run `brew upgrade abacus` to install it.", "abacus update"},
		{"/Applications/Abacus.app/Contents/Helpers/abacus", "Update from the app (Abacus > Check for Updates).", "abacus update"},
		{fakeBinary(t), "Run `abacus update` to install it.", "brew"},
	} {
		code, out, e := runUpdateCmd(srv, c.exe, "1.1.0", "--check")
		if code != core.ExitOK || !strings.Contains(out, "An update is available: v1.2.0 (you have 1.1.0). "+c.want) || strings.Contains(out, c.not) {
			t.Errorf("%s: code=%d out=%q err=%q", c.exe, code, out, e)
		}
	}
}
