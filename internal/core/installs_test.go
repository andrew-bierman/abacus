package core_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func fakeBin(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "abacus")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInstallCheckSilentWithOneInstallOrSymlinkedCopies(t *testing.T) {
	root := t.TempDir()
	a := fakeBin(t, filepath.Join(root, "a"))
	if err := os.MkdirAll(filepath.Join(root, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(a, filepath.Join(root, "b", "abacus")); err != nil {
		t.Fatal(err)
	}
	path := strings.Join([]string{filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "a"), filepath.Join(root, "none")}, string(os.PathListSeparator))
	m := core.NewInstallCheck(core.InstallOptions{Path: path, Self: a})
	if got := m.Doctor(context.Background()); len(got) != 0 {
		t.Fatalf("one real install must be silent: %+v", got)
	}
	if m.Detect(context.Background()).State != core.Absent {
		t.Fatal("one install must keep the module absent")
	}
}

func TestInstallCheckWarnsWithRunningWinnerVersionsAndFix(t *testing.T) {
	root := t.TempDir()
	first := fakeBin(t, filepath.Join(root, "local"))
	second := fakeBin(t, filepath.Join(root, "other"))
	path := filepath.Dir(first) + string(os.PathListSeparator) + filepath.Dir(second)
	versions := map[string]string{first: "0.17.0", second: ""} // the second cannot say its version
	m := core.NewInstallCheck(core.InstallOptions{Path: path, Self: second,
		Version: func(_ context.Context, p string) string { return versions[p] }})
	if m.Detect(context.Background()).State != core.Ready {
		t.Fatal("two installs must make the module present")
	}
	got := m.Doctor(context.Background())
	if len(got) != 1 || got[0].Status != core.StatusWarn {
		t.Fatalf("want one warning: %+v", got)
	}
	d := got[0].Detail
	for _, want := range []string{first + " (0.17.0)", second + " (version unknown)", "The first one wins", "this run is " + second} {
		if !strings.Contains(d, want) {
			t.Errorf("detail lacks %q: %s", want, d)
		}
	}
	if !strings.Contains(got[0].Fix, "delete") {
		t.Errorf("fix: %s", got[0].Fix)
	}
}

func TestAppEngineModule(t *testing.T) {
	if _, ok := core.AppEngineModule("dev", "0.21.1"); ok {
		t.Fatal("a development build must give no row")
	}
	if _, ok := core.AppEngineModule("", "0.21.1"); ok {
		t.Fatal("no app version must give no row")
	}
	m, ok := core.AppEngineModule("0.21.1", "0.21.1")
	if !ok || m.Checks[0].Status != core.StatusOK || m.Checks[0].Fix != "" {
		t.Fatalf("same version: %+v", m)
	}
	m, ok = core.AppEngineModule("0.21.0", "0.21.1")
	c := m.Checks[0]
	if !ok || c.Status != core.StatusWarn || !strings.Contains(c.Detail, "0.21.0") || !strings.Contains(c.Detail, "0.21.1") || !strings.Contains(c.Fix, "open it again") {
		t.Fatalf("different versions: %+v", c)
	}
}
