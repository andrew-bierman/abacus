package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// The real program, started in a clean home, running every read command: nothing may appear in the home
// directory outside abacus's own folder (~/.abacus). The tracker tool is a stand-in that, like the real bd,
// writes ~/.beads/machine-id unless told not to keep usage metrics, and logs every call, so the test also
// proves the tool is not even started when no tracker is selected.
const fakeBdScript = `#!/bin/sh
echo "$*" >> "$FAKE_BD_LOG"
if [ "$BD_DISABLE_METRICS" != "1" ]; then mkdir -p "$HOME/.beads" && echo id > "$HOME/.beads/machine-id"; fi
case "$*" in
  *"version --json"*) echo '{"version":"1.3.4","schema_version":1}' ;;
  *) echo '{}' ;;
esac
`

func filesIn(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != dir {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func TestReadCommandsLeaveACleanHomeAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in tool is a shell script")
	}
	reads := [][]string{{"doctor"}, {"status"}, {"tasks", "list"}, {"setup", "--dry-run"}, {"workspaces", "--root", "/nonexistent"}, {"where"}, {"version"}, {"config", "list"}, {"config", "show"}}
	for _, withTracker := range []bool{false, true} {
		home := t.TempDir()
		work := filepath.Join(home, "proj")
		if err := os.MkdirAll(filepath.Join(work, ".beads"), 0o755); err != nil {
			t.Fatal(err)
		}
		if withTracker {
			if err := os.WriteFile(filepath.Join(work, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(filepath.Join(work, ".beads")); err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		fake := filepath.Join(bin, "bd")
		if err := os.WriteFile(fake, []byte(fakeBdScript), 0o755); err != nil {
			t.Fatal(err)
		}
		log := filepath.Join(bin, "calls.log")
		before := filesIn(t, home)
		for _, args := range reads {
			cmd := exec.Command(os.Args[0], args...)
			cmd.Dir = work
			cmd.Env = []string{"ABACUS_TEST_AS_MAIN=1", "HOME=" + home, "PATH=/usr/bin:/bin", "ABACUS_BD_BIN=" + fake, "FAKE_BD_LOG=" + log}
			_ = cmd.Run() // a read may fail (nothing to read); what matters is what it left behind
		}
		var stray []string
		for _, f := range filesIn(t, home) {
			if f == ".abacus" || strings.HasPrefix(f, ".abacus"+string(filepath.Separator)) || f == "proj" || strings.HasPrefix(f, "proj"+string(filepath.Separator)) {
				continue
			}
			stray = append(stray, f)
		}
		_ = before
		if len(stray) > 0 {
			t.Errorf("tracker=%v: reads left files in the home directory: %v", withTracker, stray)
		}
		calls, _ := os.ReadFile(log)
		if !withTracker {
			for _, l := range strings.Split(strings.TrimSpace(string(calls)), "\n") {
				if l != "" && !strings.Contains(l, "version --json") {
					t.Errorf("the tracker tool was run with no tracker selected: %q", l)
				}
			}
		}
	}
}

// First run: a clean home with no tracker must not read as broken. The tools are stand-ins whose own
// doctors report what the real ones do on a fresh machine (no lambe config, no actor, no hub wrapper).
// `abacus doctor` has to say "Finish setup", report those checks as skips and exit 0; the same checks
// stay failures once a tracker exists.
func TestDoctorOnACleanHomeIsNotAFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in tools are shell scripts")
	}
	const doctorTool = `#!/bin/sh
case "$*" in
  *"version --json"*) echo '{"version":"1.0.0","api_version":1}' ;;
  *"doctor"*) echo '%s'; exit 1 ;;
  *) echo '{}' ;;
esac
`
	lambe := `[{"name":"config","status":"fail","detail":"no config at /x/config.yaml","fix":"run lambe init"}]`
	lease := `[{"name":"actor","status":"fail","detail":"BEADS_ACTOR is not set"},{"name":"coord","status":"fail","detail":"coord wrapper not found: /x/bin/coord"}]`
	for _, withTracker := range []bool{false, true} {
		home := t.TempDir()
		work := filepath.Join(home, "proj")
		if err := os.MkdirAll(work, 0o755); err != nil {
			t.Fatal(err)
		}
		if withTracker {
			if err := os.MkdirAll(filepath.Join(work, ".beads"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		bin := t.TempDir()
		write := func(name, body string) string {
			p := filepath.Join(bin, name)
			if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			return p
		}
		bd := write("bd", fakeBdScript)
		lam := write("lambe", strings.Replace(doctorTool, "%s", lambe, 1))
		bl := write("beads-lease", strings.Replace(doctorTool, "%s", lease, 1))
		cmd := exec.Command(os.Args[0], "doctor")
		cmd.Dir = work
		cmd.Env = []string{"ABACUS_TEST_AS_MAIN=1", "HOME=" + home, "PATH=/usr/bin:/bin", "ABACUS_BD_BIN=" + bd, "ABACUS_LAMBE_BIN=" + lam,
			"ABACUS_BEADSLEASE_BIN=" + bl, "FAKE_BD_LOG=" + filepath.Join(bin, "calls.log")}
		out, err := cmd.CombinedOutput()
		exit := 0
		if ee, ok := err.(*exec.ExitError); ok {
			exit = ee.ExitCode()
		}
		text := string(out)
		if withTracker {
			if exit != 1 || strings.Contains(text, "Finish setup") {
				t.Errorf("with a tracker the tool failures are real (exit %d):\n%s", exit, text)
			}
			continue
		}
		if exit != 0 || !strings.Contains(text, "Finish setup") || strings.Contains(text, "Needs attention") || strings.Contains(text, "  fail ") || strings.Contains(text, "  warn ") {
			t.Errorf("a clean home must show a finish-setup state and no failures (exit %d):\n%s", exit, text)
		}
		if strings.Count(text, "not set up yet") < 3 {
			t.Errorf("each unfinished check says it is not set up yet:\n%s", text)
		}
	}
}
