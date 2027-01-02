package release

import (
	"archive/tar"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMacOSReleaseAcceptance(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("release acceptance requires Linux or macOS shell tools")
	}
	for _, tool := range []string{"shasum", "tar", "python3", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatalf("release acceptance dependency %s: %v", tool, err)
			}
			t.Skipf("release acceptance dependency %s: %v", tool, err)
		}
	}

	const stem = "abacus_1.2.3_darwin_arm64"
	const archiveName = stem + ".tar.gz"
	const invalidStatus = "invalid output from abacus status --demo --json"
	const validStatus = "{\"project\":{},\"demo\":true}"
	tests := []struct {
		name           string
		archiveProblem string
		versionOutput  string
		versionExit    int
		statusOutput   string
		statusExit     int
		unusableTool   bool
		wantError      string
	}{
		{name: "valid"},
		{name: "missing archive", archiveProblem: "missing", wantError: "archive is missing or unreadable"},
		{name: "checksum mismatch", archiveProblem: "checksum", wantError: "checksum mismatch"},
		{name: "invalid archive", archiveProblem: "tar", wantError: "could not extract archive"},
		{name: "decoy executable", archiveProblem: "decoy", wantError: "missing or unusable executable: " + stem + "/abacus"},
		{name: "symlink executable", archiveProblem: "symlink", wantError: "missing or unusable executable: " + stem + "/abacus"},
		{name: "version with NUL", versionOutput: "abacus 1.2.3\\000", wantError: "version mismatch"},
		{name: "version exits nonzero", versionExit: 7, wantError: "abacus version failed"},
		{name: "version substring", versionOutput: "abacus 11.2.30", wantError: "version mismatch"},
		{name: "version on later line", versionOutput: "unexpected header\nabacus 1.2.3", wantError: "version mismatch"},
		{name: "status exits nonzero", statusExit: 8, wantError: "abacus status --demo --json failed"},
		{name: "malformed JSON", statusOutput: "broken {\"demo\": true}", wantError: invalidStatus},
		{name: "multiple JSON values", statusOutput: validStatus + "\n{}", wantError: invalidStatus},
		{name: "non-JSON constant", statusOutput: "{\"demo\":true,\"value\":NaN}", wantError: invalidStatus},
		{name: "invalid UTF-8", statusOutput: "{\"demo\":true,\"value\":\"\xff\"}", wantError: invalidStatus},
		{name: "non-object root", statusOutput: "[" + validStatus + "]", wantError: invalidStatus},
		{name: "nested demo", statusOutput: "{\"nested\":" + validStatus + "}", wantError: invalidStatus},
		{name: "missing demo", statusOutput: "{}", wantError: invalidStatus},
		{name: "false demo", statusOutput: "{\"demo\":false}", wantError: invalidStatus},
		{name: "string demo", statusOutput: "{\"demo\":\"true\"}", wantError: invalidStatus},
		{name: "numeric demo", statusOutput: "{\"demo\":1}", wantError: invalidStatus},
		{name: "unusable add-on", unusableTool: true, wantError: "add-on summary is wrong"},
		{name: "missing notices", archiveProblem: "notices", wantError: "missing or empty: " + stem + "/THIRD_PARTY_NOTICES.md"},
	}

	script := filepath.Join(scriptsDir(t), "release-acceptance-macos.sh")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			scratch := filepath.Join(dir, "scratch")
			must(t, os.Mkdir(scratch, 0o700))
			version := tt.versionOutput
			if version == "" {
				version = "abacus 1.2.3\nbundled tools"
			}
			status := tt.statusOutput
			if status == "" {
				status = validStatus
			}
			unusable := "[]"
			if tt.unusableTool {
				unusable = `["bd"]`
			}
			fixture := fmt.Sprintf(macOSAcceptanceFixture, version, tt.versionExit, status, tt.statusExit, unusable)
			executable := member{name: stem + "/abacus", body: fixture}
			decoy := member{name: "elsewhere/abacus", body: fixture}
			license := member{name: stem + "/LICENSE", body: "license"}
			notices := member{name: stem + "/THIRD_PARTY_NOTICES.md", body: "notices"}
			var contents []byte
			switch tt.archiveProblem {
			case "tar":
				contents = []byte("not a tarball")
			case "decoy":
				contents = tarGz(t, decoy)
			case "symlink":
				link := member{name: executable.name, typ: tar.TypeSymlink, link: "../" + decoy.name}
				contents = tarGz(t, decoy, link, license, notices)
			case "notices":
				contents = tarGz(t, executable, license)
			default:
				contents = tarGz(t, executable, license, notices)
			}
			if tt.archiveProblem != "missing" {
				must(t, os.WriteFile(filepath.Join(dir, archiveName), contents, 0o600))
			}
			digest := sum(contents)
			if tt.archiveProblem == "checksum" {
				digest = sum([]byte("different archive"))
			}
			must(t, os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(digest+"  "+archiveName+"\n"), 0o600))

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, script, archiveName, "SHA256SUMS")
			cmd.WaitDelay = time.Second
			cmd.Dir = dir
			callerPath := filepath.Join(dir, "caller")
			must(t, os.Mkdir(callerPath, 0o700))
			must(t, os.WriteFile(filepath.Join(callerPath, "caller-state"), nil, 0o600))
			cmd.Env = append(os.Environ(), "TMPDIR="+scratch, "HOME="+callerPath,
				"ABACUS_HOME="+callerPath, "ABACUS_BD_DIR="+callerPath, "ABACUS_DEMO=1",
				"XDG_CONFIG_HOME="+callerPath, "XDG_DATA_HOME="+callerPath,
				"XDG_STATE_HOME="+callerPath, "XDG_CACHE_HOME="+callerPath)

			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("acceptance timed out: %v\n%s", ctx.Err(), output)
			}
			if strings.Contains(string(output), "fixture isolation check failed") {
				t.Fatalf("acceptance leaked caller state:\n%s", output)
			}
			if tt.wantError == "" {
				if err != nil || !strings.Contains(string(output), "ok: "+archiveName) {
					t.Fatalf("acceptance failed: %v\n%s", err, output)
				}
			} else if err == nil || !strings.Contains(string(output), tt.wantError) {
				t.Fatalf("expected failure %q, got %v\n%s", tt.wantError, err, output)
			}
			remaining, err := os.ReadDir(scratch)
			must(t, err)
			if len(remaining) != 0 {
				t.Errorf("acceptance left %d entries in scratch", len(remaining))
			}
		})
	}
}

const macOSAcceptanceFixture = `#!/bin/sh
set -eu

check_isolation() {
  test -z "${ABACUS_HOME+x}${ABACUS_BD_DIR+x}${ABACUS_DEMO+x}" || return 1
  test -z "$(ls -A .)" || return 1
  test "$(cd .. && pwd -P)" = "$(cd "$HOME/.." && pwd -P)" || return 1
  for dir in "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME"; do
    test -d "$dir" || return 1
    test -z "$(ls -A "$dir")" || return 1
    test "${dir%%/*}" = "${HOME%%/*}" || return 1
  done
}

check_isolation || {
  echo "fixture isolation check failed" >&2
  exit 9
}

case "$*" in
  version)
    printf '%%b\n' '%s'
    exit %d ;;
  'status --demo --json')
    cat <<'STATUS'
%s
STATUS
    exit %d ;;
  'doctor --json')
    echo '{"overview":{"addons":{"line":"add-ons","total":5,"verified":0,"unusable":%s}}}' ;;
  *) exit 2 ;;
esac
`
