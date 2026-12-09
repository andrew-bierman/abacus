package serve

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func newFuzzServer(lim Limits) *Server {
	s := New(Config{
		Build:  func() *core.Registry { return core.NewRegistry() },
		Limits: lim,
	})
	s.root, s.cancelRoot = context.WithCancelCause(context.Background())
	s.eng.attach(s.root)
	s.eng.prepDone.Store(true)
	close(s.eng.prepCh)
	go s.writer(io.Discard)
	return s
}

func FuzzServeLine(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol_version":1,"client":{"name":"fuzz","version":"0"}}}`),
		[]byte(`{"jsonrpc":"2.0","id":"req-2","method":"ping"}`),
		[]byte(`{"jsonrpc":"2.0","method":"$/cancelRequest","params":{"id":1}}`),
		[]byte(`{"jsonrpc":"2.0","method":"notify/unknown","params":{}}`),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"`),
		[]byte(`[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]`),
		[]byte(`{"a":"[[[\\\"}}}","b":[[1]]}`),
		[]byte("\xff\xfe\xfd\x00{\"jsonrpc\":\"2.0\"}"),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"ping","params":"` + strings.Repeat("a", 512) + `"}`),
		[]byte(`"a"`),
		[]byte(`"\u0061"`),
		[]byte(`-0`),
		[]byte(`9007199254740993`),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, line []byte) {
		if d := maxDepth(line); d < 0 {
			t.Fatalf("maxDepth(%q) = %d, want >= 0", line, d)
		}
		if id, ok := parseID(line); ok {
			if id == "" {
				t.Fatalf("parseID(%q) returned empty canonical id with ok=true", line)
			}
			if again, ok2 := parseID([]byte(id)); !ok2 || again != id {
				t.Fatalf("parseID(%q) not idempotent: %q -> (%q, %v)", line, id, again, ok2)
			}
		}

		s := newFuzzServer(Limits{
			MaxRequestBytes: 256,
			MaxDepth:        8,
			MaxInFlight:     2,
			MaxQueued:       2,
		})
		s.handleLine(line)
		s.drain(nil)
		<-s.finished
	})
}

func FuzzServeReadLoop(f *testing.F) {
	seeds := [][]byte{
		[]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"ping\"}\n"),
		[]byte("{\"jsonrpc\":\"2.0\",\"method\":\"$/cancelRequest\",\"params\":{\"id\":1}}\n"),
		[]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\""),
		[]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\",\"pad\":\"" + strings.Repeat("x", 400) + "\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"ping\"}\n"),
		[]byte("[[[[[[[[[[[[]]]]]]]]]]]]\n"),
		[]byte("{\"a\":\"[[[\\\"\"}\"}\n"),
		[]byte("\x00\xff\xfe{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n\x00"),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		s := newFuzzServer(Limits{
			MaxRequestBytes: 256,
			MaxDepth:        8,
			MaxInFlight:     2,
			MaxQueued:       2,
		})
		s.readLoop(bytes.NewReader(data))
		s.drain(nil)
		<-s.finished
	})
}
