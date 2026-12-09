package core_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The scan leaves out scratch and backup folders by name, and a folder the scan skips is listed when it is
// named as an included tracker.
func TestDiscoverSkipsScratchAndBackupFolders(t *testing.T) {
	root := t.TempDir()
	mkTracker(t, filepath.Join(root, "real"))
	mkTracker(t, filepath.Join(root, "_scratch", "hub"))
	mkTracker(t, filepath.Join(root, "old.bak", "p"))
	mkTracker(t, filepath.Join(root, "old.backup", "p"))
	mkTracker(t, filepath.Join(root, "ok", "_wip"))
	keep := filepath.Join(root, "_scratch", "keep")
	mkTracker(t, keep)
	if got := strings.Join(names(core.DiscoverProjects([]string{root}, nil)), ","); got != "real" {
		t.Errorf("default scan found %q", got)
	}
	rules := core.ScanRules{Include: []string{keep}}
	d := core.DiscoverProjects([]string{root}, rules.IncludedDirs())
	if got := strings.Join(names(d), ","); got != "keep,real" {
		t.Errorf("with include %q", got)
	}
}

func TestScanRulesExcludeAndInclude(t *testing.T) {
	proj := func(d string) core.Project { return core.Project{Dir: d} }
	disc := core.ProjectDiscovery{Projects: []core.Project{proj("/c/a"), proj("/c/wt/x"), proj("/c/wt/y"), proj("/c/old-1"), proj("/c/b/node")}}
	r := core.ScanRules{Exclude: []string{"/c/wt", "old-*", "/c/b/*"}, Include: []string{"/c/wt/y"}}
	got := r.Apply(disc)
	var dirs []string
	for _, p := range got.Projects {
		dirs = append(dirs, p.Dir)
	}
	if strings.Join(dirs, ",") != "/c/a,/c/wt/y" || got.Excluded != 3 {
		t.Errorf("kept %v, excluded %d", dirs, got.Excluded)
	}
	if n := (core.ScanRules{}).Apply(disc); len(n.Projects) != 5 || n.Excluded != 0 {
		t.Error("no rules must keep everything")
	}
	if inc := (core.ScanRules{Include: []string{"/a/b", "/a/*", "name"}}).IncludedDirs(); len(inc) != 1 || inc[0] != "/a/b" {
		t.Errorf("included dirs %v", inc)
	}
}

func TestValidScanRule(t *testing.T) {
	for _, ok := range []string{"/a/b", "/a/*", "scratch", "old-*"} {
		if err := core.ValidScanRule(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "rel/path", "/a/[", "a\nb"} {
		if core.ValidScanRule(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestExcludeAndIncludeAreGlobalListSettings(t *testing.T) {
	var c core.Config
	if err := c.Set("exclude", "/a/x:old-*"); err != nil || len(c.Exclude) != 2 {
		t.Fatalf("set: %v %v", err, c.Exclude)
	}
	if v, _ := c.Get("exclude"); v != "/a/x:old-*" {
		t.Errorf("get %q", v)
	}
	if err := c.Set("include", "rel/path"); err == nil {
		t.Error("a relative path with a slash was accepted")
	}
	if err := c.Unset("exclude"); err != nil || c.Exclude != nil {
		t.Errorf("unset: %v %v", err, c.Exclude)
	}
	if core.ProjectSetAllowed("exclude") == nil {
		t.Error("exclude must stay global: a cloned repository must not choose what is read")
	}
}

func writeMeta(t *testing.T, dir, meta string, sub ...string) {
	t.Helper()
	b := filepath.Join(dir, ".beads")
	if err := os.MkdirAll(b, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "metadata.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, s := range sub {
		if err := os.MkdirAll(filepath.Join(b, s), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDiagnoseTracker(t *testing.T) {
	embedded := `{"backend":"dolt","dolt_mode":"embedded"}`
	root := t.TempDir()
	cases := []struct {
		name, meta, kind string
		sub              []string
		linked           bool
		readErr          error
	}{
		{"clone without database", embedded, core.ProblemNoDatabase, nil, false, os.ErrNotExist},
		{"linked worktree without database", embedded, core.ProblemWorktree, nil, true, os.ErrNotExist},
		{"has its database", embedded, "", []string{"embeddeddolt"}, false, os.ErrNotExist},
		{"follows a redirect", embedded, "", []string{"redirect"}, false, os.ErrNotExist},
		{"legacy or unknown layout is left to bd", `{}`, "", nil, false, os.ErrNotExist},
		{"server mode, read failed", `{"backend":"dolt","dolt_mode":"server"}`, core.ProblemServerDown, nil, false, os.ErrNotExist},
		{"server mode, read worked", `{"backend":"dolt","dolt_mode":"server"}`, "", nil, false, nil},
	}
	for _, c := range cases {
		dir := filepath.Join(root, strings.ReplaceAll(c.name, " ", "-"))
		writeMeta(t, dir, c.meta, c.sub...)
		if c.linked {
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /x/.git/worktrees/y\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		p := core.DiagnoseTracker(dir, c.readErr)
		if p.Kind != c.kind {
			t.Errorf("%s: kind %q want %q", c.name, p.Kind, c.kind)
		}
		if c.kind != "" && (p.Reason == "" || p.Suggest == "") {
			t.Errorf("%s: reason %q suggest %q", c.name, p.Reason, p.Suggest)
		}
	}
}

// A tracker that has no database is explained and never run: the reader is not asked.
func TestReadSkipsATrackerWithNoDatabase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clone")
	writeMeta(t, dir, `{"backend":"dolt","dolt_mode":"embedded"}`)
	ps := &fakePS{reads: map[string]*atomic.Int32{"clone": new(atomic.Int32)}}
	reads := core.ReadProjects(t.Context(), []core.Project{{Name: "clone", Dir: dir}}, ps.SourceFor)
	if reads[0].Err == nil || !strings.Contains(reads[0].Err.Error(), "database was never created") {
		t.Errorf("err %v", reads[0].Err)
	}
	if n := ps.reads["clone"].Load(); n != 0 {
		t.Errorf("the tool was run %d times", n)
	}
}

// One classification for every count of unreadable projects: a clone with no database is not set up (never a failure),
// a really broken tracker is a failure, a read cut off by the time limit is neither. The counts path (doctor, status)
// and the full read go through the same function, so they cannot disagree.
func TestSplitFailureIsOneClassification(t *testing.T) {
	root := t.TempDir()
	clone, broken := filepath.Join(root, "clone"), filepath.Join(root, "broken")
	writeMeta(t, clone, `{"backend":"dolt","dolt_mode":"embedded"}`)
	writeMeta(t, broken, `{"backend":"dolt","dolt_mode":"embedded"}`, "embeddeddolt")
	pc, pb := core.Project{Name: "clone", Dir: clone}, core.Project{Name: "broken", Dir: broken}
	errBoom := errors.New("bd export exited 1")
	reads := []core.ProjectRead{{Project: pc, Err: errBoom}, {Project: pb, Err: errBoom}, {Project: pb, Err: core.ErrNotRead}, {Project: pb}}
	if got := core.Unreadable(reads); len(got) != 1 || !strings.HasPrefix(got[0], "broken: ") {
		t.Errorf("unreadable %q", got)
	}
	if got := core.NotSetUp(reads); len(got) != 1 || !strings.HasPrefix(got[0], "clone: ") {
		t.Errorf("not set up %q", got)
	}
	counts := []core.ProjectCount{{Project: pc, Err: errBoom}, {Project: pb, Err: errBoom}}
	f, ns := core.UnreadableOutcomes(len(counts), func(i int) (core.Project, error) { return counts[i].Project, counts[i].Err })
	if len(f) != 1 || len(ns) != 1 {
		t.Errorf("counts path %q %q", f, ns)
	}
}
