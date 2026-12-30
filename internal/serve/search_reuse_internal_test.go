package serve

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

func found(t *testing.T, e *Engine, q string) core.SearchReport {
	t.Helper()
	return must(t, e.search, fmt.Sprintf(`{"query":%q,"domains":["tasks"]}`, q)).(core.SearchReport)
}

// Searches of an unchanged tracker share one read and one set of documents, with each other and with the list; the
// first after a write, the tracker's or the engine's own, finds what was written.
func TestSearchesOfAnUnchangedTrackerShareOneRead(t *testing.T) {
	m := holding("a")
	e := engineOver(t, m, quiet)
	must(t, e.tasksList(false), `{}`)
	for range 3 {
		if r := found(t, e, "text"); r.Total != 1 {
			t.Fatalf("%+v", r)
		}
	}
	if n := m.reads(); n != 1 {
		t.Fatalf("%d reads of an unchanged tracker", n)
	}
	snap, _, err := e.readTracker(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	docs := e.memo.search("this", snap)
	if a, b := docs.at(snap, now), docs.at(snap, now.Add(time.Second)); &a.Docs[0] != &b.Docs[0] || !b.ReadAt.Equal(now.Add(time.Second)) {
		t.Error("the documents were made again")
	}
	m.proof.Store("b")
	if r := found(t, e, `title:"read 2"`); r.Total != 1 {
		t.Errorf("after a write: %+v", r)
	}
	e.invalidate()
	if r := found(t, e, `title:"read 3"`); r.Total != 1 {
		t.Errorf("after the engine's own write: %+v", r)
	}
}

// Without proof a search reads the tracker, as every other request does.
func TestASearchWithoutProofReads(t *testing.T) {
	m := holding("")
	e := engineOver(t, m, quiet)
	found(t, e, "text")
	if r := found(t, e, `title:"read 2"`); r.Total != 1 {
		t.Errorf("%+v", r)
	}
}

// The clock alone makes a task stale or ready: a kept set of documents answers at every moment as a new one would.
func TestKeptSearchDocumentsFollowTheClock(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := holding("a")
	m.snap = func(context.Context, int) (core.TaskSnapshot, error) {
		return core.TaskSnapshot{Tracker: "a", Issues: []core.TaskIssue{
			{ID: "t-1", Title: "soon stale", Status: "open", UpdatedAt: t0.Add(time.Hour - core.TaskStaleAfter)},
			{ID: "t-2", Title: "deferred", Status: "open", UpdatedAt: t0, DeferUntil: t0.Add(2 * time.Hour)},
			{ID: "t-3", Title: "later stale", Status: "in_progress", UpdatedAt: t0.Add(3*time.Hour - core.TaskStaleAfter)},
			{ID: "t-4", Title: "done", Status: "closed", UpdatedAt: t0.Add(time.Hour - core.TaskStaleAfter)},
		}}, nil
	}
	kept := engineOver(t, m, quiet)
	moments := []time.Duration{0, time.Hour, time.Hour + 1, 2*time.Hour - 1, 2 * time.Hour, 3 * time.Hour, 3*time.Hour + 1, 0} // the last: the clock was set back
	for _, d := range moments {
		at := func() time.Time { return t0.Add(d) }
		fresh := engineOver(t, m, quiet)
		kept.cfg.Now, fresh.cfg.Now = at, at
		for _, q := range []string{"is:stale", "is:ready", "status:open", "stale"} {
			if got, want := found(t, kept, q), found(t, fresh, q); !reflect.DeepEqual(got, want) {
				t.Errorf("at +%s %q:\n got %+v\nwant %+v", d, q, got, want)
			}
		}
	}
	if n := found(t, kept, "is:ready").Total; n != 1 {
		t.Errorf("%d ready at the start, want 1: the deferral does nothing here", n)
	}
	if n := m.reads(); n != 1+len(moments) { // the kept engine's one, and one of each fresh engine
		t.Errorf("%d reads", n)
	}
}

// Searches side by side only read the shared documents (run with -race).
func TestSearchesSideBySideShareDocuments(t *testing.T) {
	e := engineOver(t, holding("a"), quiet)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			q := []string{"text", "is:ready", "t-1", "has:description"}[i%4]
			if r, err := e.search(context.Background(), []byte(fmt.Sprintf(`{"query":%q,"domains":["tasks"]}`, q))); err != nil || r.(core.SearchReport).Total != 1 {
				t.Errorf("%s: %+v, %v", q, r, err)
			}
		})
	}
	wg.Wait()
}

type scanMod struct {
	*modtest.Fake
	scans *atomic.Int32
}

func (m scanMod) Agents(context.Context) ([]core.Agent, core.AgentsExtra, error) {
	m.scans.Add(1)
	return []core.Agent{{ID: "a-1", Harness: "claude", Task: "fix the search"}}, core.AgentsExtra{}, nil
}

// A search uses the agents scan the watcher and the agents request share.
func TestASearchSharesTheAgentsScan(t *testing.T) {
	m := scanMod{&modtest.Fake{IDStr: "agents", Det: core.Detection{State: core.Ready}}, new(atomic.Int32)}
	e := engineOver(t, m, quiet)
	e.cfg.AgentsTTL = time.Hour
	must(t, e.agents, `{}`)
	for range 3 {
		if r := must(t, e.search, `{"query":"fix","domains":["agents"]}`).(core.SearchReport); r.Total != 1 {
			t.Fatalf("%+v", r)
		}
	}
	if n := m.scans.Load(); n != 1 {
		t.Errorf("%d scans, want 1", n)
	}
}

// BenchmarkSearchUnchanged is one search of an unchanged tracker, as a search field sends at each pause in typing.
// "read" is without the proof; it leaves out what the tracker's own tool costs.
func BenchmarkSearchUnchanged(b *testing.B) {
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
				must(b, e.search, `{"query":"t-42","domains":["tasks"]}`)
				b.ReportAllocs()
				for b.Loop() {
					must(b, e.search, `{"query":"t-42","domains":["tasks"]}`)
				}
			})
		}
	}
}
