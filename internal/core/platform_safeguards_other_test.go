//go:build !unix

package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func requireSafeguardRefusal(t *testing.T, err error, reason string) {
	t.Helper()
	if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), reason) {
		t.Fatalf("expected unsupported error mentioning %q, got %v", reason, err)
	}
}

func requireSafeguardMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to remain missing: %v", path, err)
	}
}

func requireSafeguardFile(t *testing.T, path, want string) {
	t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != want {
		t.Fatalf("%s contents = %q, err = %v, want %q", path, b, err, want)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Fatalf("expected only %s in its parent, got %v, err = %v", path, entries, err)
	}
}

func TestPlatformSafeguardLockedWrites(t *testing.T) {
	for _, store := range []struct {
		name     string
		original string
		mutate   func(*testing.T, string) error
	}{
		{"config", `{"actor":"before"}`, func(t *testing.T, path string) error {
			_, err := (core.ConfigStore{Path: path}).UpdateNote(func(*core.Config) error {
				t.Error("config callback ran without a lock")
				return nil
			})
			return err
		}},
		{"search history", `{"global":["label:before"]}`, func(_ *testing.T, path string) error {
			return (core.SearchHistory{Path: path}).Add(core.HistoryGlobal, "label:after")
		}},
		{"saved filters", `{"schema_version":1,"filters":[{"name":"mine","query":"label:before"}]}`, func(_ *testing.T, path string) error {
			return (core.SavedFilters{Path: path}).Save("mine", "label:after")
		}},
	} {
		t.Run(store.name, func(t *testing.T) {
			t.Run("missing parent", func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "missing")
				requireSafeguardRefusal(t, store.mutate(t, filepath.Join(dir, "state.json")), "locking")
				requireSafeguardMissing(t, dir)
			})
			for _, state := range []struct{ name, data string }{
				{"existing", store.original},
				{"corrupt", "{invalid"},
			} {
				t.Run(state.name, func(t *testing.T) {
					dir := t.TempDir()
					path := filepath.Join(dir, "state.json")
					write(t, path, state.data)
					// Windows represents the read-only attribute in the mode.
					if err := os.Chmod(dir, 0o555); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := os.Chmod(dir, 0o755); err != nil {
							t.Error(err)
						}
					})
					before, err := os.Stat(dir)
					if err != nil {
						t.Fatal(err)
					}
					requireSafeguardRefusal(t, store.mutate(t, path), "locking")
					requireSafeguardFile(t, path, state.data)
					if after, err := os.Stat(dir); err != nil || after.Mode() != before.Mode() {
						t.Fatalf("parent mode changed: before=%v, after=%v, err=%v", before.Mode(), after, err)
					}
				})
			}
		})
	}
}

func TestPlatformSafeguardTreeSavePreservesLayout(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	path := filepath.Join(dir, "tree.json")
	state := core.NewTreeState(path)
	const tracker = "tracker"
	next := core.TreeLayout{View: "flat"}
	requireSafeguardRefusal(t, state.Save(tracker, next), "tree state locking")
	requireSafeguardMissing(t, dir)

	const original = `{"schema_version":1,"trackers":{"tracker":{"view":"tree","folded":["task-1"]}}}`
	write(t, path, original)
	requireSafeguardRefusal(t, state.Save(tracker, next), "tree state locking")
	requireSafeguardFile(t, path, original)
	if got := state.Load(tracker); got.View != "tree" || !slices.Equal(got.Folded, []string{"task-1"}) {
		t.Fatalf("previous layout was lost: %+v", got)
	}
}

func TestPlatformSafeguardConfirmedRepairLeavesWorkspaceIntact(t *testing.T) {
	e := halfEnv(t)
	p, err := e.s.Plan(core.StepRepair)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.s.Apply(context.Background(), p.Confirm())
	requireSafeguardRefusal(t, err, "workspace repair locking")
	requireSafeguardFile(t, filepath.Join(e.ws, ".beads", ".gitignore"), "x: 1\n")
	if entries, err := os.ReadDir(e.ws); err != nil || len(entries) != 1 || entries[0].Name() != ".beads" {
		t.Fatalf("workspace changed: %v, err = %v", entries, err)
	}
	if len(e.bd.ran) != 0 {
		t.Fatalf("init ran: %v", e.bd.ran)
	}
	a := e.audit.entries
	if len(a) != 2 || a[0].Verb != "setup-repair" || a[0].Phase != "attempt" ||
		a[1].Verb != "setup-repair" || a[1].Phase != "error" || !strings.Contains(a[1].Error, "workspace repair locking") {
		t.Fatalf("expected attempt and refusal audit entries, got %+v", a)
	}
}

func TestPlatformSafeguardRecentTrackersRefusesUnverifiedTracker(t *testing.T) {
	root := t.TempDir()
	previous := mkNamedTracker(t, root, "previous")
	candidate := mkNamedTracker(t, root, "candidate")
	dir := filepath.Join(root, "state")
	r := core.RecentTrackers{Path: filepath.Join(dir, "recent-trackers.json")}
	now := time.Now()
	requireSafeguardRefusal(t, r.Touch(candidate, now), "ownership and directory permissions")
	requireSafeguardMissing(t, dir)

	data, err := json.Marshal(map[string]any{"schema_version": 1, "trackers": []core.RecentTracker{{Dir: previous, UsedAt: now}}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, r.Path, string(data))
	requireSafeguardRefusal(t, r.Touch(candidate, now), "ownership and directory permissions")
	requireSafeguardFile(t, r.Path, string(data))
	if got := r.List(); len(got) != 1 || got[0].Dir != previous {
		t.Fatalf("previous recent tracker was lost: %+v", got)
	}
}

func TestPlatformSafeguardTrackerSwitchRefusesUnverifiedTracker(t *testing.T) {
	e := newSwitchEnv(t)
	e.target.dir = e.a
	data, err := json.Marshal(core.Config{TrackerDir: e.a})
	if err != nil {
		t.Fatal(err)
	}
	write(t, e.cfg.Path, string(data))
	_, err = e.sw.Plan(e.b)
	requireSafeguardRefusal(t, err, "ownership and directory permissions")
	requireSafeguardFile(t, e.cfg.Path, string(data))
	requireSafeguardMissing(t, filepath.Dir(e.recents.Path))
	if e.target.dir != e.a {
		t.Fatalf("active tracker changed to %q", e.target.dir)
	}
}

func TestPlatformSafeguardProjectOverridesIgnored(t *testing.T) {
	g := core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}
	write(t, g.Path, `{"actor":"global"}`)
	for _, tc := range []struct {
		name    string
		project string
	}{
		{"missing", ""},
		{"present", `{"actor":"project"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proj := newProject(t, tc.project)
			eff, err := core.LoadEffective(g, proj)
			if err != nil || eff.Actor != "global" || eff.Sources["actor"] != core.LevelGlobal || eff.ProjectPath != "" {
				t.Fatalf("effective config = %+v, err = %v", eff, err)
			}
			if tc.project == "" {
				if len(eff.Notes) != 0 {
					t.Fatalf("missing project file produced notes: %v", eff.Notes)
				}
			} else if len(eff.Notes) != 1 || !strings.Contains(eff.Notes[0], "project settings not read: ownership and directory permissions") {
				t.Fatalf("expected the trust refusal in project notes, got %v", eff.Notes)
			}
		})
	}
}

func TestPlatformSafeguardSidecarOwnershipReported(t *testing.T) {
	const tool = "fixture-tool.exe"
	sidecarDir := t.TempDir()
	candidate := filepath.Join(sidecarDir, tool)
	write(t, candidate, "sidecar")
	old := core.SidecarDirs
	core.SidecarDirs = func() []string { return []string{sidecarDir} }
	t.Cleanup(func() { core.SidecarDirs = old })

	const reason = "ownership cannot be verified on this build"
	absent, detail := core.LocateFound(tool, "", nil)
	if absent.Bin != "" || !strings.Contains(detail, reason) || !strings.Contains(detail, candidate) {
		t.Fatalf("sidecar lookup = %+v, detail = %q", absent, detail)
	}

	pathTool := filepath.Join(t.TempDir(), tool)
	write(t, pathTool, "authorized through PATH")
	found, detail := core.LocateFound(tool, "", func(name string) (string, error) {
		if name != tool {
			t.Fatalf("looked up %q, want %q", name, tool)
		}
		return pathTool, nil
	})
	if found.Bin != pathTool || found.Src != core.SourcePATH || detail != "" ||
		!strings.Contains(found.Ignored, reason) || !strings.Contains(found.Ignored, candidate) {
		t.Fatalf("PATH fallback = %+v, detail = %q", found, detail)
	}

	found, detail = core.LocateFound(tool, pathTool, nil)
	if found.Bin != pathTool || found.Src != core.SourceOverride || detail != "" {
		t.Fatalf("explicit override = %+v, detail = %q", found, detail)
	}
}
