package core_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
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
	if err := os.WriteFile(filepath.Join(old, "config.json"), []byte("{}"), 0o600); err != nil {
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

func TestWhereDisclosesWhatUpReadsAndRuns(t *testing.T) {
	for name, xdg := range map[string]string{"home folder": "", "XDG_CONFIG_HOME": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("XDG_CONFIG_HOME", xdg)
			cfgPath, err := core.DefaultDeclarativeConfigPath()
			if err != nil {
				t.Fatal(err)
			}
			dropins, err := probes.DefaultDropinsDir()
			if err != nil {
				t.Fatal(err)
			}
			find := func(path string) core.WhereEntry {
				t.Helper()
				rep, err := core.Where(core.Config{})
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range rep.Entries {
					if e.Path == path {
						return e
					}
				}
				t.Fatalf("where does not list %s: %+v", path, rep.Entries)
				return core.WhereEntry{}
			}

			if e := find(cfgPath); e.Access != "read-write" || e.Exists || !strings.Contains(e.When, "abacus init") {
				t.Errorf("config.toml: %+v", e)
			}
			if e := find(dropins); e.Access != "read" || e.Exists || !strings.Contains(e.What, "run") || !strings.Contains(e.When, "abacus up") {
				t.Errorf("probes.d: %+v", e)
			}

			if err := os.MkdirAll(dropins, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cfgPath, []byte("version = 1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if !find(cfgPath).Exists || !find(dropins).Exists {
				t.Error("existing files are not marked as existing")
			}
		})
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

// config.toml and probes.d live in ~/.config/abacus whatever the app home: writing them (abacus init)
// must not turn a ~/.abacus install into an "earlier version" one and orphan its settings.
func TestHomeIsNotMovedByTheDeclarativeConfigFolder(t *testing.T) {
	for _, withHome := range []bool{true, false} {
		h := cleanEnv(t)
		cfg := filepath.Join(h, ".config", "abacus")
		if err := os.MkdirAll(filepath.Join(cfg, "probes.d"), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, n := range []string{"config.toml", ".config-123.toml.tmp"} {
			if err := os.WriteFile(filepath.Join(cfg, n), []byte("version = 1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if withHome {
			if err := os.MkdirAll(filepath.Join(h, ".abacus"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		i, err := core.ResolveHome()
		if err != nil || i.Mode != core.HomeDefault || i.ConfigDir != filepath.Join(h, ".abacus") || len(i.Unused) != 0 {
			t.Fatalf("withHome=%v: %+v %v", withHome, i, err)
		}
		if p, _ := core.DefaultConfigPath(); p != filepath.Join(h, ".abacus", "config.json") {
			t.Fatalf("settings file moved to %s", p)
		}
	}
}

// An empty config folder holds nothing to keep; a ~/.abacus that the XDG folders shadow is reported.
func TestHomeIgnoresAnEmptyConfigFolderAndReportsAShadowedDotFolder(t *testing.T) {
	h := cleanEnv(t)
	if err := os.MkdirAll(filepath.Join(h, ".config", "abacus"), 0o700); err != nil {
		t.Fatal(err)
	}
	if i, _ := core.ResolveHome(); i.Mode != core.HomeDefault {
		t.Fatalf("%+v", i)
	}
	dot := filepath.Join(h, ".abacus")
	for _, d := range []string{dot, filepath.Join(h, ".local", "state", "abacus")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if i, _ := core.ResolveHome(); i.Mode != core.HomeLegacyXDG || len(i.Unused) != 1 || i.Unused[0] != dot {
		t.Fatalf("%+v", i)
	}
}
