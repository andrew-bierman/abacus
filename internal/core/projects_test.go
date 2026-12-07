package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func names(d core.ProjectDiscovery) []string {
	var n []string
	for _, p := range d.Projects {
		n = append(n, p.Name)
	}
	return n
}

// The scan finds trackers at any depth up to the cap, skips dependency and hidden folders, never enters a
// tracker it found, never follows a symlink out of the root, and names clashes apart.
func TestDiscoverProjects(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mkTracker(t, filepath.Join(root, "a"))
	mkTracker(t, filepath.Join(root, "work", "b"))
	mkTracker(t, filepath.Join(root, "work", "deep", "x", "y", "tooDeep")) // depth 5: past the cap
	mkTracker(t, filepath.Join(root, "node_modules", "pkg"))
	mkTracker(t, filepath.Join(root, ".hidden", "h"))
	mkTracker(t, filepath.Join(root, "a", "nested")) // inside a tracker: not listed
	mkTracker(t, filepath.Join(root, "one", "api"))
	mkTracker(t, filepath.Join(root, "two", "api"))
	mkTracker(t, filepath.Join(outside, "escaped"))
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	d := core.DiscoverProjects([]string{root}, nil)
	got := strings.Join(names(d), ",")
	if got != "a,api (one),api (two),b" {
		t.Errorf("projects %q (notes %v)", got, d.Notes)
	}
	if d.Truncated {
		t.Error("nothing hit a limit")
	}
}

func TestDiscoverProjectsLimitsAndExtras(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < core.MaxProjects+5; i++ {
		mkTracker(t, filepath.Join(root, "p", string(rune('a'+i%26))+strings.Repeat("x", i/26), "t"))
	}
	d := core.DiscoverProjects([]string{root}, nil)
	if len(d.Projects) != core.MaxProjects || !d.Truncated {
		t.Errorf("%d projects, truncated %v", len(d.Projects), d.Truncated)
	}
	// an extra (recent) tracker outside the roots is listed once, marked recent; a non-tracker is dropped
	other := mkTracker(t, filepath.Join(t.TempDir(), "elsewhere"))
	d = core.DiscoverProjects([]string{mkTracker(t, filepath.Join(t.TempDir(), "r"))}, []string{other, other, t.TempDir()})
	if len(d.Projects) != 2 || d.Projects[0].Source != "recent" && d.Projects[1].Source != "recent" {
		t.Errorf("%+v", d.Projects)
	}
	// a root that is missing is a note, not an error
	if d := core.DiscoverProjects([]string{filepath.Join(root, "nope")}, nil); len(d.Projects) != 0 || len(d.Notes) != 1 {
		t.Errorf("%+v", d)
	}
}

func TestResolveRootsPrecedence(t *testing.T) {
	cfg := core.Config{Roots: []string{"/from/config"}}
	for _, c := range []struct {
		flag []string
		env  string
		want string
	}{
		{[]string{"/f"}, "/e", "/f"}, {nil, "/e1" + string(os.PathListSeparator) + "/e2", "/e1,/e2"}, {nil, "", "/from/config"},
	} {
		got, err := core.ResolveRoots(c.flag, c.env, cfg)
		if err != nil || strings.Join(got, ",") != c.want {
			t.Errorf("%+v: %v %v", c, got, err)
		}
	}
	if _, err := core.ResolveRoots(nil, "", core.Config{}); !errors.Is(err, core.ErrNoRoots) {
		t.Errorf("no roots: %v", err)
	}
	if _, err := core.ResolveRoots([]string{"relative"}, "", cfg); err == nil {
		t.Error("a relative root must be refused")
	}
}

type fakeSrc struct {
	snap  core.TaskSnapshot
	err   error
	delay time.Duration
	live  *atomic.Int32
	peak  *atomic.Int32
}

func (f fakeSrc) Snapshot(context.Context) (core.TaskSnapshot, error) {
	n := f.live.Add(1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	time.Sleep(f.delay)
	f.live.Add(-1)
	return f.snap, f.err
}

// Reads run at most ProjectReaders at once, one failure does not hide the others, and the merge qualifies
// every id and dependency target so colliding ids stay apart.
func TestReadAndMergeProjects(t *testing.T) {
	var live, peak atomic.Int32
	var ps []core.Project
	for i := 0; i < 12; i++ {
		ps = append(ps, core.Project{Name: string(rune('a' + i)), Dir: "/x"})
	}
	src := func(p core.Project) core.TaskSource {
		f := fakeSrc{live: &live, peak: &peak, delay: 5 * time.Millisecond, snap: core.TaskSnapshot{ReadAt: time.Unix(10, 0), Issues: []core.TaskIssue{
			{ID: "t-1", Title: "one", Status: "open"},
			{ID: "t-2", Title: "two", Status: "open", Deps: []core.TaskDep{{DependsOn: "t-1", Type: "blocks"}}},
		}}}
		if p.Name == "c" {
			f.err = errors.New("boom")
		}
		return f
	}
	reads := core.ReadProjects(context.Background(), ps, src)
	if peak.Load() > core.ProjectReaders || peak.Load() < 2 {
		t.Errorf("peak concurrency %d, want 2..%d", peak.Load(), core.ProjectReaders)
	}
	snap := core.MergeProjects(reads)
	if len(snap.Issues) != 22 || len(snap.Warnings) != 1 || !strings.HasPrefix(snap.Warnings[0], "c: boom") {
		t.Fatalf("%d issues, warnings %v", len(snap.Issues), snap.Warnings)
	}
	ids := map[string]bool{}
	for _, i := range snap.Issues {
		if ids[i.ID] {
			t.Fatalf("duplicate id %s", i.ID)
		}
		ids[i.ID] = true
		if len(i.Deps) == 1 && i.Deps[0].DependsOn != core.QualifiedID(i.Workspace, "t-1") {
			t.Errorf("%s depends on %q", i.ID, i.Deps[0].DependsOn)
		}
	}
	// a cancelled context reads nothing and says so per project
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range core.ReadProjects(ctx, ps[:3], src) {
		if r.Err == nil {
			t.Error("a cancelled read must report an error")
		}
	}
}
