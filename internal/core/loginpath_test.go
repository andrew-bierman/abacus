package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stubShell writes an executable script standing in for the user's login shell.
func stubShell(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", p)
	return p
}

func TestLoginPATHIgnoresProfileNoise(t *testing.T) {
	stubShell(t, `echo "welcome to my profile"; printf '%s' "__ABACUS_PATH__/opt/homebrew/bin:/home/u/.local/bin__ABACUS_PATH__"; echo "bye"`)
	got, ok := LoginPATH(context.Background())
	if !ok || got != "/opt/homebrew/bin:/home/u/.local/bin" {
		t.Fatalf("got %q %v", got, ok)
	}
}

func TestLoginPATHTimesOutAndFallsBack(t *testing.T) {
	old := loginShellTimeout
	loginShellTimeout = 200 * time.Millisecond
	defer func() { loginShellTimeout = old }()
	stubShell(t, `sleep 30`)
	start := time.Now()
	if _, ok := LoginPATH(context.Background()); ok {
		t.Fatal("a shell that never answers must not give a PATH")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("the probe hung for %v", time.Since(start))
	}
}

func TestLoginPATHRejectsGarbage(t *testing.T) {
	stubShell(t, `echo "no markers here"`)
	if _, ok := LoginPATH(context.Background()); ok {
		t.Fatal("output without markers is not a PATH")
	}
}

func TestLoginPATHProbeDoesNotRecurse(t *testing.T) {
	t.Setenv(probeGuardEnv, "1")
	stubShell(t, `printf '%s' "__ABACUS_PATH__/x__ABACUS_PATH__"`)
	if _, ok := LoginPATH(context.Background()); ok {
		t.Fatal("inside the probe shell no second probe may run")
	}
}

func TestApplyLoginPathMergesDedupesAndDropsRelative(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bun := filepath.Join(home, ".bun", "bin")
	if err := os.MkdirAll(bun, 0o755); err != nil {
		t.Fatal(err)
	}
	stubShell(t, `printf '%s' "__ABACUS_PATH__/opt/x/bin:relative/bin:/usr/bin:/opt/x/bin__ABACUS_PATH__"`)
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	t.Setenv(LoginPathEnv, "")
	loginPathApplied.Store(false)
	if !ApplyLoginPath(context.Background()) {
		t.Fatal("a minimal PATH must be replaced")
	}
	parts := strings.Split(os.Getenv("PATH"), ":")
	want := []string{"/opt/x/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"}
	if len(parts) < len(want) || strings.Join(parts[:len(want)], ":") != strings.Join(want, ":") {
		t.Fatalf("PATH = %v", parts)
	}
	for _, p := range parts {
		if !filepath.IsAbs(p) {
			t.Fatalf("relative entry %q kept", p)
		}
	}
	if !strings.Contains(os.Getenv("PATH"), bun) {
		t.Fatalf("existing fallback %s missing from %v", bun, parts)
	}
	if !LoginPathApplied() {
		t.Fatal("applied flag not set")
	}
}

func TestApplyLoginPathLeavesACompletePATHAlone(t *testing.T) {
	stubShell(t, `printf '%s' "__ABACUS_PATH__/opt/x/bin__ABACUS_PATH__"`)
	t.Setenv("PATH", "/opt/homebrew/bin:/usr/bin")
	t.Setenv(LoginPathEnv, "")
	if ApplyLoginPath(context.Background()) || os.Getenv("PATH") != "/opt/homebrew/bin:/usr/bin" {
		t.Fatal("a PATH that already has the usual places is left alone")
	}
	t.Setenv(LoginPathEnv, "1")
	if !ApplyLoginPath(context.Background()) || !strings.HasPrefix(os.Getenv("PATH"), "/opt/x/bin:") {
		t.Fatalf("ABACUS_LOGIN_PATH=1 forces it, got %q", os.Getenv("PATH"))
	}
}

func TestApplyLoginPathOff(t *testing.T) {
	stubShell(t, `printf '%s' "__ABACUS_PATH__/opt/x/bin__ABACUS_PATH__"`)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv(LoginPathEnv, "0")
	if ApplyLoginPath(context.Background()) || os.Getenv("PATH") != "/usr/bin:/bin" {
		t.Fatal("ABACUS_LOGIN_PATH=0 turns it off")
	}
}

func TestFindOnLoginPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stubShell(t, `printf '%s' "__ABACUS_PATH__`+dir+`__ABACUS_PATH__"`)
	if got := FindOnLoginPath(context.Background(), "opencode"); got != filepath.Join(dir, "opencode") {
		t.Fatalf("got %q", got)
	}
	if FindOnLoginPath(context.Background(), "nope") != "" {
		t.Fatal("found something that is not there")
	}
}
