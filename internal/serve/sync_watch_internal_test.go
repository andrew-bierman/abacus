package serve

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// syncMod is a tracker whose fingerprints and reads are the test's functions. Each call hands its number (from 1).
type syncMod struct {
	*modtest.Fake
	mu     sync.Mutex
	counts map[string]int
	fp     func(ctx context.Context, n int) (string, error)
	snap   func(ctx context.Context, n int) (core.TaskSnapshot, error)
}

func (m *syncMod) count(k string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counts[k]++
	return m.counts[k]
}

func (m *syncMod) Tasks(context.Context) (core.TasksReport, error) { return core.TasksReport{}, nil }
func (m *syncMod) Fingerprint(ctx context.Context) (string, error) { return m.fp(ctx, m.count("fp")) }
func (m *syncMod) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	return m.snap(ctx, m.count("snap"))
}

// mergedMod is a syncMod in the all-projects view.
type mergedMod struct {
	*syncMod
	all func(ctx context.Context, n int) (string, error)
}

func (m mergedMod) ProjectsFingerprint(ctx context.Context) (string, error) {
	return m.all(ctx, m.count("all"))
}

func noFP(context.Context, int) (string, error) { return "", core.ErrNoFingerprint }

func newSyncMod() *syncMod {
	return &syncMod{Fake: &modtest.Fake{IDStr: "sync", Det: core.Detection{State: core.Ready}}, counts: map[string]int{}, fp: noFP}
}

// merged is a snapshot of every project, holding ids and missing the projects in unread.
func merged(unread []string, ids ...string) core.TaskSnapshot {
	s := core.TaskSnapshot{Root: "all workspaces", Unread: unread}
	for _, id := range ids {
		s.Issues = append(s.Issues, core.TaskIssue{ID: id, Title: "x", Status: "open"})
	}
	return s
}

// syncEngine is an engine with quick looks whose tasks a client has read. A notice waits
// for its taker; accept, when not nil, says first whether the queue has room for it.
func syncEngine(t *testing.T, accept func(core.ServeNotice) bool) (*Engine, chan core.ServeNotice) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	notes := make(chan core.ServeNotice)
	e := newEngine(Config{PollBase: time.Millisecond, PollMax: 2 * time.Millisecond, SlowBase: time.Millisecond, PollSlow: 20 * time.Second}.withDefaults(),
		func(n core.ServeNotice) bool {
			if accept != nil && !accept(n) {
				return false
			}
			select {
			case notes <- n:
			case <-ctx.Done():
			}
			return true
		})
	e.attach(ctx)
	e.readTasks.Store(true)
	return e, notes
}

func (m *syncMod) providers() core.Providers { return core.Providers{Source: m, Fingerprint: m} }

func (m mergedMod) providers() core.Providers { return core.Providers{Source: m, Fingerprint: m} }

func watchTasksOf(e *Engine, pr core.Providers) {
	go e.watchTasks(e.root, pr, func() {})
}

func take(t *testing.T, notes chan core.ServeNotice, topic, reason string) core.ServeNotice {
	t.Helper()
	select {
	case n := <-notes:
		if n.Topic != topic || !strings.Contains(n.Reason, reason) {
			t.Fatalf("notice %+v, want %s %q", n, topic, reason)
		}
		return n
	case <-time.After(20 * time.Second):
		t.Fatalf("no %s notice (%q)", topic, reason)
		panic("unreachable")
	}
}

// quietUntil fails on any notice before done is closed.
func quietUntil(t *testing.T, notes chan core.ServeNotice, done chan struct{}) {
	t.Helper()
	select {
	case n := <-notes:
		t.Fatalf("unexpected notice %+v", n)
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the watcher stopped looking")
	}
}

// One failed look at the projects' fingerprints must not leave the watcher reading every project whole from then on.
func TestAllProjectsReturnToTheirFingerprints(t *testing.T) {
	for name, fail := range map[string]struct {
		n   int
		err error
	}{"failed at subscribe": {1, core.ErrFingerprintFailed}, "went missing later": {3, core.ErrNoFingerprint}} {
		t.Run(name, func(t *testing.T) {
			e, notes := syncEngine(t, nil)
			m := mergedMod{syncMod: newSyncMod()}
			m.snap = func(context.Context, int) (core.TaskSnapshot, error) { return merged(nil, "a:t-1"), nil }
			settled := make(chan struct{})
			m.all = func(_ context.Context, n int) (string, error) {
				if n == fail.n {
					return "", fail.err
				}
				if n == fail.n+20 {
					close(settled)
				}
				return "a", nil
			}
			watchTasksOf(e, m.providers())
			for {
				select {
				case n := <-notes: // baselines
					if n.Reason != "baseline" {
						t.Fatalf("%+v", n)
					}
					continue
				case <-settled:
				case <-time.After(5 * time.Second):
					t.Fatalf("the projects' fingerprints are not looked at any more (%d whole reads)", m.count("snap")-1)
				}
				return
			}
		})
	}
}

// Without a cheap fingerprint too, a project that cannot be read has not lost its tasks, and the client that read
// meanwhile is told when it is back though none of its tasks changed.
func TestAnUnreadableProjectIsNotAChangeWithoutAFingerprint(t *testing.T) {
	e, notes := syncEngine(t, nil)
	m := newSyncMod()
	held, back, settled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m.snap = func(ctx context.Context, n int) (core.TaskSnapshot, error) {
		switch {
		case n == 1:
			return merged(nil, "a:t-1", "b:t-1", "b:t-2"), nil
		case n < 10:
			return merged([]string{"b"}, "a:t-1"), nil
		case n == 10:
			close(held)
			<-back
		case n == 20:
			close(settled)
		}
		return merged(nil, "a:t-1", "b:t-1", "b:t-2"), nil
	}
	watchTasksOf(e, m.providers())
	take(t, notes, "tasks", "baseline")
	quietUntil(t, notes, held)
	e.unread.set([]string{"b"}) // a client read without b
	close(back)
	if n := take(t, notes, "tasks", "can be read again"); n.Kind == "ids" {
		t.Fatalf("%+v: the client has none of b's tasks", n)
	}
	quietUntil(t, notes, settled) // said once
}

// A change elsewhere while a project cannot be read names only what changed.
func TestAChangeBesideAnUnreadableProjectNamesOnlyItself(t *testing.T) {
	e, notes := syncEngine(t, nil)
	m := newSyncMod()
	m.snap = func(_ context.Context, n int) (core.TaskSnapshot, error) {
		if n == 1 {
			return merged(nil, "a:t-1", "b:t-1"), nil
		}
		return merged([]string{"b"}, "a:t-1", "a:t-2"), nil
	}
	watchTasksOf(e, m.providers())
	take(t, notes, "tasks", "baseline")
	if n := take(t, notes, "tasks", "snapshot"); !slices.Equal(n.ChangedIDs, []string{"a:t-2"}) {
		t.Fatalf("%+v", n)
	}
}

// A client may read all workspaces under a root the watcher does not look at (one added in the settings since it
// started). A project broken there is not "read again" at each look, or the client would refetch for ever.
func TestAProjectTheWatcherDoesNotReadHasNotComeBack(t *testing.T) {
	e, notes := syncEngine(t, nil)
	m := mergedMod{syncMod: newSyncMod()}
	m.all = func(context.Context, int) (string, error) { return "a", nil }
	done := make(chan struct{})
	m.snap = func(_ context.Context, n int) (core.TaskSnapshot, error) {
		if n == 3 {
			close(done)
		}
		return merged(nil, "a:t-1"), nil
	}
	e.unread.set([]string{"elsewhere"})
	watchTasksOf(e, m.providers())
	quietUntil(t, notes, done)
}

// A write that finishes while the watcher reads drops what is kept: the read from before it must not come back.
func TestAWatcherReadThatSpansAWriteIsNotKept(t *testing.T) {
	e, notes := syncEngine(t, nil)
	m := newSyncMod()
	m.snap = func(ctx context.Context, n int) (core.TaskSnapshot, error) {
		switch n {
		case 1:
			return merged(nil, "t-1"), nil
		case 2: // it holds someone else's change, and not the write that ends now
			e.memo.clear()
			return merged(nil, "t-1", "t-2"), nil
		}
		<-ctx.Done()
		return core.TaskSnapshot{}, ctx.Err()
	}
	watchTasksOf(e, m.providers())
	take(t, notes, "tasks", "baseline")
	take(t, notes, "tasks", "snapshot")
	if _, ok := e.memo.get("this", time.Hour, time.Time{}); ok {
		t.Fatal("the read from before the write is served to max_age_ms")
	}
}

// The refetch a baseline notice asks for must not be answered with what was read before it.
func TestABaselineNoticeDropsTheKeptRead(t *testing.T) {
	t.Run("fingerprint", func(t *testing.T) {
		e, notes := syncEngine(t, nil)
		m := newSyncMod()
		m.fp = func(_ context.Context, n int) (string, error) {
			if n == 1 {
				return "", core.ErrFingerprintFailed
			}
			return "a", nil
		}
		m.snap = func(ctx context.Context, _ int) (core.TaskSnapshot, error) { // the watcher's own read is slow
			<-ctx.Done()
			return core.TaskSnapshot{}, ctx.Err()
		}
		e.memo.put("this", merged(nil, "old"), e.memo.begin())
		watchTasksOf(e, m.providers())
		take(t, notes, "tasks", "baseline")
		if s, ok := e.memo.get("this", time.Hour, time.Time{}); ok {
			t.Fatalf("kept: %+v", s.Issues)
		}
	})
	t.Run("a client's read in flight", func(t *testing.T) {
		e, notes := syncEngine(t, nil)
		m := newSyncMod()
		m.snap = func(ctx context.Context, n int) (core.TaskSnapshot, error) {
			if n > 1 {
				<-ctx.Done()
			}
			return merged(nil, "new"), ctx.Err()
		}
		began := e.memo.begin()
		watchTasksOf(e, m.providers())
		take(t, notes, "tasks", "baseline")
		e.memo.put("this", merged(nil, "old"), began) // it ends after the notice
		if s, ok := e.memo.get("this", time.Hour, time.Time{}); !ok || s.Issues[0].ID != "new" {
			t.Fatalf("kept: %v %+v", ok, s.Issues)
		}
	})
}

// refuseOnce is a queue that is full the first time a notice on topic comes.
func refuseOnce(topic string) func(core.ServeNotice) bool {
	var full sync.Once
	return func(n core.ServeNotice) bool {
		room := true
		if n.Topic == topic {
			full.Do(func() { room = false })
		}
		return room
	}
}

type fakeWatcher func(ctx context.Context, changed func())

func (w fakeWatcher) Watch(ctx context.Context, changed func()) { w(ctx, changed) }

// A full queue makes a notice late, never lost: nothing else would say these again.
func TestANoticeTheQueueHasNoRoomForIsSentLater(t *testing.T) {
	t.Run("a workspace change", func(t *testing.T) {
		e, notes := syncEngine(t, refuseOnce("workspace"))
		w := fakeWatcher(func(ctx context.Context, changed func()) { changed(); <-ctx.Done() })
		go e.watchTopic(e.root, "workspace", core.Providers{Watcher: w}, func() {})
		take(t, notes, "workspace", "events")
	})
	t.Run("a tracker that cannot be checked", func(t *testing.T) {
		e, notes := syncEngine(t, refuseOnce("engine"))
		m := newSyncMod()
		m.fp = func(context.Context, int) (string, error) { return "", errors.New("disk") }
		watchTasksOf(e, m.providers())
		take(t, notes, "engine", "could not be checked")
	})
	t.Run("a watcher that stopped", func(t *testing.T) {
		e, notes := syncEngine(t, refuseOnce("engine"))
		go e.guard("tasks", &watch{cancel: func() {}}, func() { panic("provider bug") })
		take(t, notes, "engine", "subscribe again")
	})
}

// Two windows subscribe at once: neither is answered before the fingerprint is taken, or a change after its first
// read could be in the baseline and never announced.
func TestASecondSubscribeWaitsForTheFingerprintToo(t *testing.T) {
	e, _ := syncEngine(t, nil)
	m := newSyncMod()
	entered, release := make(chan struct{}), make(chan struct{})
	m.fp = func(_ context.Context, n int) (string, error) {
		if n == 1 {
			close(entered)
			<-release
		}
		return "a", nil
	}
	m.snap = func(context.Context, int) (core.TaskSnapshot, error) { return merged(nil, "t-1"), nil }
	e.reg = core.NewRegistry(m)
	e.prepDone.Store(true)
	sub := func() chan error {
		ch := make(chan error, 1)
		go func() {
			_, err := e.subscribe(true)(context.Background(), json.RawMessage(`{"topics":["tasks"]}`))
			ch <- err
		}()
		return ch
	}
	first := sub()
	<-entered
	second := sub()
	select {
	case <-second:
		t.Fatal("answered before the fingerprint was taken")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	for _, ch := range []chan error{first, second} {
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
	}
}

// The state forgotten is the one handed out longest ago, not the one first seen longest ago: a tracker that returned
// to an earlier state has just handed it out.
func TestAStateHandedOutAgainIsTheNewest(t *testing.T) {
	var s sinceStore
	for _, fp := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "a", "i"} {
		s.put(fp, sinceEntry{st: taskview.RowState{}})
	}
	if _, ok := s.get("a"); !ok {
		t.Error("the state just handed out was forgotten")
	}
	if _, ok := s.get("b"); ok || len(s.by) != maxSinceStates || len(s.order) != maxSinceStates {
		t.Errorf("kept %v", s.order)
	}
}
