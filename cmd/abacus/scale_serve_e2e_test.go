package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// engine is a client of one `abacus serve --stdio` over a fleet. Unlike proc it matches replies to requests by id,
// so a slow request can stay open while others are answered, and keeps the notices apart.
type engine struct {
	t       *testing.T
	in      io.WriteCloser
	notices chan notice
	gone    chan struct{} // closed when the server's output ends

	mu      sync.Mutex
	next    int
	waiting map[int]chan reply
}

type reply struct {
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

type notice struct {
	Topic      string   `json:"topic"`
	Reason     string   `json:"reason"`
	Kind       string   `json:"kind"`
	ChangedIDs []string `json:"changed_ids"`
}

func (f *fleet) serve(args ...string) *engine {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c := f.cmd(ctx, append([]string{"serve", "--stdio"}, args...)...)
	in, err := c.StdinPipe()
	if err != nil {
		f.t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		f.t.Fatal(err)
	}
	var stderr bytes.Buffer
	c.Stderr = &stderr
	if err := c.Start(); err != nil {
		f.t.Fatal(err)
	}
	e := &engine{t: f.t, in: in, notices: make(chan notice, 1000), gone: make(chan struct{}), waiting: map[int]chan reply{}}
	go e.read(bufio.NewReaderSize(out, 1<<20))
	f.t.Cleanup(func() {
		_ = in.Close() // the server ends with its input
		select {
		case <-e.gone:
		case <-time.After(20 * time.Second):
			f.t.Error("the server did not stop when its input closed")
		}
		cancel()
		var exit *exec.ExitError
		if err := c.Wait(); errors.As(err, &exit) && f.t.Failed() {
			f.t.Logf("serve: %v\n%s", err, &stderr)
		}
	})
	e.call(nil, "initialize", `{"protocol_version":1}`)
	return e
}

func (e *engine) read(out *bufio.Reader) {
	defer close(e.gone)
	for {
		l, err := out.ReadBytes('\n')
		if err != nil {
			return
		}
		var r reply
		if json.Unmarshal(l, &r) != nil {
			e.t.Errorf("stdout carries something that is not a protocol line: %.200q", l)
			return
		}
		if r.ID == nil {
			var n notice
			if json.Unmarshal(r.Params, &n) == nil {
				select {
				case e.notices <- n:
				default:
				}
			}
			continue
		}
		e.mu.Lock()
		ch := e.waiting[*r.ID]
		delete(e.waiting, *r.ID)
		e.mu.Unlock()
		if ch != nil {
			ch <- r
		}
	}
}

// send starts a request; its reply arrives on the channel.
func (e *engine) send(method, params string) <-chan reply {
	e.t.Helper()
	ch := make(chan reply, 1)
	e.mu.Lock()
	e.next++
	id := e.next
	e.waiting[id] = ch
	e.mu.Unlock()
	if _, err := fmt.Fprintf(e.in, `{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s,"deadline_ms":90000}`+"\n", id, method, params); err != nil {
		e.t.Fatal(err)
	}
	return ch
}

// answer waits for a reply and decodes its result into v (nil: only that it succeeded).
func (e *engine) answer(ch <-chan reply, v any) {
	e.t.Helper()
	select {
	case r := <-ch:
		if r.Error != nil {
			e.t.Fatalf("error reply: %s", r.Error)
		}
		if v != nil {
			if err := json.Unmarshal(r.Result, v); err != nil {
				e.t.Fatalf("%v: %.300s", err, r.Result)
			}
		}
	case <-e.gone:
		e.t.Fatal("the server ended before it answered")
	case <-time.After(scaleWait):
		e.t.Fatal("no answer from the server")
	}
}

func (e *engine) call(v any, method, params string) {
	e.t.Helper()
	e.answer(e.send(method, params), v)
}

func (e *engine) list(params string) listing {
	e.t.Helper()
	var l listing
	e.call(&l, "tasks.list", params)
	return l
}

// changed waits for the notice of a change to the tasks (the one for a late baseline is not that).
func (e *engine) changed() notice {
	e.t.Helper()
	end := time.After(scaleWait)
	for {
		select {
		case n := <-e.notices:
			if n.Topic == "tasks" && n.Reason != "baseline" {
				return n
			}
		case <-e.gone:
			e.t.Fatal("the server ended while a notice was awaited")
		case <-end:
			e.t.Fatal("no notice of the change")
		}
	}
}

// Pages of a 20,000 task list tile it exactly, in the order of the whole, filtered or not, from one tracker read.
func TestScaleServePagesTileALargeTracker(t *testing.T) {
	t.Parallel()
	f := newFleet(t, 1, 20000)
	e := f.serve("--tracker", f.trackers[0].dir)
	e.list(`{"limit":1}`) // the engine starts its tools on the first request and does not keep what that one read
	f.forget()
	started := time.Now()
	for i, view := range []string{`"preset":"all"`, `"preset":"all","sort":"priority"`, `"preset":"all","query":"status:open"`} {
		age := 60000
		if i == 0 {
			age = 0
		}
		whole := e.list(fmt.Sprintf(`{%s,"max_age_ms":%d}`, view, age))
		if whole.Matched != len(whole.Rows) || whole.Total != 20000 || whole.Matched < 10000 {
			t.Fatalf("%s: %d rows, matched %d of %d", view, len(whole.Rows), whole.Matched, whole.Total)
		}
		const page = 1537 // not a divisor of any of the counts
		var tiled []row
		for off := 0; off < whole.Matched; off += page {
			p := e.list(fmt.Sprintf(`{%s,"max_age_ms":60000,"limit":%d,"offset":%d}`, view, page, off))
			if p.Matched != whole.Matched || p.Total != whole.Total || len(p.Rows) != min(page, whole.Matched-off) {
				t.Fatalf("%s at %d: %d rows, matched %d of %d", view, off, len(p.Rows), p.Matched, p.Total)
			}
			tiled = append(tiled, p.Rows...)
		}
		if !slices.Equal(tiled, whole.Rows) {
			t.Fatalf("%s: the pages do not tile the list", view)
		}
		if past := e.list(fmt.Sprintf(`{%s,"max_age_ms":60000,"limit":10,"offset":%d}`, view, whole.Matched)); len(past.Rows) != 0 || past.Matched != whole.Matched {
			t.Errorf("%s: a page past the end holds %d rows", view, len(past.Rows))
		}
	}
	if time.Since(started) < 55*time.Second { // past max_age_ms a second read is right
		f.wantReads("paging", f.trackers[0])
	}
}

// max_age_ms over every workspace: a view change reads nothing, a request that accepts no age sees an external
// change at the cost of that one tracker, and what is kept is then the new state.
func TestScaleServeMaxAgeAfterAnExternalChange(t *testing.T) {
	t.Parallel()
	f := newFleet(t, 60, 4)
	e := f.serve()
	const fresh, kept = `{"scope":"all","preset":"all"}`, `{"scope":"all","preset":"all","max_age_ms":60000}`
	want := func(when string, l listing) {
		t.Helper()
		if err := l.sameRows(f.trackers...); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
	}
	want("first", e.list(fresh))
	f.wantReads("first", f.trackers...)
	want("kept", e.list(kept))
	if l := e.list(`{"scope":"all","preset":"all","query":"status:closed","max_age_ms":60000}`); l.Matched != 60 {
		t.Fatalf("filtered: matched %d, want 60", l.Matched)
	}
	f.wantReads("a view change")

	k := f.trackers[31]
	steps := []struct {
		name string
		do   func()
	}{
		{"add", func() { k.tasks = append(k.tasks, fxTask{ID: "fx-new", Title: "added", Status: "open"}) }},
		{"edit", func() { k.tasks[0].Title = "edited" }},
		{"remove", func() { k.tasks = slices.Delete(k.tasks, 3, 4) }},
	}
	for _, s := range steps {
		s.do()
		k.commit()
		want(s.name+", fresh", e.list(fresh))
		want(s.name+", kept", e.list(kept))
		f.wantReads(s.name, k)
	}
}

// A subscribed client over one tracker: each external change is a notice, after which even a request that accepts
// an old read sees it, and tasks.since answers with exactly the rows that moved.
func TestScaleServeFollowsExternalChanges(t *testing.T) {
	t.Parallel()
	f := newFleet(t, 1, 1200)
	k := f.trackers[0]
	e := f.serve("--tracker", k.dir)
	var sub struct {
		Active []string `json:"active"`
	}
	e.call(&sub, "subscribe", `{"topics":["tasks"]}`)
	if !slices.Contains(sub.Active, "tasks") {
		t.Fatalf("active topics: %v", sub.Active)
	}
	type since struct {
		Kind        string   `json:"kind"`
		Fingerprint string   `json:"fingerprint"`
		Rows        []row    `json:"rows"`
		Removed     []string `json:"removed"`
		Total       int      `json:"total"`
	}
	var base since
	e.call(&base, "tasks.since", `{}`)
	if base.Kind != "full" || len(base.Rows) != 1200 || base.Total != 1200 {
		t.Fatalf("baseline: %s, %d rows of %d", base.Kind, len(base.Rows), base.Total)
	}
	var none since
	e.call(&none, "tasks.since", fmt.Sprintf(`{"fingerprint":%q}`, base.Fingerprint))
	if none.Kind != "delta" || len(none.Rows)+len(none.Removed) != 0 || none.Total != 1200 {
		t.Fatalf("nothing changed: %+v", none)
	}

	token := base.Fingerprint
	steps := []struct {
		name           string
		do             func()
		moved, removed []string
	}{
		{"add", func() { k.tasks = append(k.tasks, fxTask{ID: "fx-new", Title: "added outside", Status: "open"}) }, []string{"fx-new"}, nil},
		// fx-2 blocks fx-3, so closing it moves both rows
		{"edit", func() { k.tasks[1].Status = "closed" }, []string{"fx-2", "fx-3"}, nil},
		{"remove", func() { k.tasks = k.tasks[:len(k.tasks)-1] }, nil, []string{"fx-new"}},
	}
	for _, s := range steps {
		s.do()
		k.commit()
		n := e.changed()
		for _, id := range append(slices.Clone(s.moved), s.removed...) {
			if n.Kind == "ids" && !slices.Contains(n.ChangedIDs, id) {
				t.Errorf("%s: the notice names %v, not %s", s.name, n.ChangedIDs, id)
			}
		}
		l := e.list(`{"preset":"all","max_age_ms":60000}`)
		if l.Total != len(k.tasks) || len(l.Rows) != len(k.tasks) {
			t.Fatalf("%s: %d rows of %d after the notice, want %d", s.name, len(l.Rows), l.Total, len(k.tasks))
		}
		for _, r := range l.Rows {
			if slices.Contains(s.removed, r.ID) || (r.ID == "fx-2" && r.Status != k.tasks[1].Status) {
				t.Fatalf("%s: an old row after the notice: %+v", s.name, r)
			}
		}
		var d since
		e.call(&d, "tasks.since", fmt.Sprintf(`{"fingerprint":%q}`, token))
		var moved []string
		for _, r := range d.Rows {
			moved = append(moved, r.ID)
		}
		if d.Kind != "delta" || !slices.Equal(moved, s.moved) || !slices.Equal(append([]string(nil), d.Removed...), s.removed) || d.Total != len(k.tasks) || d.Fingerprint == token {
			t.Fatalf("%s: %s, rows %v, removed %v, total %d; want rows %v, removed %v, total %d", s.name, d.Kind, moved, d.Removed, d.Total, s.moved, s.removed, len(k.tasks))
		}
		token = d.Fingerprint
	}
}

// While one tracker hangs and one fails, a client already gets the rows of all the others; when the hung one
// answers, so does the request that waited for it.
func TestScaleServeShowsTheRestWhileOneTrackerHangs(t *testing.T) {
	t.Parallel()
	f := newFleet(t, 30, 4)
	hung, broken := f.trackers[29], f.trackers[28]
	hung.set("hold", true)
	broken.set("fail", true)
	good := f.trackers[:28]
	e := f.serve()
	whole := e.send("tasks.list", `{"scope":"all","preset":"all"}`)
	eventually(t, "the rows of every healthy tracker", func() bool {
		select {
		case r := <-e.send("tasks.list", `{"scope":"all","preset":"all","cached":true}`):
			var l listing // not_found until the first tracker is kept
			return r.Error == nil && json.Unmarshal(r.Result, &l) == nil && l.sameRows(good...) == nil
		case <-e.gone:
			t.Fatal("the server ended")
		case <-time.After(scaleWait):
			t.Fatal("a cached list waited for a tracker")
		}
		return false
	})
	select {
	case r := <-whole:
		t.Fatalf("the whole list was answered while a tracker hung: %.300s%s", r.Result, r.Error)
	default:
	}
	hung.set("hold", false)
	var l listing
	e.answer(whole, &l)
	if err := l.sameRows(f.trackers[:28:28]...); err == nil {
		t.Fatal("the tracker that answered late is missing")
	}
	if err := l.sameRows(append(slices.Clone(good), hung)...); err != nil {
		t.Fatal(err)
	}
	if len(l.Warnings) != 1 || !strings.HasPrefix(l.Warnings[0], broken.name+": ") {
		t.Errorf("warnings: %q, want one, for %s", l.Warnings, broken.name)
	}
	f.wantReads("with one hung and one broken", f.trackers...)
}
