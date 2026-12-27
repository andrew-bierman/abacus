package cli_test

import (
	"encoding/json"
	"github.com/andrew-bierman/abacus/internal/core"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The global view on the demo fixtures: ids are qualified by workspace so the two "ac-01" stay apart, a
// workspace that cannot be read is a warning (not a failure), and --all never mixes with --tracker or a bare --root.
func TestGlobalViewDemo(t *testing.T) {
	code, out, errOut := contractRun(t, contractMods(), "tasks", "list", "--all", "--demo", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("%d %q", code, errOut)
	}
	var rep struct {
		Rows []struct{ ID, Workspace string } `json:"rows"`
		Warn []string                         `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range rep.Rows {
		if seen[r.ID] || !strings.HasPrefix(r.ID, r.Workspace+":") {
			t.Errorf("id %q workspace %q", r.ID, r.Workspace)
		}
		seen[r.ID] = true
	}
	if !seen["fleet:ac-01"] || !seen["docs-site:ac-01"] || len(rep.Warn) != 1 || !strings.HasPrefix(rep.Warn[0], "legacy-api:") {
		t.Errorf("rows %v warnings %v", seen, rep.Warn)
	}
	// the workspace filter is part of the query language
	_, out, _ = contractRun(t, contractMods(), "tasks", "list", "--all", "--demo", "--query", "workspace:docs-site", "--json")
	if !strings.Contains(out, `"matched": 3`) {
		t.Errorf("workspace: filter:\n%s", out)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"tasks", "list", "--root", "/x", "--demo"}, "--root needs --all"},
		{[]string{"status", "--all", "--tracker", trackerFolder(t)}, "opposites"},
		{[]string{"tasks", "show", "ac-01", "--all", "--demo"}, "all"},
	} {
		if code, _, e := contractRun(t, contractMods(), c.args...); code != 2 || !strings.Contains(e, c.want) {
			t.Errorf("%v: %d %q", c.args, code, e)
		}
	}
	for _, args := range [][]string{{"tasks", "summary", "--all", "--demo", "--json"}, {"status", "--all", "--demo", "--json"}, {"tasks", "board", "--all", "--demo", "--json"}} {
		if code, out, e := contractRun(t, contractMods(), args...); code != 0 || !strings.Contains(out, "legacy-api") && args[1] != "board" {
			t.Errorf("%v: %d %q %q", args, code, out, e)
		}
	}
}

// Without roots the global view says how to set them, and does not guess a folder.
func TestGlobalViewWithoutRootsIsAUsageError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	code, out, e := contractRun(t, contractMods(), "workspaces")
	if code != 2 || out != "" || !strings.Contains(e, "roots are not set") {
		t.Errorf("%d %q %q", code, out, e)
	}
}

// A change in the global view goes to the tracker of the project that owns the task, never to an implicit
// "global" tracker: --project or a qualified id picks it, and a create with no tracker in reach asks (here: refuses, as
// there is nobody to ask) instead of guessing.
func TestTaskWritesAreRoutedToTheOwningProject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LAMBE_STATE_DIR", t.TempDir())
	root := t.TempDir()
	for _, p := range []string{"alpha", "beta"} {
		if err := os.MkdirAll(filepath.Join(root, p, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ABACUS_ROOTS", root)
	t.Setenv("ABACUS_BD_DIR", "")
	t.Chdir(t.TempDir()) // not inside a tracker
	run := func(args ...string) (int, string, string) { return contractRun(t, contractMods(), args...) }

	if code, _, e := run("tasks", "create", "--title", "x", "--dry-run", "--json"); code == 0 || !strings.Contains(e, "which project") || !strings.Contains(e, "alpha") || !strings.Contains(e, "beta") {
		t.Errorf("a create with no project must ask, not guess: %d %q", code, e)
	}
	if code, _, e := run("tasks", "create", "--title", "x", "--project", "nope", "--dry-run", "--json"); code != 2 || !strings.Contains(e, "no project") {
		t.Errorf("unknown project: %d %q", code, e)
	}
	if code, _, e := run("tasks", "create", "--title", "x", "--project", "beta", "--dry-run", "--json"); code != 0 {
		t.Errorf("create in a named project: %d %q", code, e)
	}
	code, out, e := run("tasks", "update", "alpha:ac-09", "--title", "y", "--dry-run", "--json")
	if code != 0 || strings.Contains(out, "alpha:") {
		t.Errorf("a qualified id is routed to its project and the tracker sees the plain id: %d %q %q", code, out, e)
	}
	// label and dep take add|remove before the id: the id is still the word that is routed
	for _, args := range [][]string{
		{"tasks", "label", "add", "alpha:ac-09", "ui", "--dry-run", "--json"},
		{"tasks", "dep", "add", "alpha:ac-09", "--blocked-by", "ac-15", "--dry-run", "--json"},
	} {
		if code, out, e := run(args...); code != 0 || !strings.Contains(out, "ac-09") || strings.Contains(out, "alpha:") {
			t.Errorf("%v: a qualified id after add|remove is routed to its project: %d %q %q", args, code, out, e)
		}
	}
	if code, _, e := run("tasks", "update", "alpha:ac-09", "--project", "beta", "--title", "y", "--dry-run", "--json"); code != 2 || !strings.Contains(e, "but --project says") {
		t.Errorf("a qualified id and a different --project must disagree loudly: %d %q", code, e)
	}
}

// --unreadable lists only the workspaces that failed, each with its reason, and says how to leave one out.
func TestWorkspacesUnreadable(t *testing.T) {
	code, out, e := contractRun(t, contractMods(), "workspaces", "--demo", "--unreadable")
	if code != 0 || !strings.Contains(out, "legacy-api") || strings.Contains(out, "fleet") || !strings.Contains(out, "abacus config add exclude") {
		t.Errorf("%d %q %q", code, out, e)
	}
	code, out, _ = contractRun(t, contractMods(), "workspaces", "--demo", "--unreadable", "--json")
	var rep struct {
		Workspaces []struct{ Name, State string } `json:"workspaces"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil || code != 0 || len(rep.Workspaces) != 1 || rep.Workspaces[0].State != "error" {
		t.Errorf("json %d %v %q", code, err, out)
	}
}

// An explicit --root sees only those folders, so it must not forget the kept snapshots of every other workspace.
func TestWorkspacesWithAnExplicitRootKeepsTheOtherCachedSnapshots(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LAMBE_STATE_DIR", t.TempDir())
	t.Setenv("ABACUS_ROOTS", "")
	t.Setenv("ABACUS_BD_DIR", "")
	t.Setenv("ABACUS_SNAPSHOT_CACHE", "")
	t.Chdir(t.TempDir())
	rootA := t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootA, "a", ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootA, "a", ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := core.SnapshotCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "b") // a workspace under another root
	ds := core.DiskSnapshotStore{Dir: dir, Version: "t"}
	ds.Save(other, "fp", core.TaskSnapshot{Tracker: "b"})
	if _, ok := ds.Load(other, "fp"); !ok {
		t.Fatal("setup: the snapshot was not kept")
	}
	contractRun(t, contractMods(), "workspaces", "--root", rootA, "--json")
	if _, ok := ds.Load(other, "fp"); !ok {
		t.Error("workspaces --root forgot the kept snapshot of a workspace under another root")
	}
}
