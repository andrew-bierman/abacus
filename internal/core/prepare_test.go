package core_test

import (
	"context"
	"os/exec"
	"strings"
	"sync/atomic"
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
	t.Setenv(core.ToolsDirEnv, t.TempDir())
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
	if b := o.Addons; len(b.Preparing) != 1 || len(b.Unusable) != 0 || !strings.Contains(b.Line, "preparing") {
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
