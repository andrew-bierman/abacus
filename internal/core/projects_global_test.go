package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// onePS is a project source of one project.
type onePS struct {
	p   core.Project
	src core.TaskSource
}

func (o onePS) DiscoverProjects(_, _ []string) core.ProjectDiscovery {
	return core.ProjectDiscovery{Projects: []core.Project{o.p}}
}
func (o onePS) SourceFor(core.Project) core.TaskSource { return o.src }

// dbDir is a project folder whose tracker has a database, so a failed read of it is a failure and not "not set up".
func dbDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "p")
	if err := os.MkdirAll(filepath.Join(d, ".beads", "embeddeddolt"), 0o755); err != nil {
		t.Fatal(err)
	}
	return d
}

func oneGlobal(ps core.ProjectSource, now *time.Time, disk core.SnapshotStore) *core.GlobalSource {
	return &core.GlobalSource{Source: ps, Where: func() ([]string, []string, error) { return []string{"/r"}, nil, nil },
		Now: func() time.Time { return *now }, Disk: disk}
}

// A check that ran out of time says so. A made-up token would look like a change and start a read of everything.
func TestGlobalFingerprintCutShortIsAnErrorNotAChange(t *testing.T) {
	now := time.Unix(6000, 0)
	src := ctxFPSrc{}
	g := oneGlobal(onePS{core.Project{Name: "p", Dir: "/w/p"}, src}, &now, nil)
	if fp, err := g.Fingerprint(context.Background()); err != nil || fp == "" {
		t.Fatalf("%q %v", fp, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if fp, err := g.Fingerprint(ctx); !errors.Is(err, core.ErrFingerprintFailed) || fp != "" {
		t.Errorf("a cancelled check answered %q, %v", fp, err)
	}
}

type ctxFPSrc struct{}

func (ctxFPSrc) Fingerprint(ctx context.Context) (string, error) { return "a", ctx.Err() }
func (ctxFPSrc) Snapshot(context.Context) (core.TaskSnapshot, error) {
	return core.TaskSnapshot{}, nil
}

// A workspace that failed for a moment (a lock, a busy machine) comes back by itself: its own fingerprint does not
// move, so the whole's must until it was read, and the disk's long memory must not hold it back.
func TestGlobalSourceRetriesAFailedWorkspaceWithoutAnyChange(t *testing.T) {
	now := time.Unix(6000, 0)
	var reads atomic.Int32
	var broken atomic.Bool
	broken.Store(true)
	disk := core.DiskSnapshotStore{Dir: filepath.Join(t.TempDir(), "cache"), Version: "t", Now: func() time.Time { return now }}
	g := oneGlobal(onePS{core.Project{Name: "p", Dir: dbDir(t)}, flakySrc{fp: "a", broken: &broken, reads: &reads}}, &now, disk)
	ctx := context.Background()
	if s, err := g.Snapshot(ctx); err != nil || len(s.Unread) != 1 {
		t.Fatalf("unread %v, %v", s.Unread, err)
	}
	fp0, _ := g.Fingerprint(ctx)
	broken.Store(false)
	now = now.Add(core.FailureMemoTTL + time.Second)
	fp1, _ := g.Fingerprint(ctx)
	if fp0 == fp1 {
		t.Error("the fingerprint does not move, so a front-end never tries the failed workspace again")
	}
	if s, err := g.Snapshot(ctx); err != nil || len(s.Issues) != 1 {
		t.Fatalf("not tried again after the short memory: %d issues, unread %v, %v", len(s.Issues), s.Unread, err)
	}
	fp2, _ := g.Fingerprint(ctx)
	now = now.Add(5 * time.Minute)
	if fp3, _ := g.Fingerprint(ctx); fp2 != fp3 {
		t.Error("the fingerprint keeps moving after everything was read")
	}
}

// A folder with no database has nothing to read: it must not make the whole look changed every 30 seconds, but
// a database made in it must.
func TestGlobalFingerprintIsStillWithAFolderThatHasNoDatabase(t *testing.T) {
	now := time.Unix(6000, 0)
	dir := mkTracker(t, filepath.Join(t.TempDir(), "p"))
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte(`{"backend":"dolt","dolt_mode":"embedded"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	g := oneGlobal(onePS{core.Project{Name: "p", Dir: dir}, flakySrc{broken: new(atomic.Bool), reads: new(atomic.Int32)}}, &now, nil)
	ctx := context.Background()
	if _, err := g.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	fp0, _ := g.Fingerprint(ctx)
	now = now.Add(50 * time.Second)
	if fp1, _ := g.Fingerprint(ctx); fp0 != fp1 {
		t.Error("a folder with nothing to read moved the fingerprint")
	}
	if err := os.MkdirAll(filepath.Join(dir, ".beads", "embeddeddolt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if fp2, _ := g.Fingerprint(ctx); fp0 == fp2 {
		t.Error("a database made in the folder did not move the fingerprint")
	}
}
