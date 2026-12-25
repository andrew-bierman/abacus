package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// gate is a client that reads nothing until it is opened.
type gate struct {
	open chan struct{}
	buf  bytes.Buffer
}

func (g *gate) Write(p []byte) (int, error) { <-g.open; return g.buf.Write(p) }

// A client that asks and does not read has at most one result's limit of big answers held for it; small ones are not
// held up behind them, and every answer arrives when it reads again.
func TestAClientThatDoesNotReadIsNotBufferedWithoutBound(t *testing.T) {
	const max, big, asks = 1 << 20, 300 << 10, 24
	s := New(Config{Limits: Limits{MaxResponseBytes: max}})
	s.root = context.Background()
	s.initialized.Store(true)
	s.ms["big"] = method{fn: func(context.Context, json.RawMessage) (any, error) {
		return map[string]string{"x": strings.Repeat("x", big)}, nil
	}}
	g := &gate{open: make(chan struct{})}
	go s.writer(g)
	for i := range asks {
		s.handleLine(fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%d,"method":"big"}`, i))
	}
	settled := func() bool {
		s.slots.mu.Lock()
		defer s.slots.mu.Unlock()
		return s.slots.running == s.slots.max && len(s.slots.waiters) == asks-3-s.slots.max // three fit in the limit, one per slot waits for room
	}
	for deadline := time.Now().Add(5 * time.Second); !settled(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d answers are queued for a client that does not read", len(s.out))
		}
	}
	held := func() int {
		s.queue.mu.Lock()
		defer s.queue.mu.Unlock()
		return s.queue.held
	}
	for until := time.Now().Add(300 * time.Millisecond); time.Now().Before(until); time.Sleep(time.Millisecond) {
		if n := held(); n > max || !settled() { // the rest must go on waiting, not only be waiting now
			t.Fatalf("%d bytes held for a client that does not read, %d answers queued", n, len(s.out))
		}
	}
	sent := make(chan struct{})
	go func() { s.handleLine([]byte(`{"jsonrpc":"2.0","id":"small","method":"none"}`)); close(sent) }()
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("the reading goroutine waits behind the big answers")
	}
	close(g.open)
	s.wg.Wait()
	close(s.flush)
	<-s.writerDone
	if n := bytes.Count(g.buf.Bytes(), []byte("\n")); n != asks+1 {
		t.Errorf("%d answers for %d requests", n, asks+1)
	}
	if n := held(); n != 0 {
		t.Errorf("%d bytes still counted", n)
	}
}
