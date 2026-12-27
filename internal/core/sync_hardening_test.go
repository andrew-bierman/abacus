package core_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A server stays up and keeps refreshing: a project that failed once is tried again after the short memory, even though
// the disk remembers the failure for the next command line.
func TestALongLivedProcessRetriesAFailedProjectSoon(t *testing.T) {
	now := time.Unix(5000, 0)
	disk := core.DiskSnapshotStore{Dir: t.TempDir(), Version: "t", Now: func() time.Time { return now }}
	disk.SaveFailure("/p", "fp", errors.New("locked"))
	soon, ok := core.RetrySoon(disk).(core.DiskSnapshotStore)
	if !ok {
		t.Fatal("not the disk store")
	}
	if _, kept := soon.LoadFailure("/p", "fp"); !kept {
		t.Error("forgotten at once")
	}
	now = now.Add(core.FailureMemoTTL + time.Second)
	if _, kept := soon.LoadFailure("/p", "fp"); kept {
		t.Error("still remembered past the short memory")
	}
	if _, kept := disk.LoadFailure("/p", "fp"); !kept {
		t.Error("a command line keeps the long one")
	}
	if core.RetrySoon(nil) != nil {
		t.Error("no store stays no store")
	}
}

// The merged snapshot names what it could not read, so missing tasks are not taken for deleted ones.
func TestMergeProjectsNamesTheUnreadProjects(t *testing.T) {
	broken := t.TempDir() // a tracker with a database, so it is a failure and not "not set up"
	if err := os.MkdirAll(filepath.Join(broken, ".beads", "embeddeddolt"), 0o755); err != nil {
		t.Fatal(err)
	}
	snap := core.MergeProjects([]core.ProjectRead{
		{Project: core.Project{Name: "ok"}, Snapshot: core.TaskSnapshot{Issues: []core.TaskIssue{{ID: "t-1"}}}},
		{Project: core.Project{Name: "bad", Dir: broken}, Err: errors.New("locked")},
		{Project: core.Project{Name: "late"}, Err: fmt.Errorf("%w: x", core.ErrNotRead)},
	})
	if !slices.Equal(snap.Unread, []string{"bad", "late"}) || len(snap.Issues) != 1 {
		t.Fatalf("%q, %d issues", snap.Unread, len(snap.Issues))
	}
}

func TestExecTimeoutIsOnlyEverRaised(t *testing.T) {
	ctx := context.Background()
	if d := core.ExecTimeout(ctx, time.Second); d != time.Second {
		t.Error(d)
	}
	if d := core.ExecTimeout(core.WithExecTimeout(ctx, time.Minute), time.Second); d != time.Minute {
		t.Error(d)
	}
	if d := core.ExecTimeout(core.WithExecTimeout(ctx, time.Millisecond), time.Second); d != time.Second {
		t.Error(d)
	}
}
