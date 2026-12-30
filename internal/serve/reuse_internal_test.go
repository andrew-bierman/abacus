package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// provenMod is a syncMod that can prove what it holds. Its cheap fingerprint is the same token.
type provenMod struct {
	*syncMod
	proof atomic.Value // string, or error
}

func (m *provenMod) ExactFingerprint(context.Context) (string, error) {
	if err, ok := m.proof.Load().(error); ok {
		return "", err
	}
	return m.proof.Load().(string), nil
}

func (m *provenMod) reads() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counts["snap"]
}

// holding is a tracker at proof with one task, whose title says which read it came from.
func holding(proof string) *provenMod {
	m := &provenMod{syncMod: newSyncMod()}
	m.proof.Store(proof)
	m.fp = func(ctx context.Context, _ int) (string, error) { return m.ExactFingerprint(ctx) }
	m.snap = func(_ context.Context, n int) (core.TaskSnapshot, error) {
		return core.TaskSnapshot{Tracker: "a", Root: "/w/a", Issues: []core.TaskIssue{{ID: "t-1", Title: fmt.Sprint("read ", n), Description: "the text", Status: "open"}}}, nil
	}
	return m
}

func engineOver(t testing.TB, m core.Module, notify func(core.ServeNotice) bool) *Engine {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	e := newEngine(Config{Build: func() *core.Registry { return core.NewRegistry(m) }, PollBase: 5 * time.Millisecond, PollMax: 20 * time.Millisecond}.withDefaults(), notify)
	e.attach(ctx)
	e.prepDone.Store(true)
	return e
}

func quiet(core.ServeNotice) bool { return true }

func must(t testing.TB, h handler, params string) any {
	t.Helper()
	r, err := h(context.Background(), json.RawMessage(params))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func titleOf(t *testing.T, e *Engine) string {
	t.Helper()
	return must(t, e.tasksShow, `{"id":"t-1"}`).(core.TaskDetailReport).Row.Title
}

// While the tracker proves that nothing was written, every kind of task read is answered from the one read; the first
// after a write reads again, and so does the first after one of the engine's own.
func TestAnUnchangedTrackerIsReadOnce(t *testing.T) {
	m := holding("a")
	e := engineOver(t, m, quiet)
	all := func() {
		t.Helper()
		must(t, e.tasksList(false), `{}`)
		must(t, e.tasksList(true), `{}`)
		must(t, e.tasksBoard, `{}`)
		must(t, e.tasksSince, `{}`)
		must(t, e.tasksGraph, `{"id":"t-1"}`)
		if d := must(t, e.tasksShow, `{"id":"t-1"}`).(core.TaskDetailReport); d.Description != "the text" {
			t.Errorf("a detail from the kept read lost its text: %+v", d)
		}
	}
	all()
	all()
	if n := m.reads(); n != 1 {
		t.Fatalf("%d reads of an unchanged tracker", n)
	}
	m.proof.Store("b")
	all()
	if n := m.reads(); n != 2 || titleOf(t, e) != "read 2" {
		t.Fatalf("%d reads after a write, showing %q", n, titleOf(t, e))
	}
	e.invalidate()
	all()
	if n := m.reads(); n != 3 {
		t.Errorf("%d reads after the engine's own write", n)
	}
}

// Without proof every read is a read: the source has none now, or never (a cheap fingerprint alone is not one).
func TestATrackerThatProvesNothingIsReadEveryTime(t *testing.T) {
	m := holding("")
	e := engineOver(t, m, quiet)
	for _, p := range []any{"", errors.New("no")} {
		if err, ok := p.(error); ok {
			m = holding("a")
			m.proof = atomic.Value{}
			m.proof.Store(err)
			e = engineOver(t, m, quiet)
		}
		titleOf(t, e)
		titleOf(t, e)
		if n := m.reads(); n != 2 {
			t.Errorf("proof %v: %d reads, want 2", p, n)
		}
	}
	cheap := holding("a").syncMod
	cheap.fp = func(context.Context, int) (string, error) { return "a", nil }
	e = engineOver(t, cheap, quiet)
	titleOf(t, e)
	if got := titleOf(t, e); got != "read 2" {
		t.Errorf("a cheap fingerprint was taken for proof: showing %q", got)
	}
}

// A read the tracker was written to during, or that misses a project, holds nobody knows what: it is answered, and
// never reused under either proof.
func TestAReadTheTrackerMovedUnderIsNotReused(t *testing.T) {
	m := holding("a")
	snap := m.snap
	m.snap = func(ctx context.Context, n int) (core.TaskSnapshot, error) {
		s, err := snap(ctx, n)
		switch n {
		case 1:
			m.proof.Store("b")
		case 2:
			s.Unread = []string{"p"}
		}
		return s, err
	}
	e := engineOver(t, m, quiet)
	for _, want := range []string{"read 1", "read 2", "read 3", "read 3"} {
		if got := titleOf(t, e); got != want {
			t.Fatalf("showing %q, want %q", got, want)
		}
	}
}

// A read that began before a write must not come back through a proof taken before it.
func TestAWriteDropsAProvenRead(t *testing.T) {
	var m snapMemo
	s := core.TaskSnapshot{Issues: []core.TaskIssue{{ID: "t-1"}}}
	m.putProven("this", s, m.begin(), "a")
	early := m.begin()
	m.clear()
	m.putProven("this", s, early, "a")
	if _, ok := m.renew("this", "a", m.begin()); ok {
		t.Error("a read from before the write was kept")
	}
	m.putProven("this", s, m.begin(), "a")
	early = m.begin()
	m.clear()
	m.putProven("this", s, m.begin(), "a")
	if _, ok := m.renew("this", "a", early); ok {
		t.Error("a proof from before the write was accepted")
	}
	// a renewed read counts as begun when it was proved, so a request that arrived before that shares it
	arrived := time.Now()
	if _, ok := m.get("this", 0, arrived); ok {
		t.Error("an older read answered a request for a fresh one")
	}
	if _, ok := m.renew("this", "a", m.begin()); !ok {
		t.Fatal("not renewed")
	}
	if _, ok := m.get("this", 0, arrived); !ok {
		t.Error("the renewed read did not answer a request from before it")
	}
}

// One change costs one read: the watcher reads the tracker to say which tasks changed, and the client's refetch after
// the notice is answered from that.
func TestTheRefetchAfterANoticeReusesTheWatchersRead(t *testing.T) {
	m := holding("a")
	notes := make(chan core.ServeNotice, 64)
	e := engineOver(t, m, func(n core.ServeNotice) bool { notes <- n; return true })
	must(t, e.tasksList(false), `{}`)
	subscribeTo(t, e, "tasks")
	time.Sleep(50 * time.Millisecond) // the baseline: the list's read
	before := m.reads()
	m.proof.Store("b")
	if n := next(t, notes, "tasks"); n.Reason != "fingerprint" {
		t.Fatalf("notice %+v", n)
	}
	must(t, e.tasksList(false), `{}`)
	must(t, e.tasksSince, `{}`)
	if got := m.reads() - before; got != 1 {
		t.Errorf("a change was read %d times, want 1", got)
	}
}

// exportMod decodes a real export at every read, as the tracker module does after its tool has run.
type exportMod struct {
	*modtest.Fake
	out []byte
}

func (m exportMod) Tasks(context.Context) (core.TasksReport, error) { return core.TasksReport{}, nil }
func (m exportMod) Snapshot(context.Context) (core.TaskSnapshot, error) {
	return taskview.Parse(bytes.NewReader(m.out), time.Now(), "a")
}

type provenExport struct{ exportMod }

func (provenExport) ExactFingerprint(context.Context) (string, error) { return "a", nil }

// BenchmarkShowUnchanged opens one task of an unchanged tracker. "read" is without the proof; it leaves out what the
// tracker's own tool costs, which is most of a real read.
func BenchmarkShowUnchanged(b *testing.B) {
	for _, n := range []int{5000, 20000} {
		var out bytes.Buffer
		text := strings.Repeat("What is wrong and how to see it.\\n", 12)
		for i := range n {
			fmt.Fprintf(&out, `{"id":"t-%d","title":"a task with a title","description":"%s","status":"open","priority":2,"issue_type":"task","created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-02T03:04:05Z"}`+"\n", i, text)
		}
		read := exportMod{&modtest.Fake{IDStr: "big", Det: core.Detection{State: core.Ready}}, out.Bytes()}
		for name, m := range map[string]core.Module{"read": read, "proven": provenExport{read}} {
			b.Run(fmt.Sprintf("%s/%d", name, n), func(b *testing.B) {
				e := engineOver(b, m, quiet)
				must(b, e.tasksShow, `{"id":"t-1"}`)
				b.ReportAllocs()
				for b.Loop() {
					must(b, e.tasksShow, `{"id":"t-1"}`)
				}
			})
		}
	}
}
