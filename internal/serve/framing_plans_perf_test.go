package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestReplyReservesNewlineCapacityWithoutCopy(t *testing.T) {
	t.Parallel()
	s := New(Config{})
	payload := []byte(`{"ok":true,"data":"` + strings.Repeat("x", 1024) + `"}`)
	s.reply(json.RawMessage(`"req-1"`), payload)

	msg := <-s.out
	if cap(msg.b) < len(msg.b)+1 {
		t.Fatalf("reply buffer cap=%d len=%d; want at least 1 spare byte for trailing newline", cap(msg.b), len(msg.b))
	}
	want := `{"jsonrpc":"2.0","id":"req-1","result":` + string(payload) + `}`
	if string(msg.b) != want {
		t.Fatalf("reply body mismatch: got %q", string(msg.b))
	}

	// Verify replyError also reserves newline capacity and handles nil ID.
	s.replyError(nil, usageErr("bad input"))
	errMsg := <-s.out
	if cap(errMsg.b) < len(errMsg.b)+1 {
		t.Fatalf("replyError buffer cap=%d len=%d; want spare byte for newline", cap(errMsg.b), len(errMsg.b))
	}
	if !strings.HasPrefix(string(errMsg.b), `{"jsonrpc":"2.0","id":null,"error":`) {
		t.Fatalf("unexpected replyError body: %s", errMsg.b)
	}
}

func TestParseIDFastPathParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{`"req-1"`, `"req-1"`, true},
		{`""`, `""`, true},
		{`"a<b"`, `"a\u003cb"`, true},
		{`"a>b"`, `"a\u003eb"`, true},
		{`"a&b"`, `"a\u0026b"`, true},
		{`"\u0061"`, `"a"`, true},
		{`"café"`, `"café"`, true},
		{`0`, `0`, true},
		{`-0`, `0`, true},
		{`-42`, `-42`, true},
		{`"` + strings.Repeat("z", 128) + `"`, `"` + strings.Repeat("z", 128) + `"`, true},
		{`"` + strings.Repeat("z", 129) + `"`, ``, false},
		{`"bad` + "\x01" + `ctrl"`, ``, false},
		{`"unterminated`, ``, false},
	}
	for _, tc := range cases {
		got, ok := parseID(json.RawMessage(tc.raw))
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("parseID(%s) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestKeptReadPrefilterParity(t *testing.T) {
	t.Parallel()
	taskMethod := method{domain: "tasks"}
	otherMethod := method{domain: "agents"}
	cases := []struct {
		m      method
		params string
		want   bool
	}{
		{taskMethod, ``, false},
		{taskMethod, `{}`, false},
		{taskMethod, `{"scope":"all","cached":false}`, false},
		{taskMethod, `{"scope":"this","cached":true}`, false},
		{taskMethod, `{"scope":"all","cached":true}`, true},
		{taskMethod, `{"SCOPE":"all","CACHED":true}`, true},
		{taskMethod, `{"\u0063ached":true,"scope":"all"}`, true},
		{otherMethod, `{"scope":"all","cached":true}`, false},
	}
	for _, tc := range cases {
		if got := keptRead(tc.m, json.RawMessage(tc.params)); got != tc.want {
			t.Errorf("keptRead(%s, %s) = %v, want %v", tc.m.domain, tc.params, got, tc.want)
		}
	}
}

func TestMergeIDsDeduplicatesSortsAndCaps(t *testing.T) {
	t.Parallel()
	got := mergeIDs([]string{"t-3", "t-1", "t-3"}, []string{"t-2", "t-1"})
	if !slices.Equal(got, []string{"t-1", "t-2", "t-3"}) {
		t.Fatalf("small mergeIDs = %v, want [t-1 t-2 t-3]", got)
	}

	a := make([]string, 32)
	b := make([]string, 32)
	for i := 0; i < 32; i++ {
		a[i] = fmt.Sprintf("id-%03d", 31-i)
		b[i] = fmt.Sprintf("id-%03d", i+16)
	}
	merged := mergeIDs(a, b)
	if len(merged) != 48 || !slices.IsSorted(merged) || merged[0] != "id-000" || merged[47] != "id-047" {
		t.Fatalf("large mergeIDs: len=%d sorted=%v first=%q last=%q", len(merged), slices.IsSorted(merged), merged[0], merged[len(merged)-1])
	}

	// Overflow past maxNoticeIDs short-circuits cleanly.
	overA := make([]string, maxNoticeIDs)
	for i := range overA {
		overA[i] = fmt.Sprintf("a-%04d", i)
	}
	over := mergeIDs(overA, []string{"extra-1", "extra-2"})
	if len(over) <= maxNoticeIDs {
		t.Fatalf("expected overflow len > %d, got %d", maxNoticeIDs, len(over))
	}
}

func TestPlanStoreRingEvictionAndWrappedUnwritten(t *testing.T) {
	t.Parallel()
	st, now := testStore(4)
	d := strings.Repeat("a", 64)

	// Fill past maxEnded twice to exercise circular ring wraparound without slice growth.
	for i := 0; i < 2*maxEnded+50; i++ {
		id := fmt.Sprintf("exp-%05d", i)
		st.add(held(id, d))
		*now = now.Add(2 * time.Minute)
	}
	if len(st.endedOrder) > maxEnded {
		t.Fatalf("endedOrder exceeded cap: %d > %d", len(st.endedOrder), maxEnded)
	}
	if len(st.ended) > maxEnded {
		t.Fatalf("ended map exceeded cap: %d > %d", len(st.ended), maxEnded)
	}

	// Wrap appliedOrder ring and verify unwritten() after wrap keeps FIFO order and bounds.
	var firstKept string
	for i := 0; i < maxApplied+10; i++ {
		id := fmt.Sprintf("app-%05d", i)
		st.add(held(id, d))
		if _, err := st.take(id, ""); err != nil {
			t.Fatalf("take(%s): %v", id, err)
		}
		if i == 11 {
			firstKept = id
		}
	}
	if len(st.appliedOrder) != maxApplied {
		t.Fatalf("appliedOrder len = %d, want %d", len(st.appliedOrder), maxApplied)
	}
	st.add(held("app-unwritten", d))
	if _, err := st.take("app-unwritten", ""); err != nil {
		t.Fatal(err)
	}
	st.unwritten("app-unwritten")
	if _, err := st.take("app-unwritten", ""); codeOf(err) != core.CodeChanged {
		t.Fatalf("wrapped unwritten status = %v, want CodeChanged", err)
	}
	if _, err := st.take(firstKept, ""); codeOf(err) != core.CodeAlreadyApplied {
		t.Fatalf("oldest live applied id after wrap = %v, want CodeAlreadyApplied", err)
	}
	if len(st.ended) > maxApplied+maxEnded {
		t.Fatalf("ended map exceeded combined cap: %d", len(st.ended))
	}
}

func TestFifoSemZeroesReleasedWaiters(t *testing.T) {
	t.Parallel()
	f := newFifoSem(1)
	hold := f.enqueue()
	t1 := f.enqueue()
	t2 := f.enqueue()

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if f.wait(cancelCtx, t1) {
		t.Fatal("cancelled waiter must not be granted slot")
	}
	if !f.wait(context.Background(), hold) {
		t.Fatal("first waiter must hold slot")
	}
	f.release()
	if !f.wait(context.Background(), t2) {
		t.Fatal("second waiter must receive slot")
	}
	f.release()

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.waiters) != 0 {
		t.Fatalf("waiters len = %d, want 0", len(f.waiters))
	}
	for i, w := range f.waiters[:cap(f.waiters)] {
		if w != nil {
			t.Fatalf("backing waiter slot %d retained pointer %p", i, w)
		}
	}
}

func TestReadLoopSingleChunkFastPathAndOversizedLine(t *testing.T) {
	t.Parallel()
	s := New(Config{Limits: Limits{MaxRequestBytes: 128}})
	var out bytes.Buffer
	in := strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol_version":1}}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"` + strings.Repeat("x", 200) + `"}` + "\n" +
			`{"jsonrpc":"2.0","id":3,"method":"shutdown"}` + "\n",
	)
	if err := s.Serve(context.Background(), in, &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d response lines, want 3:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"id":1`) || !strings.Contains(lines[0], `"protocol_version":1`) {
		t.Fatalf("unexpected init response: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"id":null`) || !strings.Contains(lines[1], `larger than 128 bytes`) {
		t.Fatalf("unexpected oversized response: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"id":3`) || !strings.Contains(lines[2], `"schema_version":1`) {
		t.Fatalf("unexpected shutdown response: %s", lines[2])
	}
}
