package core_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// timing sets short deadlines and restores them.
func timing(t *testing.T, detect, retry time.Duration) {
	t.Helper()
	od, or, ow := core.DetectDeadline, core.DetectRetryDeadline, core.PreparingWait
	core.DetectDeadline, core.DetectRetryDeadline, core.PreparingWait = detect, retry, 2*time.Second
	t.Cleanup(func() { core.DetectDeadline, core.DetectRetryDeadline, core.PreparingWait = od, or, ow })
}

// fn is a module whose Detect is a function of the attempt number (1-based) and its context.
type fn struct {
	*modtest.Fake
	calls atomic.Int32
	f     func(n int, ctx context.Context) core.Detection
}

func (m *fn) Detect(ctx context.Context) core.Detection { return m.f(int(m.calls.Add(1)), ctx) }

func blockUntilDone(ctx context.Context) core.Detection {
	<-ctx.Done()
	return core.Detection{State: core.Broken, Detail: "x could not run: timed out after 10s"}
}

func TestDetectRetriesATimedOutProbeOnceWithALongerDeadline(t *testing.T) {
	timing(t, 100*time.Millisecond, 2*time.Second)
	m := &fn{Fake: &modtest.Fake{IDStr: "slow"}, f: func(n int, ctx context.Context) core.Detection {
		if n == 1 {
			return blockUntilDone(ctx) // reports Broken the moment its deadline expires
		}
		time.Sleep(300 * time.Millisecond) // slower than the first deadline, inside the second
		return core.Detection{State: core.Ready, Version: "1"}
	}}
	d := core.NewRegistry(m).Detect(context.Background())[0].Detection
	if d.State != core.Ready || m.calls.Load() != 2 {
		t.Fatalf("want ready after one retry, got %+v after %d calls", d, m.calls.Load())
	}
}

func TestDetectDoesNotRetryAnAnswerOrACancel(t *testing.T) {
	timing(t, 100*time.Millisecond, 2*time.Second)
	broken := &fn{Fake: &modtest.Fake{IDStr: "b"}, f: func(int, context.Context) core.Detection {
		return core.Detection{State: core.Broken, Detail: "exited 3"} // a real failure, not a timeout
	}}
	d := core.NewRegistry(broken).Detect(context.Background())[0].Detection
	if d.State != core.Broken || broken.calls.Load() != 1 {
		t.Fatalf("a genuine failure is not retried: %+v, %d calls", d, broken.calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	hang := &fn{Fake: &modtest.Fake{IDStr: "h"}, f: func(_ int, c context.Context) core.Detection { cancel(); return blockUntilDone(c) }}
	core.NewRegistry(hang).Detect(ctx)
	if hang.calls.Load() != 1 {
		t.Fatalf("a canceled detection is not retried: %d calls", hang.calls.Load())
	}
}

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

func TestDetectSettledWaitsForPreparingThenGivesUp(t *testing.T) {
	timing(t, time.Second, time.Second)
	m := &fn{Fake: &modtest.Fake{IDStr: "p"}, f: func(n int, _ context.Context) core.Detection {
		if n < 3 {
			return core.Detection{State: core.Preparing, Detail: "starting"}
		}
		return core.Detection{State: core.Ready}
	}}
	if d := core.NewRegistry(m).DetectSettled(context.Background())[0].Detection; d.State != core.Ready || m.calls.Load() != 3 {
		t.Fatalf("%+v after %d", d, m.calls.Load())
	}
	core.PreparingWait = 300 * time.Millisecond
	stuck := &fn{Fake: &modtest.Fake{IDStr: "s"}, f: func(int, context.Context) core.Detection { return core.Detection{State: core.Preparing} }}
	start := time.Now()
	d := core.NewRegistry(stuck).DetectSettled(context.Background())[0].Detection
	if d.State != core.Preparing || time.Since(start) > 2*time.Second {
		t.Fatalf("the wait is bounded and the answer stays preparing: %+v in %v", d, time.Since(start))
	}
}

func TestPreparingIsNotAFailureAnywhere(t *testing.T) {
	embeddedIn(t)
	e := core.Entry{Module: &modtest.Fake{IDStr: "lambe"}, Detection: core.Detection{State: core.Preparing, Detail: "Starting for the first time."}}
	r := core.DoctorReport(context.Background(), "t", []core.Entry{e})
	if r.ExitCode() != core.ExitOK {
		t.Fatal("doctor must not fail while a tool is preparing")
	}
	if c := r.Modules[0].Checks[0]; c.Status != core.StatusWarn {
		t.Fatalf("%+v", c)
	}
	o := r.Overview
	if o.Ready || !strings.Contains(o.Headline, "preparing") || o.Tools[0].Label() != "preparing" {
		t.Fatalf("%+v", o)
	}
	if b := o.Bundled; len(b.Preparing) != 1 || len(b.Unusable) != 0 || !strings.Contains(b.Line, "preparing") {
		t.Fatalf("%+v", b)
	}
}

func TestExecTimeoutCanBeRaisedPerContextButNeverLowered(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep")
	}
	r := core.ExecRunner{Timeout: 100 * time.Millisecond}
	if _, _, err := r.Run(context.Background(), sleep, "0.4"); err == nil {
		t.Fatal("want a timeout")
	}
	if _, _, err := r.Run(core.WithExecTimeout(context.Background(), 5*time.Second), sleep, "0.4"); err != nil {
		t.Fatalf("a raised timeout must let it finish: %v", err)
	}
	if _, _, err := r.Run(core.WithExecTimeout(context.Background(), time.Millisecond), sleep, "0.05"); err != nil {
		t.Fatalf("a lower value must not shorten the runner's own timeout: %v", err)
	}
}

// A probe that reports its own cancellation as Broken races the registry's own deadline branch;
// whichever wins, the timeout must be retried (a guard against only one path being handled).
//
// The attempt is told apart by its deadline, not by call order: with a 1ms first deadline the first
// attempt's goroutine can start after the retry's, and an arrival-order counter then hands the
// timeout to the retry (which blocks for its whole second).
func TestTimeoutIsRetriedWhicheverWayItSurfaces(t *testing.T) {
	timing(t, time.Millisecond, time.Second)
	for i := 0; i < 100; i++ {
		m := &fn{Fake: &modtest.Fake{IDStr: "r"}, f: func(_ int, c context.Context) core.Detection {
			if dl, _ := c.Deadline(); time.Until(dl) < 500*time.Millisecond { // the short first attempt
				return blockUntilDone(c)
			}
			return core.Detection{State: core.Ready}
		}}
		if d := core.NewRegistry(m).Detect(context.Background())[0].Detection; d.State != core.Ready {
			t.Fatalf("round %d: %+v after %d calls", i, d, m.calls.Load())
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
	f, err := os.OpenFile(core.LockPath(root), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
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

func TestDetectSettledBoundIncludesTheTimeDetectionsTake(t *testing.T) {
	timing(t, 2*time.Second, 2*time.Second)
	core.PreparingWait = 400 * time.Millisecond
	m := &fn{Fake: &modtest.Fake{IDStr: "p"}, f: func(n int, c context.Context) core.Detection {
		if n == 1 {
			return core.Detection{State: core.Preparing}
		}
		<-c.Done() // every re-detection hangs
		return core.Detection{State: core.Broken, Detail: "timed out"}
	}}
	start := time.Now()
	d := core.NewRegistry(m).DetectSettled(context.Background())[0].Detection
	if el := time.Since(start); el > 1500*time.Millisecond || d.State != core.Preparing {
		t.Fatalf("one global bound, and the honest answer stays: %+v after %v", d, el)
	}
}
