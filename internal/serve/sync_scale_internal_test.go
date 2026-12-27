package serve

import (
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func named(s string) core.TaskSnapshot { return core.TaskSnapshot{Tracker: s} }

func ago(m *snapMemo, d time.Duration) readMark {
	mark := m.begin()
	mark.began, mark.wall = mark.began.Add(-d), mark.wall.Add(-d)
	return mark
}

// What a read may be missing is what was written since it began, so that is where its age starts.
func TestAKeptReadIsAsOldAsItsBeginning(t *testing.T) {
	var m snapMemo
	m.put("this", named("slow"), ago(&m, 20*time.Second))
	if _, ok := m.get("this", 10*time.Second, time.Time{}); ok {
		t.Error("a read that began 20 s ago was served as at most 10 s old")
	}
	if _, ok := m.get("this", 30*time.Second, time.Time{}); !ok {
		t.Error("a read that began 20 s ago was refused as at most 30 s old")
	}
}

// The age goes on while the machine sleeps, and is not known when the clock was set back.
func TestAKeptReadIsAgedByTheWallClock(t *testing.T) {
	var m snapMemo
	mark := m.begin()
	if mark.wall != mark.wall.Round(0) {
		t.Fatal("the age keeps a monotonic reading")
	}
	slept := mark
	slept.wall = slept.wall.Add(-time.Hour) // an hour by the wall clock, none by the monotonic one
	m.put("this", named("before sleep"), slept)
	if _, ok := m.get("this", maxAgeCap, time.Time{}); ok {
		t.Error("a read from before the sleep was served")
	}
	m.clear()
	mark = m.begin()
	mark.wall = mark.wall.Add(time.Hour)
	m.put("this", named("future"), mark)
	if _, ok := m.get("this", maxAgeCap, time.Time{}); ok {
		t.Error("a read of unknown age was served")
	}
}

// The watcher and a request read side by side: the one that began first may end last, and must not replace the other.
func TestAnOlderReadThatEndsLastDoesNotReplaceANewer(t *testing.T) {
	var m snapMemo
	older := ago(&m, time.Second)
	m.put("this", named("newer"), m.begin())
	m.put("this", named("older"), older)
	if s, ok := m.get("this", maxAgeCap, time.Time{}); !ok || s.Tracker != "newer" {
		t.Fatalf("%v %q", ok, s.Tracker)
	}
}

// A change the watcher found drops the reads from before it and keeps the one that found it, but never brings back a
// read that a write has overtaken.
func TestAChangeKeepsOnlyTheReadThatFoundIt(t *testing.T) {
	var m snapMemo
	m.put("all", named("before"), ago(&m, time.Second))
	inFlight := ago(&m, time.Second)
	mark := m.begin()
	m.put("this", named("found"), mark)
	m.changedBy(mark)
	if _, ok := m.get("all", maxAgeCap, time.Time{}); ok {
		t.Error("a read from before the change is still served")
	}
	if _, ok := m.get("this", maxAgeCap, time.Time{}); !ok {
		t.Error("the read that found the change was dropped")
	}
	if m.put("all", named("in flight"), inFlight); len(m.by) != 1 {
		t.Error("a read that began before the change was kept")
	}

	mark = m.begin()
	m.put("this", named("overtaken"), mark)
	m.clear() // a write lands between the read and the comparison
	m.changedBy(mark)
	if _, ok := m.get("this", maxAgeCap, time.Time{}); ok {
		t.Error("a read from before the write is served")
	}
}

// Nothing can accept a read older than maxAgeCap, so an idle server lets the snapshot go.
func TestAKeptReadIsLetGoWhenNothingCanAcceptIt(t *testing.T) {
	var m snapMemo
	m.put("this", named("old"), ago(&m, maxAgeCap-20*time.Millisecond))
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.mu.Lock()
		n := len(m.by)
		m.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still held")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// the end of an old read's time does not take the one that replaced it
	old := ago(&m, time.Second)
	m.put("this", named("old"), old)
	m.put("this", named("new"), m.begin())
	m.expire("this", old)
	if s, ok := m.get("this", maxAgeCap, time.Time{}); !ok || s.Tracker != "new" {
		t.Fatalf("%v %q", ok, s.Tracker)
	}
}
