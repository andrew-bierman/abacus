package bd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// exportRun answers `-C DIR --readonly export` with one issue named after the project folder.
type exportRun struct{ fakeRun }

func (e *exportRun) Run(ctx context.Context, bin string, args ...string) ([]byte, int, error) {
	if len(args) == 4 && args[0] == "-C" && args[2] == "--readonly" && args[3] == "export" {
		n := filepath.Base(args[1])
		return []byte(fmt.Sprintf(`{"id":"%s-1","title":"task in %s","status":"open","priority":2,"issue_type":"task"}`+"\n", n, n)), 0, nil
	}
	return e.fakeRun.Run(ctx, bin, args...)
}

func trackers(t *testing.T, names ...string) (root string) {
	t.Helper()
	root = t.TempDir()
	for _, n := range names {
		d := filepath.Join(root, n, ".beads")
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// Found trackers are all shown together: no guide, no choice asked, and the read is the merged one.
func TestFoundTrackersAreShownTogetherWithNoGuide(t *testing.T) {
	t.Chdir(t.TempDir())
	root := trackers(t, "alpha", "beta", "gamma")
	m := New(Options{LookPath: found, Runner: &exportRun{*newFake()}, Where: func() ([]string, []string) { return []string{root}, nil }})
	m.Detect(context.Background())
	if g := m.Guide(context.Background()); g != nil {
		t.Fatalf("trackers were found: nothing to ask, got %+v", g)
	}
	snap, err := m.Snapshot(context.Background())
	if err != nil || len(snap.Issues) != 3 {
		t.Fatalf("%d issues, %v", len(snap.Issues), err)
	}
	r, err := m.Tasks(context.Background())
	if err != nil || r.Counts.Total != 3 || !strings.Contains(r.Summary, "3 projects found, showing all") {
		t.Fatalf("%+v %v", r, err)
	}
}

// Nothing found is the only time "No project found yet" shows, and it asks for the folder, not a tracker.
func TestNothingFoundAsksForTheProjectFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	empty := t.TempDir()
	m := mod(newFake(), Options{Where: func() ([]string, []string) { return []string{empty}, nil }})
	g := m.Guide(context.Background())
	if g == nil || g.Message != "No project found yet" || !strings.Contains(g.Action, "folder") || strings.Contains(g.Action, "tracker") {
		t.Fatalf("%+v", g)
	}
	if _, ok := core.AsNeedsSetup(func() error { _, err := m.Tasks(context.Background()); return err }()); !ok {
		t.Fatal("Tasks should say it needs setup when nothing is found")
	}
}
