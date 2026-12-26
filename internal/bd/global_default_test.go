package bd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// countRun counts exports (the expensive read) across the concurrent per-tracker readers.
type countRun struct {
	exportRun
	exports atomic.Int32
}

func (c *countRun) Run(ctx context.Context, bin string, args ...string) ([]byte, int, error) {
	if len(args) == 4 && args[3] == "export" {
		c.exports.Add(1)
	}
	return c.exportRun.Run(ctx, bin, args...)
}

// withManifest gives each tracker the embedded-store manifest the change check stats.
func withManifest(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, n := range names {
		meta := filepath.Join(root, n, ".beads", "metadata.json")
		if err := os.WriteFile(meta, []byte(`{"dolt_mode":"embedded","dolt_database":"db"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		man := filepath.Join(root, n, ".beads", "embeddeddolt", "db", ".dolt", "noms")
		if err := os.MkdirAll(man, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(man, "manifest"), []byte("v1:"+n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// With a store, a second read of every tracker (doctor, then status) exports only the trackers that changed.
func TestAllTrackersReadIsCachedByTheChangeCheck(t *testing.T) {
	t.Chdir(t.TempDir())
	root := trackers(t, "alpha", "beta", "gamma")
	withManifest(t, root, "alpha", "beta", "gamma")
	run := &countRun{exportRun: exportRun{*newFake()}}
	m := New(Options{LookPath: found, Runner: run, Store: &core.MemorySnapshotStore{}, Where: func() ([]string, []string) { return []string{root}, nil }})
	m.Detect(context.Background())
	for i := 0; i < 2; i++ {
		if snap, err := m.Snapshot(context.Background()); err != nil || len(snap.Issues) != 3 {
			t.Fatalf("%d issues, %v", len(snap.Issues), err)
		}
	}
	if n := run.exports.Load(); n != 3 {
		t.Fatalf("%d exports for two reads of three unchanged trackers, want 3", n)
	}
	if err := os.WriteFile(filepath.Join(root, "beta", ".beads", "embeddeddolt", "db", ".dolt", "noms", "manifest"), []byte("v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Snapshot(context.Background()); err != nil || run.exports.Load() != 4 {
		t.Fatalf("a changed tracker is read again, the rest are not: %d exports, %v", run.exports.Load(), err)
	}
}

// With trackers shown together there is no single graph: that is said as information, not a failed read.
func TestGraphInsightsAreOnePerProjectWhenTrackersAreShownTogether(t *testing.T) {
	t.Chdir(t.TempDir())
	root := trackers(t, "alpha", "beta")
	m := New(Options{LookPath: found, Runner: &exportRun{*newFake()}, Where: func() ([]string, []string) { return []string{root}, nil }})
	if _, err := m.Export(context.Background()); !errors.Is(err, core.ErrInsightsPerProject) {
		t.Fatalf("%v", err)
	}
	empty := New(Options{LookPath: found, Runner: &exportRun{*newFake()}, Where: func() ([]string, []string) { return []string{t.TempDir()}, nil }})
	if _, err := empty.Export(context.Background()); errors.Is(err, core.ErrInsightsPerProject) || err == nil {
		t.Fatalf("with nothing found it is still the no-tracker error: %v", err)
	}
}

// The exclude setting hides a tracker from the all-workspaces read; include brings one back.
func TestFoundAppliesTheScanRules(t *testing.T) {
	root := trackers(t, "alpha", "beta", "_gamma")
	m := New(Options{LookPath: found, Runner: &exportRun{*newFake()}, Where: func() ([]string, []string) { return []string{root}, nil },
		Rules: core.ScanRules{Exclude: []string{"beta"}, Include: []string{filepath.Join(root, "_gamma")}}})
	d := m.Found()
	var got []string
	for _, p := range d.Projects {
		got = append(got, p.Name)
	}
	if strings.Join(got, ",") != "_gamma,alpha" || d.Excluded != 1 {
		t.Errorf("projects %v, excluded %d", got, d.Excluded)
	}
}

func TestSingleTrackerSnapshotDoesNotDiscoverOrExportWithoutSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	root := trackers(t, "discoverable")
	run := &countRun{exportRun: exportRun{*newFake()}}
	scans := 0
	m := New(Options{LookPath: found, Runner: run, SingleTracker: true, Where: func() ([]string, []string) {
		scans++
		return []string{root}, nil
	}})
	ctx := context.Background()
	m.Detect(ctx)
	_, err := m.Snapshot(ctx)
	var missing *core.NotConnectedError
	if !errors.As(err, &missing) || !strings.Contains(missing.HowToConnect, "--tracker") {
		t.Fatalf("expected a missing tracker with a selector hint: %v", err)
	}
	if scans != 0 || run.exports.Load() != 0 {
		t.Fatalf("unselected tracker: %d discovery calls, %d exports", scans, run.exports.Load())
	}
}

// The recent tasks of the all-projects summary carry what the one-tracker summary's do: without the priority
// every one of them was printed (and sent as JSON) as P0.
func TestTheAllProjectsSummaryKeepsEachRecentTasksFields(t *testing.T) {
	t.Chdir(t.TempDir())
	root := trackers(t, "alpha")
	m := New(Options{LookPath: found, Runner: &fullExport{*newFake()}, Where: func() ([]string, []string) { return []string{root}, nil }})
	m.Detect(context.Background())
	r, err := m.Tasks(context.Background())
	if err != nil || len(r.Recent) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	got := r.Recent[0]
	if got.Priority != 3 || got.Type != "bug" || got.Assignee != "bot-scheduler-01" || got.UpdatedAt == "" {
		t.Errorf("recent task lost fields: %+v", got)
	}
}

// fullExport answers the export with one issue that has every field the summary shows.
type fullExport struct{ fakeRun }

func (e *fullExport) Run(ctx context.Context, bin string, args ...string) ([]byte, int, error) {
	if len(args) == 4 && args[3] == "export" {
		return []byte(`{"id":"a-1","title":"t","status":"open","priority":3,"issue_type":"bug","assignee":"bot-scheduler-01","updated_at":"2026-01-02T03:04:05Z"}` + "\n"), 0, nil
	}
	return e.fakeRun.Run(ctx, bin, args...)
}
