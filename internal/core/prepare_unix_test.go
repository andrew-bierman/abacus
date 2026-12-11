//go:build unix

package core_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

func TestSilentToolIsBrokenOnlyWhenNotFreshlyUnpacked(t *testing.T) {
	timing(t, 50*time.Millisecond, 100*time.Millisecond)
	_, root := embeddedIn(t)
	if _, why := core.ResolveEmbedded("bd"); why != "" {
		t.Fatal(why)
	}
	silent := func() *fn {
		return &fn{Fake: &modtest.Fake{IDStr: "bd"}, f: func(_ int, c context.Context) core.Detection { <-c.Done(); return core.Detection{State: core.Broken} }}
	}
	d := core.NewRegistry(silent()).Detect(context.Background())[0].Detection
	if d.State != core.Preparing || strings.Contains(strings.ToLower(d.Detail), "broken") {
		t.Fatalf("just unpacked and silent must read as preparing: %+v", d)
	}
	// Age the unpack marker: the same silence is now a real problem.
	old := time.Now().Add(-time.Hour)
	for _, m := range mustGlob(t, filepath.Join(root, "*", "*.ok")) {
		if err := os.Chtimes(m, old, old); err != nil {
			t.Fatal(err)
		}
	}
	d = core.NewRegistry(silent()).Detect(context.Background())[0].Detection
	if d.State != core.Broken || !strings.Contains(d.Detail, "timed out") {
		t.Fatalf("an old unpack that is silent is broken: %+v", d)
	}
	// A tool that is not a built-in is never "preparing".
	other := &fn{Fake: &modtest.Fake{IDStr: "other"}, f: func(_ int, c context.Context) core.Detection { <-c.Done(); return core.Detection{State: core.Broken} }}
	if d := core.NewRegistry(other).Detect(context.Background())[0].Detection; d.State != core.Broken {
		t.Fatalf("%+v", d)
	}
}

func mustGlob(t *testing.T, pat string) []string {
	t.Helper()
	m, err := filepath.Glob(pat)
	if err != nil || len(m) == 0 {
		t.Fatalf("glob %s: %v %v", pat, m, err)
	}
	return m
}

// slowWrites makes unpacking take about d in total, far past any detection deadline.
type slowWriter struct {
	io.Writer
	d time.Duration
}

func (s slowWriter) Write(p []byte) (int, error) { time.Sleep(s.d); return s.Writer.Write(p) }

// locating is a built-in module whose detection is only the lookup of its tool.
func locating(id string) *fn {
	return &fn{Fake: &modtest.Fake{IDStr: id}, f: func(int, context.Context) core.Detection {
		if _, why := core.LocateFound(id, "", nil); why != "" {
			return core.Detection{State: core.Absent, Detail: why}
		}
		return core.Detection{State: core.Ready}
	}}
}

func TestUnpackingTimeNeverCountsAgainstDetection(t *testing.T) {
	timing(t, 150*time.Millisecond, 150*time.Millisecond)
	embeddedIn(t)
	t.Cleanup(core.SetExtractWriterForTest(func(w io.Writer) io.Writer { return slowWriter{w, 600 * time.Millisecond} }))
	var notices atomic.Int32
	core.PrepareNotice = func() { notices.Add(1) }
	var last atomic.Int32
	core.PrepareProgress = func(done, total int) { last.Store(int32(done*10 + total)) }
	t.Cleanup(func() { core.PrepareNotice, core.PrepareProgress = nil, nil })
	es := core.NewRegistry(locating("bd"), locating("lambe")).Detect(context.Background())
	for _, e := range es {
		if e.Detection.State != core.Ready {
			t.Fatalf("%s: unpacking slower than the detection deadline must not matter: %+v", e.Module.ID(), e.Detection)
		}
	}
	if notices.Load() != 1 || last.Load() != 22 {
		t.Fatalf("notice %d, progress %d (want one notice and 2 of 2)", notices.Load(), last.Load())
	}
}

func TestTwoStartsAtFirstRunBothEndUpReady(t *testing.T) {
	timing(t, 200*time.Millisecond, 200*time.Millisecond)
	embeddedIn(t)
	t.Cleanup(core.SetExtractWriterForTest(func(w io.Writer) io.Writer { return slowWriter{w, 150 * time.Millisecond} }))
	var wg sync.WaitGroup
	res := make([][]core.Entry, 2)
	for i := range res {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res[i] = core.NewRegistry(locating("bd"), locating("lambe"), locating("beads-lease")).Detect(context.Background())
		}()
	}
	wg.Wait()
	for i, es := range res {
		for _, e := range es {
			if e.Detection.State != core.Ready {
				t.Fatalf("start %d, %s: %+v", i, e.Module.ID(), e.Detection)
			}
		}
	}
}

func TestDetectLeavesTheDeferredBoardToolPackedAwayUnlessAskedFor(t *testing.T) {
	_, root := embeddedIn(t)
	idle := func(id string) *fn {
		return &fn{Fake: &modtest.Fake{IDStr: id}, f: func(int, context.Context) core.Detection { return core.Detection{State: core.Ready} }}
	}
	reg := core.NewRegistry(idle("bd"), idle("board"))
	reg.Detect(context.Background())
	if _, err := os.Stat(filepath.Join(hashDir(t, root), "board")); err == nil {
		t.Fatal("detection must not unpack the Board CLI")
	}
	reg.Prepare(context.Background(), true)
	if _, err := os.Stat(filepath.Join(hashDir(t, root), "board")); err != nil {
		t.Fatalf("Doctor's preparation unpacks it: %v", err)
	}
}

// holdLock takes the extraction lock of the installed set, as another abacus unpacking would.
func holdLock(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	flockExclusive(t, core.LockPath(root))
}

func TestPreparationStopsAtOnceWhenCanceledWhileAnotherAbacusHoldsTheLock(t *testing.T) {
	_, root := embeddedIn(t)
	holdLock(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	core.PrepareEmbedded(ctx, []string{"bd", "lambe", "beads-lease"})
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("a canceled preparation must not wait out the lock: %v", d)
	}
}

func TestPreparationDeadlineBoundsTheLockWaitAcrossAllTools(t *testing.T) {
	_, root := embeddedIn(t)
	holdLock(t, root)
	old := core.PrepareDeadline
	core.PrepareDeadline = 300 * time.Millisecond
	t.Cleanup(func() { core.PrepareDeadline = old })
	start := time.Now()
	core.PrepareEmbedded(context.Background(), []string{"bd", "lambe", "beads-lease"})
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("the preparation deadline covers every tool together: %v", d)
	}
}

func TestPreparationTakesTheLockOnceForAllTools(t *testing.T) {
	embeddedIn(t)
	before := core.LockAcquisitions()
	core.PrepareEmbedded(context.Background(), []string{"bd", "lambe", "beads-lease"})
	if n := core.LockAcquisitions() - before; n != 1 {
		t.Fatalf("lock taken %d times, want once", n)
	}
	for _, tool := range []string{"bd", "lambe", "beads-lease"} {
		if core.ResolvedEmbedded(tool) == "" {
			t.Fatalf("%s not unpacked", tool)
		}
	}
}
