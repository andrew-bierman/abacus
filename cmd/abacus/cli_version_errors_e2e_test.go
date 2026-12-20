package main

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func buildAbacusTestBinary(t *testing.T, version string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "abacus")
	args := []string{"build"}
	if version != "" {
		args = append(args, "-ldflags", "-X main.version="+version)
	}
	args = append(args, "-o", bin, ".")
	cmd := exec.Command("go", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	return bin
}

func isolatedCLIEnv(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	return []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"PATH=/usr/bin:/bin",
	}
}

func runBuiltAbacus(t *testing.T, bin string, env []string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Dir = t.TempDir()
	cmd.Env = env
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

func TestCLIVersionAndConciseErrorsE2E(t *testing.T) {
	bin := buildAbacusTestBinary(t, "0.22.3")
	env := isolatedCLIEnv(t)

	_, wantVerOut, wantVerErr := runBuiltAbacus(t, bin, env, "version")
	if wantVerErr != "" {
		t.Fatalf("abacus version stderr = %q", wantVerErr)
	}

	verRe := regexp.MustCompile(`^abacus \d+\.\d+\.\d+`)
	for _, args := range [][]string{{"--version"}, {"-V"}} {
		code, out, errOut := runBuiltAbacus(t, bin, env, args...)
		firstLine, _, _ := strings.Cut(out, "\n")
		if code != 0 || errOut != "" || !verRe.MatchString(firstLine) || out != wantVerOut {
			t.Errorf("%v: code=%d out=%q err=%q (want %q)", args, code, out, errOut, wantVerOut)
		}
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"bogus"}, `unknown command "bogus"`},
		{[]string{"help", "bogus"}, `unknown command "bogus"`},
		{[]string{"--badflag"}, `unknown flag "--badflag"`},
	} {
		code, out, errOut := runBuiltAbacus(t, bin, env, tc.args...)
		lines := strings.Split(strings.TrimSpace(errOut), "\n")
		if code != 2 || out != "" || len(lines) >= 5 || !strings.Contains(lines[0], tc.want) {
			t.Errorf("%v: code=%d out=%q err=%q (want first line containing %q and < 5 lines)", tc.args, code, out, errOut, tc.want)
		}
	}

	code, out, errOut := runBuiltAbacus(t, bin, env)
	if code != 0 || errOut != "" || !strings.Contains(out, "abacus tui --demo") || !strings.Contains(out, "abacus --help") {
		t.Errorf("no args: code=%d out=%q err=%q", code, out, errOut)
	}
}
