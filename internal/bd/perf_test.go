package bd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

type barrierTasksRunner struct {
	arrived atomic.Int32
	both    chan struct{}
}

func (b *barrierTasksRunner) Run(ctx context.Context, _ string, args ...string) ([]byte, int, error) {
	if slices.Contains(args, "status") || slices.Contains(args, "list") {
		if b.arrived.Add(1) == 2 {
			close(b.both)
		}
		select {
		case <-b.both:
		case <-ctx.Done():
			return nil, -1, ctx.Err()
		}
	}
	if slices.Contains(args, "status") {
		return []byte(statusJSON), 0, nil
	}
	if slices.Contains(args, "list") {
		return []byte(listJSON), 0, nil
	}
	return []byte(verJSON), 0, nil
}

func TestTasksRunsStatusAndListConcurrently(t *testing.T) {
	r := &barrierTasksRunner{both: make(chan struct{})}
	m := New(Options{Runner: r, LookPath: found, Dir: trackerDir(t), Timeout: 2 * time.Second})
	m.SetFound(core.Found{Bin: "/fake/bd"})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rep, err := m.Tasks(ctx)
	if err != nil {
		t.Fatalf("Tasks with concurrent barrier failed: %v", err)
	}
	if rep.Counts.Total != 5 || len(rep.Recent) != 2 {
		t.Fatalf("unexpected Tasks report: %+v", rep)
	}
}

func TestProjectsFingerprintParallelMatchesSequentialAndDetectsChanges(t *testing.T) {
	if !core.UnixSafeguardsAvailable {
		t.Skip("unix live-state safeguards unavailable")
	}
	t.Chdir(t.TempDir())
	names := make([]string, 16)
	for i := range names {
		names[i] = fmt.Sprintf("proj-%02d", i)
	}
	root := trackers(t, names...)
	withManifest(t, root, names...)

	m := New(Options{
		LookPath: found,
		Runner:   newFake(),
		Where:    func() ([]string, []string) { return []string{root}, nil },
	})
	m.SetFound(core.Found{Bin: "/fake/bd"})

	got, err := m.ProjectsFingerprint(context.Background())
	if err != nil {
		t.Fatalf("ProjectsFingerprint failed: %v", err)
	}

	// Verify exact parity with sequential hashing order.
	h := sha256.New()
	for _, p := range m.Found().Projects {
		fp, err := m.SourceFor(p).(projectSource).Fingerprint(context.Background())
		if err != nil {
			t.Fatalf("single fingerprint %s: %v", p.Dir, err)
		}
		h.Write([]byte(p.Dir + "\x00" + fp + "\x00"))
	}
	want := hex.EncodeToString(h.Sum(nil)[:8])
	if got != want {
		t.Fatalf("ProjectsFingerprint = %q, want sequential hash %q", got, want)
	}

	// Mutating one project manifest must change the combined fingerprint.
	manPath := filepath.Join(root, "proj-11", ".beads", "embeddeddolt", "db", ".dolt", "noms", "manifest")
	if err := os.WriteFile(manPath, []byte("v2:proj-11"), 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := m.ProjectsFingerprint(context.Background())
	if err != nil {
		t.Fatalf("ProjectsFingerprint after update failed: %v", err)
	}
	if after == got {
		t.Fatalf("ProjectsFingerprint did not move after manifest change (%q)", after)
	}

	// Corrupting one tracker's metadata to server mode must return ErrNoFingerprint.
	if err := os.WriteFile(filepath.Join(root, "proj-03", ".beads", "metadata.json"), []byte(`{"dolt_mode":"server","dolt_database":"db"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ProjectsFingerprint(context.Background()); !errors.Is(err, core.ErrNoFingerprint) {
		t.Fatalf("ProjectsFingerprint with server-mode tracker err = %v, want ErrNoFingerprint", err)
	}
}

type blockingCountRunner struct {
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (b *blockingCountRunner) Run(ctx context.Context, _ string, args ...string) ([]byte, int, error) {
	if b.calls.Add(1) == 1 {
		close(b.started)
	}
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, -1, ctx.Err()
	}
	return []byte(statusJSON), 0, nil
}

func TestCachedCountsCoalescesConcurrentReads(t *testing.T) {
	if !core.UnixSafeguardsAvailable {
		t.Skip("unix live-state safeguards unavailable")
	}
	root := trackers(t, "alpha")
	withManifest(t, root, "alpha")
	dir := filepath.Join(root, "alpha")

	br := &blockingCountRunner{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	m := New(Options{LookPath: found, Runner: br, Dir: dir, Timeout: 2 * time.Second})
	m.SetFound(core.Found{Bin: "/fake/bd"})

	const callers = 6
	var wg sync.WaitGroup
	errs := make([]error, callers)
	totals := make([]int, callers)

	// Start leader first so we deterministically wait until the singleflight entry is active.
	wg.Add(1)
	go func() {
		defer wg.Done()
		c, err := m.cachedCounts(context.Background(), dir, m)
		totals[0], errs[0] = c.Total, err
	}()
	<-br.started

	for i := 1; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			c, err := m.cachedCounts(context.Background(), dir, m)
			totals[idx], errs[idx] = c.Total, err
		}(i)
	}
	time.Sleep(20 * time.Millisecond)
	close(br.release)
	wg.Wait()

	for i := range callers {
		if errs[i] != nil || totals[i] != 5 {
			t.Fatalf("caller %d = (total=%d, err=%v), want (5, nil)", i, totals[i], errs[i])
		}
	}
	if got := br.calls.Load(); got != 1 {
		t.Fatalf("concurrent cachedCounts ran bd status %d times, want 1", got)
	}

	// Follow-up read hits warm memo cache (still 1 call).
	c, err := m.cachedCounts(context.Background(), dir, m)
	if err != nil || c.Total != 5 || br.calls.Load() != 1 {
		t.Fatalf("warm cachedCounts = (%+v, %v), calls=%d", c, err, br.calls.Load())
	}
}
