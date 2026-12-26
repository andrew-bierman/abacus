package rex

import (
	"context"
	"testing"
	"time"
)

// The change feed is the local server's. Another host's answer keeps the short polling TTL, since nothing
// would drop it when that host changes.
func TestTheLocalFeedDoesNotExtendARemoteHostsCache(t *testing.T) {
	now := time.Unix(1000, 0)
	f := &fake{}
	m := New(Options{Runner: f, Hosts: []string{"mbp"}, Now: func() time.Time { return now }})
	m.live.Store(true)
	for host, wantReplay := range map[string]bool{"": true, "mbp": false} {
		m.read(context.Background(), host)
		now = now.Add(30 * time.Second)
		if _, replay := m.read(context.Background(), host); replay != wantReplay {
			t.Errorf("host %q: replayed %v after 30s, want %v", host, replay, wantReplay)
		}
	}
}
