package serve_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/core"
)

// blockedDetectTasks is the Tasks provider with a detection that does not answer until it is let go.
type blockedDetectTasks struct {
	*tasksMod
	entered chan struct{} // one value when a detection has begun
	release chan struct{}
}

func (b blockedDetectTasks) Detect(ctx context.Context) core.Detection {
	select {
	case b.entered <- struct{}{}:
	default:
	}
	<-b.release
	return b.tasksMod.Detect(ctx)
}

// blockedDetectClient is a ready client whose Tasks tool is still being detected, for as long as the test runs.
func blockedDetectClient(t *testing.T) (*client, blockedDetectTasks) {
	t.Helper()
	f := newFixture(t)
	b := blockedDetectTasks{tasksMod: f.tasks, entered: make(chan struct{}, 1), release: make(chan struct{})}
	t.Cleanup(func() { close(b.release) })
	f.cfg.Build = func() *core.Registry { return core.NewRegistry(lambe.NewDemo(), f.leases, b, f.board) }
	c := startClient(t, f.cfg)
	c.init()
	return c, b
}

// A read whose deadline or cancel lands while its tool is still being detected is "timeout": the detection gives
// up with the request and calls the tool "preparing", and that guess must not be answered as not_connected, or as
// a report that says nothing is connected.
func TestAReadThatEndsDuringDetectionIsATimeout(t *testing.T) {
	for _, method := range []string{"tasks.list", "tasks.summary"} {
		t.Run("deadline/"+method, func(t *testing.T) {
			c, _ := blockedDetectClient(t)
			e := c.call(method, nil, 150).wantErr(t, core.CodeTimeout)
			if !e.Data.Retryable || !strings.Contains(e.Message, "out of time") {
				t.Errorf("deadline: %+v", e)
			}
		})
	}
	t.Run("cancel", func(t *testing.T) {
		c, b := blockedDetectClient(t)
		id := c.send("tasks.list", nil)
		<-b.entered
		c.cancel(id)
		e := c.await(id).wantErr(t, core.CodeTimeout)
		if e.Code != -32800 || !e.Data.Retryable {
			t.Errorf("cancelled: %+v", e)
		}
	})
}

// countSnapshots counts the tracker reads from here on; with hold, the first of them waits until it is let go
// (started says it has begun).
func countSnapshots(f *fixture, hold bool) (reads *atomic.Int32, started, release chan struct{}) {
	reads, started, release = new(atomic.Int32), make(chan struct{}), make(chan struct{})
	f.tasks.mu.Lock()
	f.tasks.snapHook = func(ctx context.Context) error {
		if reads.Add(1) == 1 && hold {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	f.tasks.mu.Unlock()
	return reads, started, release
}

// A read in flight across a write may hold the tracker as it was before the write. It is answered, but it is not
// kept: a later read that accepts a kept one (max_age_ms) reads the tracker again.
func TestAReadInFlightAcrossAWriteIsNotKept(t *testing.T) {
	c, f := readyClient(t)
	p := plan(t, c, "plan.task.update", map[string]any{"id": "ac-12", "title": "renamed"})
	reads, started, release := countSnapshots(f, true)
	id := c.send("tasks.list", nil)
	<-started
	apply(t, c, p.PlanID) // the write drops what is kept, while the list is still reading
	close(release)
	if m := c.await(id); m.Error != nil {
		t.Fatalf("the list in flight: %+v", m.Error)
	}
	before := reads.Load()
	aged := map[string]any{"max_age_ms": 60000}
	if m := c.call("tasks.list", aged); m.Error != nil {
		t.Fatal(m.Error)
	}
	if got := reads.Load() - before; got != 1 {
		t.Fatalf("%d tracker reads for a max_age_ms list after a write: the read that began before the write was served", got)
	}
	// that read began after the write, so it is kept
	if m := c.call("tasks.list", aged); m.Error != nil {
		t.Fatal(m.Error)
	}
	if got := reads.Load() - before; got != 1 {
		t.Fatalf("%d tracker reads: a read that began after the write must be kept", got)
	}
}

// deadline_ms is checked as it was sent: a value so large that its nanoseconds wrap around must not pass as a
// small deadline.
func TestDeadlineBoundsAreCheckedBeforeTheyAreScaled(t *testing.T) {
	c, _ := readyClient(t)
	max := c.init().Capabilities.Limits.MaxDeadlineMS
	if max != 600000 {
		t.Fatalf("max deadline %d", max)
	}
	ask := func(id int, deadline string) rpcMsg {
		t.Helper()
		key := c.expect(fmt.Sprint(id))
		c.raw(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"version","deadline_ms":%s}`, id, deadline))
		return c.await(key)
	}
	// 18446744073710 ms is just past 2^64 ns: multiplied first, it wrapped to under a millisecond and was accepted
	for i, bad := range []string{"18446744073710", "0", "-1", fmt.Sprint(max + 1), "9223372036854775807", "-9223372036854775808"} {
		e := ask(900+i, bad).wantErr(t, core.CodeUsage)
		if e.Code != -32602 || !strings.Contains(e.Message, "deadline_ms is 1 to 600000") {
			t.Errorf("deadline_ms %s: %+v", bad, e)
		}
	}
	if m := ask(950, fmt.Sprint(max)); m.Error != nil {
		t.Errorf("deadline_ms %d (the most): %+v", max, m.Error)
	}
}

// When the tracker's own fingerprint moved but no row did, the state kept under the client's token is tied to the
// new fingerprint: the next tasks.since with that token is answered without reading the tracker.
func TestTasksSinceRenewsTheCheapFingerprintOfAKeptState(t *testing.T) {
	c, f := readyClient(t)
	f.tasks.setFP("a", nil)
	base := since(t, c, "")
	reads, _, _ := countSnapshots(f, false)
	unchanged := func(what string, wantReads int32) {
		t.Helper()
		got := since(t, c, base.Fingerprint)
		if got.Kind != core.SinceDelta || got.Fingerprint != base.Fingerprint || len(got.Rows)+len(got.Removed) != 0 || got.Total != base.Total {
			t.Fatalf("%s: %+v", what, got)
		}
		if n := reads.Load(); n != wantReads {
			t.Fatalf("%s: %d tracker reads, want %d", what, n, wantReads)
		}
	}
	unchanged("same fingerprint", 0)
	f.tasks.setFP("b", nil)                       // something was written, and no row changed
	unchanged("the fingerprint moved", 1)         // read once, to see that
	unchanged("the fingerprint moved, again", 1)  // and not again
	unchanged("the fingerprint moved, thrice", 1) //
}
