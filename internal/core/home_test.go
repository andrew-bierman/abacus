package core_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func cleanEnv(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", core.HomeEnv} {
		t.Setenv(k, "")
	}
	return h
}

func TestHomeDefaultsToADotFolderAndNeverAsks(t *testing.T) {
	h := cleanEnv(t)
	i, err := core.ResolveHome()
	if err != nil || i.Mode != core.HomeDefault || i.Dir != filepath.Join(h, ".abacus") || i.StateDir != filepath.Join(h, ".abacus", "state") {
		t.Fatalf("%+v %v", i, err)
	}
}

func TestHomeKeepsFoldersAnEarlierVersionMade(t *testing.T) {
	h := cleanEnv(t)
	old := filepath.Join(h, ".config", "abacus")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	i, _ := core.ResolveHome()
	if i.Mode != core.HomeLegacyXDG || i.ConfigDir != old || i.DataDir != filepath.Join(h, ".local", "share", "abacus") {
		t.Fatalf("%+v", i)
	}
}

func TestHomeEnvWinsAndMustBeAbsolute(t *testing.T) {
	cleanEnv(t)
	t.Setenv(core.HomeEnv, "/x/home")
	if i, _ := core.ResolveHome(); i.Mode != core.HomeFromEnv || i.ConfigDir != "/x/home" || i.StateDir != "/x/home/state" {
		t.Fatalf("%+v", i)
	}
	t.Setenv(core.HomeEnv, "rel")
	if _, err := core.ResolveHome(); err == nil {
		t.Fatal("a relative ABACUS_HOME must be refused")
	}
}

func TestHomeSettingMovesEverythingButTheSettingsFileAndReportsLeftovers(t *testing.T) {
	h := cleanEnv(t)
	oldState := filepath.Join(h, ".local", "state", "abacus")
	oldCfg := filepath.Join(h, ".config", "abacus")
	for _, d := range []string{oldState, oldCfg} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(oldCfg, "config.json"), []byte(`{"home":"/x/moved"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	i, _ := core.ResolveHome()
	if i.Mode != core.HomeFromSetting || i.Dir != "/x/moved" || i.ConfigDir != oldCfg || i.StateDir != "/x/moved/state" {
		t.Fatalf("%+v", i)
	}
	if len(i.Unused) != 1 || i.Unused[0] != oldState {
		t.Fatalf("data left behind must be reported, not orphaned silently: %v", i.Unused)
	}
}

func TestWhereWritesNothing(t *testing.T) {
	h := cleanEnv(t)
	rep, err := core.Where(core.Config{})
	if err != nil || len(rep.Entries) == 0 || len(rep.Never) == 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	if es, _ := os.ReadDir(h); len(es) != 0 {
		t.Fatalf("where created %d entries in HOME", len(es))
	}
}

func TestWhereListsEachProjectsFilesReadOnly(t *testing.T) {
	cleanEnv(t)
	root := t.TempDir()
	proj := filepath.Join(root, "repo")
	mkOwnTracker(t, proj)
	if err := os.MkdirAll(filepath.Join(proj, ".lambe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".lambe", "config.yaml"), []byte("x: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := core.Where(core.Config{Roots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	var tracker, queues bool
	for _, e := range rep.Entries {
		tracker = tracker || strings.HasSuffix(e.Path, filepath.Join("repo", ".beads")) && e.Access == "read"
		queues = queues || strings.HasSuffix(e.Path, filepath.Join(".lambe", "config.yaml")) && e.Access == "read"
	}
	if !tracker || !queues {
		t.Fatalf("tracker %v queues %v: %+v", tracker, queues, rep.Entries)
	}
}
