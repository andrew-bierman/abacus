package lambe

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestReadMultiDaemonDiscoversOnce(t *testing.T) {
	var posts atomic.Int32
	srv := fixtureServer(t, &posts)
	dir := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		d := baseDesc("lambe-"+n, "/"+n+".yaml")
		d.Addr, d.BearerToken = strings.TrimPrefix(srv.URL, "http://"), secret
		writeDescriptor(t, dir, "stateapi-"+n+".json", d)
	}
	var pidProbes, idProbes atomic.Int32
	m := New(Options{
		StateDir: dir,
		PidAlive: func(int) bool { pidProbes.Add(1); return true },
		Identity: func(int) (string, error) { idProbes.Add(1); return "id-ok", nil },
		Now:      func() time.Time { return fixtureNow },
	})
	v, err := m.Read(context.Background())
	if err != nil || v.Daemons != 3 {
		t.Fatalf("Read() = daemons:%d err:%v", v.Daemons, err)
	}
	if got := pidProbes.Load(); got != 3 {
		t.Fatalf("PidAlive called %d times for 3 daemons, want 3 (single DiscoverAll pass)", got)
	}
	if got := idProbes.Load(); got != 3 {
		t.Fatalf("Identity called %d times for 3 daemons, want 3 (single DiscoverAll pass)", got)
	}
}

func TestMergeHostsIndexedMatchesReferenceSemantics(t *testing.T) {
	peer := core.Origin{ReadOnly: ReadOnlyPeer}
	mkView := func() View {
		return View{
			Snapshot: Snapshot{
				Runs: []Run{
					{Issue: "R-1", Machine: "Studio", Origin: core.Origin{Instance: "local"}},
					{Issue: "R-2", Machine: "MacMini", Origin: peer},
					{Issue: "R-3", Machine: "other", Origin: peer},
				},
				NeedsHuman: []NeedsHuman{
					{Issue: "N-1", Machine: "MacMini", Origin: peer},
				},
			},
			Queue: Queue{
				Rows: []QueueRow{
					{ID: "Q-1", Machine: "Studio", Origin: core.Origin{Instance: "local"}},
					{ID: "Q-2", Machine: "MacMini", Origin: peer},
				},
			},
		}
	}

	var q1, q2, q3 hostQueue
	q1.Host, q1.Machine, q1.Instance = "me", "studio", "local"
	q1.Runs = append(q1.Runs,
		struct {
			ID       string `json:"id"`
			Phase    string `json:"phase"`
			Workflow string `json:"workflow"`
		}{ID: "R-1", Phase: "dup"},
		struct {
			ID       string `json:"id"`
			Phase    string `json:"phase"`
			Workflow string `json:"workflow"`
		}{ID: "R-4", Phase: "new"},
	)
	q1.Rows = append(q1.Rows,
		struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Reason  string `json:"reason"`
			Blocked bool   `json:"blocked"`
		}{ID: "Q-1", Title: "dup"},
		struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Reason  string `json:"reason"`
			Blocked bool   `json:"blocked"`
		}{ID: "Q-3", Title: "new"},
	)

	q2.Host, q2.Machine, q2.Instance = "mini", "macmini", "inst-1"
	q2.Runs = append(q2.Runs,
		struct {
			ID       string `json:"id"`
			Phase    string `json:"phase"`
			Workflow string `json:"workflow"`
		}{ID: "R-2", Phase: "claimed-dup"},
		struct {
			ID       string `json:"id"`
			Phase    string `json:"phase"`
			Workflow string `json:"workflow"`
		}{ID: "R-5", Phase: "first"},
		struct {
			ID       string `json:"id"`
			Phase    string `json:"phase"`
			Workflow string `json:"workflow"`
		}{ID: "R-5", Phase: "second-dup-within-host"},
	)
	q2.NeedsHuman = append(q2.NeedsHuman,
		struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
			Since  string `json:"since"`
		}{ID: "N-1", Reason: "dup"},
		struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
			Since  string `json:"since"`
		}{ID: "N-2", Reason: "new"},
	)

	// Same host and machine, different instance should NOT be suppressed as duplicate of q2.
	q3.Host, q3.Machine, q3.Instance = "mini", "macmini", "inst-2"
	q3.Runs = append(q3.Runs, struct {
		ID       string `json:"id"`
		Phase    string `json:"phase"`
		Workflow string `json:"workflow"`
	}{ID: "R-5", Phase: "different-instance"})

	qs := []hostQueue{
		q1, q2, q3,
		{Host: "bad\x1b[31m", Error: "down", ErrorKind: "offline"},
		{Host: "bad\x1b[31m", Error: "still down", ErrorKind: "offline"},
	}

	v := mkView()
	mergeHosts(&v, qs)

	if len(v.Snapshot.Runs) != 6 {
		t.Fatalf("runs count = %d, want 6: %+v", len(v.Snapshot.Runs), v.Snapshot.Runs)
	}
	if len(v.Queue.Rows) != 3 {
		t.Fatalf("rows count = %d, want 3: %+v", len(v.Queue.Rows), v.Queue.Rows)
	}
	if len(v.Snapshot.NeedsHuman) != 2 {
		t.Fatalf("needs_human count = %d, want 2: %+v", len(v.Snapshot.NeedsHuman), v.Snapshot.NeedsHuman)
	}
	if !slices.Equal(v.Offline, []string{"bad[31m"}) {
		t.Fatalf("offline = %v, want single sanitized host", v.Offline)
	}
}

func TestAllowedArgvAndLoopbackZeroAllocs(t *testing.T) {
	h1 := hostsArgv("")
	h2 := hostsArgv("/etc/lambe.yaml")
	if !allowedArgv(h1) || !allowedArgv(h2) {
		t.Fatal("hostsArgv should be allowed")
	}
	if allowedArgv([]string{"global", "--json", "--all-hosts", "--timeout", hostsHostTimeout, "--config", ""}) {
		t.Fatal("empty --config must be rejected")
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = allowedArgv(h2) }); allocs != 0 {
		t.Errorf("allowedArgv(hostsArgv) allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = loopback("127.0.0.1:53412") }); allocs != 0 {
		t.Errorf("loopback allocs = %v, want 0", allocs)
	}
	if loopback("127.0.0.1:65536") || !loopback("127.0.0.1:65535") || !loopback("127.0.0.1:1") {
		t.Fatal("loopback port boundary mismatch")
	}
}

func TestReadBoundedStateBodyExactAndCapped(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 4096)
	for _, hint := range []int64{-1, 128, 4096, 8192} {
		got, err := readBoundedStateBody(bytes.NewReader(data), hint, 4096)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("readBoundedStateBody(hint=%d) = len %d err=%v", hint, len(got), err)
		}
		got, err = readBoundedStateBody(bytes.NewReader(data), hint, 1024)
		if err != nil || len(got) != 1024 {
			t.Fatalf("readBoundedStateBody(capped, hint=%d) = len %d err=%v", hint, len(got), err)
		}
		got, err = readBoundedStateBody(bytes.NewReader(data), hint, 100)
		if err != nil || len(got) != 100 {
			t.Fatalf("readBoundedStateBody(small cap, hint=%d) = len %d err=%v", hint, len(got), err)
		}
	}
	if got, err := readBoundedStateBody(bytes.NewReader(data), -1, 0); err != nil || len(got) != 0 {
		t.Fatalf("readBoundedStateBody(zero cap) = len %d err=%v", len(got), err)
	}
}

func BenchmarkMergeHostsLargeFleet(b *testing.B) {
	base := View{}
	qs := make([]hostQueue, 6)
	for h := range qs {
		qs[h].Host = fmt.Sprintf("host-%d", h)
		qs[h].Machine = fmt.Sprintf("machine-%d", h)
		qs[h].Instance = fmt.Sprintf("inst-%d", h)
		for i := 0; i < 150; i++ {
			id := fmt.Sprintf("ISS-%d-%d", h, i)
			qs[h].Rows = append(qs[h].Rows, struct {
				ID      string `json:"id"`
				Title   string `json:"title"`
				Reason  string `json:"reason"`
				Blocked bool   `json:"blocked"`
			}{ID: id, Title: "Task " + id})
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v := base
		mergeHosts(&v, qs)
	}
}
