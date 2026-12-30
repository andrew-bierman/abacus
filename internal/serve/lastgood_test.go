package serve

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A first paint comes from kept reads without a scan; it must still leave out a workspace that was excluded or
// whose tracker has gone since it was read.
func TestCachedListLeavesOutExcludedAndRemovedWorkspaces(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	cfg := core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}
	if err := cfg.Update(func(c *core.Config) error { return c.Set("exclude", "secret") }); err != nil {
		t.Fatal(err)
	}
	e := newEngine(Config{Config: cfg, Now: func() time.Time { return time.Unix(0, 0).UTC() }}, func(core.ServeNotice) bool { return true })
	for _, name := range []string{"kept", "secret", "removed"} {
		dir := filepath.Join(root, name)
		if name != "removed" {
			if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		e.snaps.Save(dir, "fp", core.TaskSnapshot{Tracker: name, Issues: []core.TaskIssue{{ID: "t-1", Title: name, Status: "open"}}})
	}
	got, err := e.tasksList(false)(context.Background(), []byte(`{"scope":"all","cached":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, r := range got.(core.TaskListReport).Rows {
		titles = append(titles, r.Title)
	}
	if !slices.Equal(titles, []string{"kept"}) {
		t.Fatalf("painted %v", titles)
	}
}

// The first paint of a new process comes from the disk copies without their free text, which it does not show; the
// copy itself stays whole, so a detail opened from that list still has its text with no read of the tracker.
func TestCachedListReadsTheDiskCopySlimAndLeavesItWhole(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("ABACUS_SNAPSHOT_CACHE", "")
	dir := filepath.Join(t.TempDir(), "p")
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}
	e := newEngine(Config{Config: cfg, Now: time.Now}, func(core.ServeNotice) bool { return true })
	src := &countedSource{fp: "a"}
	proj := core.Project{Name: "p", Dir: dir}
	if _, err := snapshotKept(context.Background(), e.diskStore(), proj, src); err != nil {
		t.Fatal(err)
	}
	snap, ok := e.lastGood()
	if !ok || len(snap.Issues) != 1 || snap.Issues[0].Description != "" || !snap.Issues[0].HasDescription {
		t.Fatalf("ok %v, painted %+v", ok, snap)
	}
	whole, err := snapshotKept(context.Background(), e.diskStore(), proj, src)
	if err != nil || src.reads != 1 || whole.Issues[0].Description != "the text" {
		t.Errorf("err %v, %d reads, %+v", err, src.reads, whole)
	}
}
