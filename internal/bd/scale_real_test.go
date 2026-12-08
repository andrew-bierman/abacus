package bd

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// TestRealGlobalSourceScale is the load the terminal cockpit does when A switches to all workspaces, against a
// real tree of real bd trackers, headless: scan, cold read (a bd process each), then refreshes with nothing
// changed. It only runs when ABACUS_SCALE_TREE names a tree made by scripts/gen-scale-trackers.sh (the folder
// that holds `tree`), because the cold read runs one bd per tracker. Run it with an isolated HOME:
//
//	ABACUS_SCALE_TREE=$HOME/.cache/abacus-scale/n1000/tree go test -run TestRealGlobalSourceScale -v -timeout 30m ./internal/bd
func TestRealGlobalSourceScale(t *testing.T) {
	root := os.Getenv("ABACUS_SCALE_TREE")
	if root == "" {
		t.Skip("set ABACUS_SCALE_TREE to a generated tree (scripts/gen-scale-trackers.sh) to run")
	}
	m := New(Options{})
	f, absent := m.Find("bd", "", exec.LookPath)
	if absent != "" {
		t.Skipf("bd is not usable here: %s", absent)
	}
	m.SetFound(f)
	g := &core.GlobalSource{Source: m, Where: func() ([]string, []string, error) { return []string{root}, nil, nil }}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	t0 := time.Now()
	disc := m.DiscoverProjects([]string{root}, nil)
	t.Logf("scan: %d workspaces, truncated=%v, notes=%d, %s", len(disc.Projects), disc.Truncated, len(disc.Notes), time.Since(t0).Round(time.Millisecond))

	t0 = time.Now()
	snap, err := g.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("cold read: %d tasks, %d warnings, %s", len(snap.Issues), len(snap.Warnings), time.Since(t0).Round(time.Millisecond))
	if len(snap.Issues) == 0 {
		t.Fatalf("nothing was read: %v", snap.Warnings[:min(3, len(snap.Warnings))])
	}

	for i := 0; i < 3; i++ {
		t0 = time.Now()
		fp, _ := g.Fingerprint(ctx)
		tf := time.Since(t0)
		t0 = time.Now()
		s2, err := g.Snapshot(ctx)
		if err != nil || len(s2.Issues) != len(snap.Issues) {
			t.Fatalf("warm refresh: %d tasks (want %d), %v", len(s2.Issues), len(snap.Issues), err)
		}
		t.Logf("refresh %d: fingerprint %s (%s), snapshot with nothing changed %s", i+1, fp, tf.Round(time.Millisecond), time.Since(t0).Round(time.Millisecond))
	}
}
