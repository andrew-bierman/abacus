package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// liveMod provides Tasks (with a cheap fingerprint), Agents and, as a hungMod, a detection the test lets go.
type liveMod struct {
	hungTasks
	fp *atomic.Value
}

func (liveMod) Snapshot(context.Context) (core.TaskSnapshot, error) { return core.TaskSnapshot{}, nil }
func (m liveMod) Fingerprint(context.Context) (string, error)       { return m.fp.Load().(string), nil }
func (liveMod) Agents(context.Context) ([]core.Agent, core.AgentsExtra, error) {
	return nil, core.AgentsExtra{}, nil
}

func liveEngine(t *testing.T) (*Engine, liveMod, chan core.ServeNotice) {
	t.Helper()
	oldP, oldS := prepGrace, subscribeGrace
	prepGrace, subscribeGrace = 20*time.Millisecond, 50*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); prepGrace, subscribeGrace = oldP, oldS })
	m := liveMod{hungTasks{hungMod{&modtest.Fake{IDStr: "live"}, new(atomic.Int32), make(chan struct{})}}, new(atomic.Value)}
	m.fp.Store("a")
	notes := make(chan core.ServeNotice, 64)
	e := newEngine(Config{Build: func() *core.Registry { return core.NewRegistry(m) }, AgentsTTL: time.Hour,
		PollBase: 5 * time.Millisecond, PollMax: 20 * time.Millisecond, SlowBase: 5 * time.Millisecond}.withDefaults(),
		func(n core.ServeNotice) bool { notes <- n; return true })
	e.attach(ctx)
	return e, m, notes
}

func subscribeTo(t *testing.T, e *Engine, topic string) core.ServeSubscribed {
	t.Helper()
	res, err := e.subscribe(true)(context.Background(), json.RawMessage(`{"topics":["`+topic+`"]}`))
	if err != nil {
		t.Fatal(err)
	}
	return res.(core.ServeSubscribed)
}

func next(t *testing.T, notes chan core.ServeNotice, topic string) core.ServeNotice {
	t.Helper()
	for {
		select {
		case n := <-notes:
			if n.Topic == topic {
				return n
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s notice", topic)
		}
	}
}

// A client that subscribes while the tools are still being unpacked (a first run), or checked, is watched as soon as
// they are ready: it subscribes once per connection, so "unavailable" would cost it live updates for the session.
func TestSubscribingBeforeTheToolsAreReadyIsNotLost(t *testing.T) {
	for _, phase := range []string{"unpacking", "checking"} {
		t.Run(phase, func(t *testing.T) {
			e, m, notes := liveEngine(t)
			finish := func() { close(m.release) }
			if phase == "unpacking" {
				e.prepStarted.Store(true) // under way, and it does not end until the test says so
				close(m.release)
				finish = func() { e.prepDone.Store(true); close(e.prepCh) }
			} else {
				e.prepDone.Store(true)
				close(e.prepCh)
			}
			start := time.Now()
			if s := subscribeTo(t, e, "tasks"); !slices.Equal(s.Active, []string{"tasks"}) || len(s.Unavailable) != 0 {
				t.Fatalf("%+v", s)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("subscribe took %v", d)
			}
			finish()
			if n := next(t, notes, "tasks"); n.Reason != "baseline" {
				t.Fatalf("%+v", n)
			}
			m.fp.Store("b")
			if n := next(t, notes, "tasks"); n.Fingerprint != "b" {
				t.Fatalf("%+v", n)
			}
		})
	}
}

// When the tools turn out to provide nothing, the topic is given up, so it can be subscribed to again.
func TestATopicNothingProvidesIsDroppedOnceTheToolsAreReady(t *testing.T) {
	e, _, notes := liveEngine(t)
	e.reg = core.NewRegistry(goneMod{hungTasks{hungMod{&modtest.Fake{IDStr: "gone"}, new(atomic.Int32), make(chan struct{})}}})
	e.prepStarted.Store(true)
	if s := subscribeTo(t, e, "tasks"); len(s.Active) != 1 {
		t.Fatalf("%+v", s)
	}
	e.prepDone.Store(true)
	close(e.prepCh)
	if n := next(t, notes, "engine"); !strings.HasPrefix(n.Reason, toolsReady) || !strings.Contains(n.Reason, "tasks") {
		t.Fatalf("%+v", n)
	}
	if s := subscribeTo(t, e, "tasks"); len(s.Active) != 0 || s.Unavailable["tasks"] == "" {
		t.Fatalf("after it was dropped: %+v", s)
	}
}

type goneMod struct{ hungTasks }

func (goneMod) Detect(context.Context) core.Detection { return core.Detection{State: core.Absent} }

// A watcher that fails after it was replaced takes down itself, not its replacement.
func TestAWatcherThatFailsLateLeavesItsReplacement(t *testing.T) {
	e, _, notes := liveEngine(t)
	stopped := false
	old, cur := &watch{cancel: func() {}}, &watch{cancel: func() { stopped = true }}
	e.subs["tasks"] = cur
	e.guard("tasks", old, func() { panic("provider bug") })
	next(t, notes, "engine")
	if e.subs["tasks"] != cur || stopped {
		t.Fatal("the replacement was stopped")
	}
}

// An agents scan made before its tools were ready is an answer for now, not one to keep.
func TestAnAgentsScanBeforeTheToolsAreReadyIsNotKept(t *testing.T) {
	e, m, _ := liveEngine(t)
	close(m.release)
	e.prepStarted.Store(true)
	if r, err := e.agentsReport(context.Background()); err != nil || r.State == core.Connected {
		t.Fatalf("while preparing: %+v %v", r, err)
	}
	e.prepDone.Store(true)
	close(e.prepCh)
	if r, err := e.agentsReport(context.Background()); err != nil || r.State != core.Connected {
		t.Fatalf("once ready: %+v %v", r, err)
	}
}

// A plan's life is measured by the wall clock the client was told, which goes on while the machine sleeps.
func TestAPlanExpiresByTheWallClock(t *testing.T) {
	p := newPlanStore(1, time.Minute, time.Now)
	h := &heldPlan{id: newPlanID()}
	if p.add(h); h.expires != h.expires.Round(0) {
		t.Fatalf("%v keeps a monotonic reading", h.expires)
	}
}

// A client may use an id again, or fill the queue again, as soon as it reads the answer.
func TestAnIDIsFreeBeforeItsAnswerIsSent(t *testing.T) {
	s := New(Config{})
	s.root = context.Background()
	s.initialized.Store(true)
	s.out = make(chan outMsg) // no room and no writer: an answer waits until it is taken
	s.ms["x"] = method{fn: func(context.Context, json.RawMessage) (any, error) { return struct{}{}, nil }}
	s.handleLine([]byte(`{"jsonrpc":"2.0","id":1,"method":"x"}`))
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		held, active := len(s.inflight), s.active
		s.mu.Unlock()
		if held == 0 && active == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d ids and %d places held while the answer waits", held, active)
		}
		time.Sleep(time.Millisecond)
	}
	if m := <-s.out; !bytes.Contains(m.b, []byte(`"id":1`)) {
		t.Fatalf("%s", m.b)
	}
	s.wg.Wait()
}

// The lock of the retry state is its own: a request and the watcher use it at once.
func TestUnreadSetIsSafeForConcurrentUse(t *testing.T) {
	var u unreadSet
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				u.set([]string{"a"})
				_ = u.get()
			}
		})
	}
	wg.Wait()
	if !slices.Equal(u.get(), []string{"a"}) {
		t.Fatal(u.get())
	}
}
