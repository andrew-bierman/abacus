package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runInFreshHome(t *testing.T, bin string, home string, extraEnv []string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Dir = t.TempDir()
	env := []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"PATH=/usr/bin:/bin",
	}
	cmd.Env = append(env, extraEnv...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("exec %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	return code, stdout.String(), stderr.String()
}

func buildDemoTestBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "abacus")
	cmd := exec.Command("go", "build", "-ldflags", "-X main.version=0.22.3", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	return bin
}

func TestDemoOutputLabelsE2E(t *testing.T) {
	bin := buildDemoTestBinary(t)
	home := t.TempDir()

	textCmds := [][]string{
		{"tasks"},
		{"leases"},
		{"board"},
		{"queues"},
		{"agents"},
		{"workspaces"},
		{"status"},
		{"monitor", "--once"},
	}

	for _, via := range []string{"flag", "env"} {
		for _, base := range textCmds {
			args := append([]string{}, base...)
			var extraEnv []string
			if via == "flag" {
				args = append(args, "--demo")
			} else {
				extraEnv = []string{"ABACUS_DEMO=1"}
			}
			code, out, errOut := runInFreshHome(t, bin, home, extraEnv, args...)
			if code != 0 {
				t.Fatalf("%s %v: exit=%d out=%q err=%q", via, args, code, out, errOut)
			}
			if !strings.Contains(strings.ToLower(out), "demo") {
				t.Errorf("%s %v: stdout missing \"demo\":\n%s", via, args, out)
			}
			if strings.Contains(out, "(live)") {
				t.Errorf("%s %v: stdout contains \"(live)\":\n%s", via, args, out)
			}
		}
	}

	jsonCmds := [][]string{
		{"tasks"},
		{"leases"},
		{"board"},
		{"queues"},
		{"agents"},
		{"workspaces"},
		{"status"},
	}
	for _, via := range []string{"flag", "env"} {
		for _, base := range jsonCmds {
			args := append(append([]string{}, base...), "--json")
			var extraEnv []string
			if via == "flag" {
				args = append(args, "--demo")
			} else {
				extraEnv = []string{"ABACUS_DEMO=1"}
			}
			code, out, errOut := runInFreshHome(t, bin, home, extraEnv, args...)
			if code != 0 {
				t.Fatalf("%s %v: exit=%d out=%q err=%q", via, args, code, out, errOut)
			}
			var doc struct {
				Demo bool `json:"demo"`
			}
			if err := json.Unmarshal([]byte(out), &doc); err != nil || !doc.Demo {
				t.Errorf("%s %v: expected JSON with demo=true, err=%v out=%s", via, args, err, out)
			}
		}
	}

	// Non-demo runs on a fresh HOME must never print fixture names.
	fixtures := []string{"ac-12", "dm-zoj", "ada"}
	for _, args := range textCmds {
		_, out, errOut := runInFreshHome(t, bin, t.TempDir(), nil, args...)
		combined := out + "\n" + errOut
		for _, fx := range fixtures {
			if strings.Contains(combined, fx) {
				t.Errorf("non-demo %v on fresh HOME leaked fixture %q:\n%s", args, fx, combined)
			}
		}
	}
}
