package rex

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The change feed is the local server's. Another host's answer keeps the short polling TTL, since nothing
// would drop it when that host changes.
func TestTheLocalFeedDoesNotExtendARemoteHostsCache(t *testing.T) {
	now := time.Unix(1000, 0)
	healthy := resp{out: `{"sessions":[]}`}
	f := &fake{resp: map[string]resp{lsLocal: healthy, "-S mbp " + lsLocal: healthy}}
	m := New(Options{Runner: f, Hosts: []string{"mbp"}, Now: func() time.Time { return now }})
	m.live.Store(true)
	for host, wantReplay := range map[string]bool{"": true, "mbp": false} {
		if res, _ := m.read(context.Background(), host); res.err != nil {
			t.Fatal(res.err)
		}
		now = now.Add(30 * time.Second)
		if _, replay := m.read(context.Background(), host); replay != wantReplay {
			t.Errorf("host %q: replayed %v after 30s, want %v", host, replay, wantReplay)
		}
	}
}

// A failure is not an answer the change feed keeps fresh: no event says "rex answers again", so with the feed
// connected one timed-out read must be retried on the short TTL, not replayed for a minute.
func TestAConnectedFeedDoesNotExtendAFailedRead(t *testing.T) {
	now := time.Unix(1000, 0)
	f := &fake{resp: map[string]resp{lsLocal: {err: core.ErrTimedOut, exit: -1}}}
	m := New(Options{Runner: f, Now: func() time.Time { return now }})
	m.live.Store(true)
	if res, _ := m.read(context.Background(), ""); res.err == nil {
		t.Fatal("the scripted read did not fail")
	}
	now = now.Add(defaultCacheTTL / 2)
	if _, replay := m.read(context.Background(), ""); !replay {
		t.Fatal("within the short TTL a failure is still paid for once")
	}
	f.mu.Lock()
	f.resp[lsLocal] = resp{out: `{"sessions":[]}`}
	f.mu.Unlock()
	now = now.Add(defaultCacheTTL)
	if res, replay := m.read(context.Background(), ""); replay || res.err != nil {
		t.Fatalf("after the short TTL: replay %v, err %v", replay, res.err)
	}
}

// The same for panes: a session whose panes could not be read has none in that answer, and the feed must not
// keep the hole for a minute.
func TestAConnectedFeedDoesNotExtendAPartialPaneRead(t *testing.T) {
	now := time.Unix(1000, 0)
	ss := []session{{ID: "s1"}}
	blocks, windows := strings.Join(blocksArgv("", "s1"), " "), strings.Join(windowsArgv("", "s1"), " ")
	f := &fake{resp: map[string]resp{blocks: {exit: 1}, windows: {out: `{"windows":[]}`}}}
	m := New(Options{Runner: f, Now: func() time.Time { return now }})
	m.live.Store(true)
	if by, _ := m.readBlocks(context.Background(), "", ss); len(by) != 0 {
		t.Fatalf("panes: %v", by)
	}
	f.mu.Lock()
	f.resp[blocks] = resp{out: `{"blocks":[]}`}
	f.mu.Unlock()
	now = now.Add(blockCacheTTL + time.Second)
	if by, _ := m.readBlocks(context.Background(), "", ss); len(by) != 1 {
		t.Fatalf("the failed pane read was replayed: %v", by)
	}
	calls := len(f.called())
	now = now.Add(blockCacheTTL + time.Second)
	m.readBlocks(context.Background(), "", ss)
	if got := len(f.called()); got != calls {
		t.Fatalf("a complete read keeps the feed's long TTL: %d calls, then %d", calls, got)
	}
}
