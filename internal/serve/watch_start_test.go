package serve_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
)

// holdFirstSnapshot keeps the first tracker read (the watcher's baseline) waiting until release is called.
func holdFirstSnapshot(m *tasksMod) (held <-chan struct{}, release func()) {
	in, out := make(chan struct{}), make(chan struct{})
	var n atomic.Int32
	m.mu.Lock()
	m.snapHook = func(ctx context.Context) error {
		if n.Add(1) == 1 {
			close(in)
			select {
			case <-out:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	m.mu.Unlock()
	return in, func() { close(out) }
}

// The first read does not wait for the watcher's baseline, and a change between that read and the baseline is
// still announced, with and without a cheap fingerprint.
func TestReadsDoNotWaitForTheWatchAndNoChangeIsLost(t *testing.T) {
	for name, cheap := range map[string]bool{"fingerprint": true, "no fingerprint": false} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if cheap {
				f.tasks.setFP("a", nil)
			} else {
				f.cfg.Build = func() *core.Registry {
					return core.NewRegistry(lambe.NewDemo(), f.leases, noFPTasks{f.tasks}, f.board, fixedAgents{demo.NewAgents()})
				}
			}
			c := startClient(t, f.cfg)
			c.init()
			held, release := holdFirstSnapshot(f.tasks)
			subscribe(t, c, "tasks") // answers while the baseline read is still held
			<-held
			if m := c.call("tasks.list", nil); m.Error != nil {
				t.Fatal(m.Error)
			}
			f.tasks.mu.Lock() // written after the first read, before the watch is ready
			f.tasks.snapGen = 1
			f.tasks.mu.Unlock()
			if cheap {
				f.tasks.setFP("b", nil)
			}
			release()
			if n := wantNote(t, c, "tasks.changed", "tasks"); n.Kind != "full" {
				t.Errorf("%+v", n)
			}
			noNote(t, c, 100*time.Millisecond)
		})
	}
}

// allProjects is a tracker module in the all-projects view: every project has a cheap fingerprint.
type allProjects struct {
	noFPTasks
	fp *atomic.Value
}

func (a allProjects) ProjectsFingerprint(context.Context) (string, error) {
	return a.fp.Load().(string), nil
}

func TestAllProjectsAreWatchedWithoutReadingThem(t *testing.T) {
	f := newFixture(t)
	var fp atomic.Value
	fp.Store("a")
	f.cfg.Build = func() *core.Registry {
		return core.NewRegistry(lambe.NewDemo(), f.leases, allProjects{noFPTasks{f.tasks}, &fp}, f.board, fixedAgents{demo.NewAgents()})
	}
	var reads atomic.Int32
	f.tasks.snapHook = func(context.Context) error { reads.Add(1); return nil }
	c := startClient(t, f.cfg)
	c.init()
	subscribe(t, c, "tasks")
	noNote(t, c, 100*time.Millisecond)
	fp.Store("b")
	if n := wantNote(t, c, "tasks.changed", "tasks"); n.Kind != "full" || n.Fingerprint != "b" {
		t.Errorf("%+v", n)
	}
	if reads.Load() != 0 {
		t.Errorf("the watcher read the trackers %d times", reads.Load())
	}
}

// A cached list of every project answers while a real read holds the tasks lock.
func TestCachedListDoesNotWaitForTheReadInFlight(t *testing.T) {
	c, f := readyClient(t)
	held, release := holdFirstSnapshot(f.tasks)
	defer release()
	c.send("tasks.list", nil)
	<-held
	c.call("tasks.list", map[string]any{"cached": true, "scope": "all"}) // any answer: not queued behind the read
}
