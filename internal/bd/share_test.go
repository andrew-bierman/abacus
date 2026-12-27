package bd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// heldRun holds every export until release is closed.
type heldRun struct {
	countRun
	release chan struct{}
}

func (h *heldRun) Run(ctx context.Context, bin string, args ...string) ([]byte, int, error) {
	out, exit, err := h.countRun.Run(ctx, bin, args...)
	if len(args) == 4 && args[3] == "export" {
		select {
		case <-h.release:
		case <-ctx.Done():
			return nil, -1, ctx.Err()
		}
	}
	return out, exit, err
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
}

// Two reads of one tracker at one fingerprint are one export; with no fingerprint each runs its own; a reader
// whose leader gave up runs the read itself.
func TestConcurrentReadsOfOneTrackerShareOneExport(t *testing.T) {
	t.Chdir(t.TempDir())
	root := trackers(t, "alpha", "plain")
	withManifest(t, root, "alpha")
	for _, tc := range []struct {
		dir           string
		cancel        bool
		started, want int32
	}{{"alpha", false, 1, 1}, {"plain", false, 2, 2}, {"alpha", true, 1, 2}} {
		run := &heldRun{countRun: countRun{exportRun: exportRun{*newFake()}}, release: make(chan struct{})}
		m := New(Options{LookPath: found, Runner: run, Dir: filepath.Join(root, tc.dir)})
		m.Detect(context.Background())
		lctx, cancel := context.WithCancel(context.Background())
		errs := make(chan error, 2)
		read := func(ctx context.Context) {
			s, err := m.Snapshot(ctx)
			if err == nil && len(s.Issues) != 1 {
				err = os.ErrInvalid
			}
			errs <- err
		}
		go read(lctx)
		waitFor(t, func() bool { return run.exports.Load() == 1 })
		go read(context.Background())
		time.Sleep(20 * time.Millisecond) // the second is waiting (or running its own)
		waitFor(t, func() bool { return run.exports.Load() == tc.started })
		if tc.cancel {
			cancel()
			waitFor(t, func() bool { return run.exports.Load() == 2 })
		}
		close(run.release)
		bad := 0
		for range 2 {
			if <-errs != nil {
				bad++
			}
		}
		cancel()
		if run.exports.Load() != tc.want || (bad == 1) != tc.cancel {
			t.Errorf("%+v: %d exports, %d failed", tc, run.exports.Load(), bad)
		}
	}
}

func TestProjectsFingerprint(t *testing.T) {
	if !core.UnixSafeguardsAvailable {
		t.Skip("no fingerprint on this platform")
	}
	t.Chdir(t.TempDir())
	root := trackers(t, "alpha", "beta")
	withManifest(t, root, "alpha", "beta")
	m := New(Options{LookPath: found, Runner: &exportRun{*newFake()}, Where: func() ([]string, []string) { return []string{root}, nil }})
	ctx := context.Background()
	fp := func() (string, error) { return m.ProjectsFingerprint(ctx) }
	a, err := fp()
	if err != nil || a == "" {
		t.Fatalf("%q %v", a, err)
	}
	if err := os.WriteFile(filepath.Join(root, "beta", ".beads", "embeddeddolt", "db", ".dolt", "noms", "manifest"), []byte("v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := fp(); err != nil || b == a {
		t.Fatalf("a write moves it: %q %v", b, err)
	}
	if err := os.WriteFile(filepath.Join(root, "beta", ".beads", "metadata.json"), []byte(`{"dolt_mode":"server"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fp(); err == nil {
		t.Fatal("a server-mode tracker can only be checked by reading it")
	}
}

// A tracker switched while an export runs does not relabel it: the snapshot is named and keyed as the tracker it was
// read from, for the caller and for everyone sharing the read.
func TestASwitchDuringAnExportKeepsTheSnapshotsOwnTracker(t *testing.T) {
	t.Chdir(t.TempDir())
	root := trackers(t, "alpha", "beta")
	withManifest(t, root, "alpha", "beta")
	alpha, beta := filepath.Join(root, "alpha"), filepath.Join(root, "beta")
	ref := &core.TrackerRef{}
	ref.Set(alpha)
	run := &heldRun{countRun: countRun{exportRun: exportRun{*newFake()}}, release: make(chan struct{})}
	m := New(Options{LookPath: found, Runner: run, Ref: ref})
	m.Detect(context.Background())
	type answer struct {
		snap core.TaskSnapshot
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		s, err := m.Snapshot(context.Background())
		got <- answer{s, err}
	}()
	waitFor(t, func() bool { return run.exports.Load() == 1 })
	if err := m.SetTrackerDir(beta); err != nil {
		t.Fatal(err)
	}
	close(run.release)
	a := <-got
	if a.err != nil || len(a.snap.Issues) != 1 || a.snap.Issues[0].ID != "alpha-1" {
		t.Fatalf("%+v %v", a.snap, a.err)
	}
	if a.snap.Tracker != "alpha" || a.snap.Root != alpha {
		t.Errorf("alpha's tasks are labelled %q at %q", a.snap.Tracker, a.snap.Root)
	}
}
