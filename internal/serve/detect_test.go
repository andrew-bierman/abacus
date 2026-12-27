package serve

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// hungMod does not answer its detection until it is let go.
type hungMod struct {
	*modtest.Fake
	calls   *atomic.Int32
	release chan struct{}
}

func (h hungMod) Detect(ctx context.Context) core.Detection {
	h.calls.Add(1)
	select {
	case <-h.release:
	case <-ctx.Done():
	}
	return core.Detection{State: core.Ready}
}

// One hung tool costs its own domain: every request gets the other tools within the grace, they share one
// detection, a waiting request can be cancelled, and the client is told when the last tool is in.
func TestAHungToolDoesNotHoldEveryRequest(t *testing.T) {
	old := detectGrace
	detectGrace = 100 * time.Millisecond
	t.Cleanup(func() { detectGrace = old })
	h := hungMod{&modtest.Fake{IDStr: "hung"}, new(atomic.Int32), make(chan struct{})}
	ok := &modtest.Fake{IDStr: "ok", Det: core.Detection{State: core.Ready}}
	told := make(chan struct{}, 4)
	e := newEngine(Config{EntryTTL: time.Minute, Build: func() *core.Registry { return core.NewRegistry(ok, h) }}, func(n core.ServeNotice) bool {
		if n.Topic == "engine" {
			if !strings.HasPrefix(n.Reason, "the built-in tools are ready") { // what the Mac app looks for
				t.Errorf("reason %q", n.Reason)
			}
			told <- struct{}{}
		}
		return true
	})
	e.prepDone.Store(true)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	e.entries(cancelled) // returns, and does not end the shared detection

	const n = 4
	got := make(chan []core.Entry, n)
	for range n {
		go func() { got <- e.entries(context.Background()) }()
	}
	for range n {
		select {
		case en := <-got:
			if en[0].Detection.State != core.Ready || en[1].Detection.State != core.Preparing {
				t.Errorf("%+v", en)
			}
		case <-time.After(5 * time.Second): // under core.DetectDeadline: only the grace can have answered
			t.Fatal("a request waited for the hung tool")
		}
	}
	if c := h.calls.Load(); c != 1 {
		t.Errorf("%d detections for %d requests", c, n+1)
	}
	close(h.release)
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Fatal("the client was not told that the last tool answered")
	}
	if en := e.entries(context.Background()); en[1].Detection.State != core.Ready || h.calls.Load() != 1 {
		t.Fatalf("%+v after %d detections", en, h.calls.Load())
	}
	select {
	case <-told:
		t.Fatal("told more than once")
	default:
	}
}

// hungTasks is a hung tool that provides Tasks.
type hungTasks struct{ hungMod }

func (hungTasks) Tasks(context.Context) (core.TasksReport, error) { return core.TasksReport{}, nil }

// A request that is about the slow tool waits for it past the grace, instead of answering that it is not
// connected or planning a setup step from a guess; when its time ends first the step is refused.
func TestARequestWaitsForTheToolItIsAbout(t *testing.T) {
	old := detectGrace
	detectGrace = 20 * time.Millisecond
	t.Cleanup(func() { detectGrace = old })
	h := hungTasks{hungMod{&modtest.Fake{IDStr: "hung"}, new(atomic.Int32), make(chan struct{})}}
	e := newEngine(Config{EntryTTL: time.Minute, Build: func() *core.Registry { return core.NewRegistry(h) }}, func(core.ServeNotice) bool { return true })
	e.prepDone.Store(true)

	short, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := e.planSetup(short, []byte(`{"step":"queues"}`)); err == nil || !strings.Contains(err.Error(), "still being checked") {
		t.Errorf("setup planned without the tracker's answer: %v", err)
	}
	if en := e.entries(context.Background(), core.DomainBoard); en[0].Detection.State != core.Preparing {
		t.Errorf("a board request waited for Tasks: %+v", en)
	}
	got := make(chan []core.Entry, 1)
	go func() { got <- e.entries(context.Background(), core.DomainTasks) }()
	select {
	case en := <-got:
		t.Fatalf("answered without the tool it is about: %+v", en)
	case <-time.After(200 * time.Millisecond):
	}
	close(h.release)
	select {
	case en := <-got:
		if en[0].Detection.State != core.Ready {
			t.Fatalf("%+v", en)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not answered after the tool was")
	}
}

type panicReg struct{ *modtest.Fake }

func (panicReg) Agents(context.Context) ([]core.Agent, core.AgentsExtra, error) { panic("bug") }

func TestAPanicInTheAgentsScanDoesNotEndTheServer(t *testing.T) {
	e := newEngine(Config{EntryTTL: time.Minute, Build: func() *core.Registry {
		return core.NewRegistry(panicReg{&modtest.Fake{IDStr: "a", Det: core.Detection{State: core.Ready}}})
	}}, func(core.ServeNotice) bool { return true })
	r, err := e.agentsReport(context.Background())
	if err != nil || len(r.Notes) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}
