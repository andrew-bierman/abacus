package rex

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadBlocksCoalescesConcurrentMisses(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var blockCalls, windowCalls atomic.Int32
	var once sync.Once

	r := &blockingRunner{
		onCall: func(ctx context.Context, _ int32, args []string) ([]byte, int, error) {
			once.Do(func() { close(started) })
			select {
			case <-release:
			case <-ctx.Done():
				return nil, -1, ctx.Err()
			}
			if slices.Contains(args, "block") {
				blockCalls.Add(1)
				return []byte(`{"blocks":[{"block_id":"block:11111111","label":"LAM-1"}]}`), 0, nil
			}
			if slices.Contains(args, "window") {
				windowCalls.Add(1)
				return []byte(`{"windows":[{"label":"fm-LAM-1","focused_block_id":"block:11111111"}]}`), 0, nil
			}
			return []byte(`{}`), 0, nil
		},
	}

	m := New(Options{
		Runner:   r,
		CacheTTL: 10 * time.Second,
		LookPath: func(string) (string, error) { return "/fake/rex", nil },
	})
	m.Find("rex", "", m.o.LookPath)
	ss := []session{{ID: "session:11111111", Label: "work"}}

	const callers = 6
	var wg sync.WaitGroup
	byResults := make([]map[string][]block, callers)
	winResults := make([]map[string][]window, callers)

	wg.Add(1)
	go func() {
		defer wg.Done()
		byResults[0], winResults[0] = m.readBlocks(context.Background(), "", ss)
	}()
	<-started

	for i := 1; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			byResults[idx], winResults[idx] = m.readBlocks(context.Background(), "", ss)
		}(i)
	}
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := blockCalls.Load(); got != 1 {
		t.Fatalf("concurrent block ls calls = %d, want 1", got)
	}
	if got := windowCalls.Load(); got != 1 {
		t.Fatalf("concurrent window ls calls = %d, want 1", got)
	}
	for i := range callers {
		if len(byResults[i][ss[0].ID]) != 1 || len(winResults[i][ss[0].ID]) != 1 {
			t.Fatalf("caller %d got unexpected blocks/windows: %+v / %+v", i, byResults[i], winResults[i])
		}
	}

	// Follow-up read hits warm cache without calling runner again.
	by, win := m.readBlocks(context.Background(), "", ss)
	if len(by[ss[0].ID]) != 1 || len(win[ss[0].ID]) != 1 || blockCalls.Load() != 1 || windowCalls.Load() != 1 {
		t.Fatalf("warm cache read unexpected: blocks=%v windows=%v calls=%d/%d", by, win, blockCalls.Load(), windowCalls.Load())
	}
}

func TestParseBlocksAndWindowsSinglePass(t *testing.T) {
	if bs, ok := parseBlocks([]byte(`{"blocks":null,"extra":1}`)); !ok || len(bs) != 0 {
		t.Fatalf("null blocks: got (%v, %v), want (nil, true)", bs, ok)
	}
	if _, ok := parseBlocks([]byte(`{}`)); ok {
		t.Fatal("missing blocks key should return false")
	}
	if _, ok := parseBlocks([]byte(`{"blocks":"bad"}`)); ok {
		t.Fatal("non-array blocks should return false")
	}
	bs, ok := parseBlocks([]byte(`{"blocks":[{"block_id":"block:11111111","label":"ok"},{"block_id":"bad id","label":"drop"}]}`))
	if !ok || len(bs) != 1 || bs[0].ID != "block:11111111" {
		t.Fatalf("parsed blocks = (%+v, %v)", bs, ok)
	}

	if ws, ok := parseWindows([]byte(`{"windows":null}`)); !ok || len(ws) != 0 {
		t.Fatalf("null windows: got (%v, %v), want (nil, true)", ws, ok)
	}
	if _, ok := parseWindows([]byte(`{}`)); ok {
		t.Fatal("missing windows key should return false")
	}
	ws, ok := parseWindows([]byte(`{"windows":[{"label":"tab1","focused_block_id":"block:22222222"},{"label":"tab2","focused_block_id":"bad"}]}`))
	if !ok || len(ws) != 2 || ws[0].Focused != "block:22222222" || ws[1].Focused != "" {
		t.Fatalf("parsed windows = (%+v, %v)", ws, ok)
	}
}

func TestAllowedHostsCachesMergedRexHosts(t *testing.T) {
	r := &blockingRunner{
		onCall: func(_ context.Context, _ int32, _ []string) ([]byte, int, error) {
			return []byte(`{"hosts":[{"host":{"label":"alpha"}},{"host":{"label":"beta"}}]}`), 0, nil
		},
	}
	m := New(Options{
		Runner:       r,
		Hosts:        []string{"static-box"},
		HostsFromRex: true,
		LookPath:     func(string) (string, error) { return "/fake/rex", nil },
	})
	m.Find("rex", "", m.o.LookPath)

	if got := m.allowedHosts(); !slices.Equal(got, []string{"static-box"}) {
		t.Fatalf("before refreshHosts: %v, want [static-box]", got)
	}
	m.refreshHosts(context.Background())
	if got := m.allowedHosts(); !slices.Equal(got, []string{"static-box", "alpha", "beta"}) {
		t.Fatalf("after refreshHosts: %v, want [static-box alpha beta]", got)
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = m.allowedHosts() }); allocs != 0 {
		t.Fatalf("allowedHosts allocated %v times per call, want 0", allocs)
	}
}
