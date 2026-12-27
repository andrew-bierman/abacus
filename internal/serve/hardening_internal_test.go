package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The reason of an engine.degraded notice is its message, so two with different reasons are two notices: neither
// is merged away while the other waits. The same reason said twice is still said once.
func TestEngineNoticesWithDifferentReasonsAreBothDelivered(t *testing.T) {
	s := New(Config{})
	const ready = toolsReady
	const stopped = "the tasks watcher stopped after a provider failed; subscribe again"
	for _, reason := range []string{ready, stopped, ready, stopped} {
		if !s.notify(core.ServeNotice{Topic: "engine", Reason: reason}) {
			t.Fatalf("%q was refused", reason)
		}
	}
	if n := len(s.out); n != 2 {
		t.Fatalf("%d queued for two reasons, each said twice", n)
	}
	if s.seq["engine"] != 2 {
		t.Fatalf("sequence %d after two notices", s.seq["engine"])
	}

	var out bytes.Buffer
	go s.writer(&out)
	close(s.flush) // write what is queued and stop
	select {
	case <-s.writerDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the writer did not stop")
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{
		`{"jsonrpc":"2.0","method":"engine.degraded","params":{"topic":"engine","seq":1,"reason":"` + ready + `","kind":"full"}}`,
		`{"jsonrpc":"2.0","method":"engine.degraded","params":{"topic":"engine","seq":2,"reason":"` + stopped + `","kind":"full"}}`,
	}
	if len(lines) != 2 || lines[0] != want[0] || lines[1] != want[1] {
		t.Fatalf("written:\n%s\nwant:\n%s", out.String(), strings.Join(want, "\n"))
	}
	if len(s.pendingN) != 0 {
		t.Fatalf("%d notices still pending after they were written", len(s.pendingN))
	}

	// a full queue still refuses a new reason (the caller tries again) and uses no sequence number
	for len(s.out) < cap(s.out) {
		s.out <- outMsg{b: []byte("{}")}
	}
	if s.notify(core.ServeNotice{Topic: "engine", Reason: "another"}) || s.seq["engine"] != 2 {
		t.Fatal("a notice that did not fit must say so and use no sequence number")
	}
}

// A plan made just as its request ended is answered "timeout", so its id never reaches the client: it must not
// stay held (taking a slot, and able to push out a plan the client is still reviewing) until it expires.
func TestAPlanWhoseRequestEndedIsNotLeftHeld(t *testing.T) {
	s := New(Config{Config: core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}})
	m := s.ms["plan.config.set"]
	m.inline = true // no slot to wait for: the call itself is what is under test
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.run(ctx, &call{}, nil, json.RawMessage(`1`), m, json.RawMessage(`{"key":"actor","value":"mei"}`), time.Minute)
	if n := s.eng.plans.size(); n != 0 {
		t.Fatalf("%d plans held after a request that was answered timeout", n)
	}
	select {
	case msg := <-s.out:
		if !strings.Contains(string(msg.b), `"code":"timeout"`) {
			t.Fatalf("answer: %s", msg.b)
		}
	default:
		t.Fatal("no answer was queued")
	}

	// the same call on a live request holds its plan, so the check above is not vacuous
	s.run(context.Background(), &call{}, nil, json.RawMessage(`2`), m, json.RawMessage(`{"key":"actor","value":"mei"}`), time.Minute)
	if n := s.eng.plans.size(); n != 1 {
		t.Fatalf("%d plans held after a live request", n)
	}
}
