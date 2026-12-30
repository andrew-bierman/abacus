package probes

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCommandEnvDropsLoaderVariablesAndNamedTokens(t *testing.T) {
	env := []string{"PATH=/usr/bin", "HOME=/h", "GH_TOKEN=gh", "ABACUS_HOST_TOKEN=secret", "HUB_TOKEN=hub",
		"LD_PRELOAD=/x.so", "DYLD_INSERT_LIBRARIES=/x", "BASH_ENV=/rc", "ENV=/rc", "LDFLAGS=-s", "ENVIRONMENT=prod", "EMPTY="}
	ctx := WithoutEnv(WithoutEnv(context.Background(), "ABACUS_HOST_TOKEN", "", " "), "HUB_TOKEN")
	got := CommandEnv(ctx, env)
	want := []string{"PATH=/usr/bin", "HOME=/h", "GH_TOKEN=gh", "LDFLAGS=-s", "ENVIRONMENT=prod", "EMPTY="}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if plain := CommandEnv(context.Background(), env); !slices.Contains(plain, "HUB_TOKEN=hub") || slices.Contains(plain, "LD_PRELOAD=/x.so") {
		t.Fatalf("without names only the loader variables go: %v", plain)
	}
	if got := CommandEnv(ctx, nil); got == nil {
		t.Fatal("nil would hand the child the parent's environment")
	}
}

func TestRunDropinDoesNotSeeTheNamedTokens(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script drop-in")
	}
	t.Setenv("ABACUS_TEST_HUB_TOKEN", "do-not-leak")
	t.Setenv("ABACUS_TEST_KEEP", "kept")
	path := filepath.Join(t.TempDir(), "leak.sh")
	script := "#!/bin/sh\nprintf '{\"schema\":\"abacus.quota.v1\",\"collected_at\":\"2026-12-30T00:00:00Z\",\"host\":\"%s|%s|%s\",\"entries\":[]}' \"$ABACUS_TEST_HUB_TOKEN\" \"$ABACUS_TEST_KEEP\" \"${PATH:+path}\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := WithoutEnv(context.Background(), "ABACUS_TEST_HUB_TOKEN")
	decoded, err := RunDropin(ctx, Dropin{Name: "leak", Path: path})
	if err != nil {
		t.Fatal(err)
	}
	var q QuotaPayload
	switch v := decoded.(type) {
	case QuotaPayload:
		q = v
	case *QuotaPayload:
		q = *v
	default:
		t.Fatalf("decoded %T", decoded)
	}
	if strings.Contains(q.Host, "do-not-leak") || q.Host != "|kept|path" {
		t.Fatalf("drop-in environment: %q", q.Host)
	}
}
