package serve

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// stuckWriter blocks its first write until it is let go, and then fails: a client that stopped reading and then died.
type stuckWriter struct{ die chan struct{} }

func (w stuckWriter) Write([]byte) (int, error) { <-w.die; return 0, errors.New("broken pipe") }

// A client that stops reading and then goes away gives the server two reasons to stop. The second must not take the
// process down while a write in flight is having its grace: the write finishes and Serve returns the first reason.
func TestAStalledClientThatThenDiesDoesNotCrashTheWriteInFlight(t *testing.T) {
	s := New(Config{WriteStall: 20 * time.Millisecond, WriteGrace: time.Minute})
	s.initialized.Store(true)
	started, release := make(chan struct{}), make(chan struct{})
	finished := false
	s.ms["write"] = method{write: true, fn: func(ctx context.Context, _ json.RawMessage) (any, error) {
		close(started)
		<-release
		finished = ctx.Err() == nil
		return struct{}{}, nil
	}}
	inR, inW := io.Pipe()
	defer inW.Close()
	w := stuckWriter{make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background(), inR, w) }()
	io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"write"}`+"\n")
	<-started
	io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"nosuch"}`+"\n") // its answer is the write that blocks
	<-s.stalled
	for deadline := time.Now().Add(10 * time.Second); !s.eng.closing.Load(); time.Sleep(time.Millisecond) { // the stall is on record once the server is closing
		if time.Now().After(deadline) {
			t.Fatal("the stall did not stop the server")
		}
	}
	close(w.die)
	close(release)
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "did not read") {
			t.Errorf("the reason it stopped: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no stop")
	}
	<-s.writerDone // the failed write has been handled
	if !finished {
		t.Error("the write in flight was cut short")
	}
}

// The process exits when Serve returns, so a tool a watcher runs must be stopped by then: nobody else would.
func TestServeReturnsOnlyWhenItsWatchersHaveStopped(t *testing.T) {
	s := New(Config{})
	started, stopped := make(chan struct{}), make(chan struct{})
	s.ms["watch"] = method{fn: func(context.Context, json.RawMessage) (any, error) {
		s.eng.background(func() {
			close(started)
			<-s.eng.lifetime().Done()
			time.Sleep(100 * time.Millisecond) // the tool being killed
			close(stopped)
		})
		return struct{}{}, nil
	}}
	s.initialized.Store(true)
	inR, inW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background(), inR, io.Discard) }()
	io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"watch"}`+"\n")
	<-started
	inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Error("the server ended with a watcher still running")
	}
}

// The age of a kept read is measured by the wall clock: the monotonic one stops while the machine sleeps, and a read
// from before a night's sleep would pass as seconds old.
func TestAKeptReadAgesByTheWallClock(t *testing.T) {
	var m snapMemo
	m.put("this", core.TaskSnapshot{}, m.begin())
	if at := m.by["this"].wall; at != at.Round(0) {
		t.Errorf("max_age_ms: %v keeps a monotonic reading", at)
	}
	e, live, _ := liveEngine(t)
	close(live.release)
	e.prepDone.Store(true)
	if _, err := e.agentsReport(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.amu.Lock()
	at := e.aat
	e.amu.Unlock()
	if at.IsZero() || at != at.Round(0) {
		t.Errorf("agents: %v is not a wall clock time", at)
	}

	// and a clock set back does not make a read younger than none
	m.by["this"] = memoSnap{readMark: readMark{wall: time.Now().Add(time.Hour).Round(0)}}
	if _, ok := m.get("this", time.Minute, time.Time{}); ok {
		t.Error("a read from the future was served")
	}
}
