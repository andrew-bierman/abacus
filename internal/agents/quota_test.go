package agents

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestQuotaThresholdWarnsAt95(t *testing.T) {
	for _, tc := range []struct {
		name string
		pct  *float64
		want bool
	}{
		{"unknown", nil, false},
		{"empty", func() *float64 { v := 0.0; return &v }(), false},
		{"well below", func() *float64 { v := 50.0; return &v }(), false},
		{"just below", func() *float64 { v := 94.9; return &v }(), false},
		{"at 95", func() *float64 { v := 95.0; return &v }(), true},
		{"above 95", func() *float64 { v := 95.1; return &v }(), true},
		{"full", func() *float64 { v := 100.0; return &v }(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := QuotaPctWarns(tc.pct); got != tc.want {
				t.Errorf("QuotaPctWarns(%v) = %v, want %v", tc.pct, got, tc.want)
			}
		})
	}
	// either window warns the account
	for _, l := range []core.RateLimit{
		{Harness: core.HarnessClaude, FiveHourPct: func() *float64 { v := 95.0; return &v }(), SevenDayPct: func() *float64 { v := 10.0; return &v }()},
		{Harness: core.HarnessClaude, FiveHourPct: func() *float64 { v := 10.0; return &v }(), SevenDayPct: func() *float64 { v := 95.0; return &v }()},
	} {
		if !QuotaLimitWarns(l) {
			t.Errorf("QuotaLimitWarns(%+v) = false, want true", l)
		}
	}
	if QuotaLimitWarns(core.RateLimit{Harness: core.HarnessClaude}) {
		t.Fatal("unknown windows must not warn")
	}
}

const cswapFixture = `{
  "schemaVersion": 1,
  "activeAccountNumber": 2,
  "accounts": [
    {"number":1,"email":"personal@example.test","alias":"personal","active":false,"usageStatus":"ok",
     "usage":{"sevenDay":{"pct":57.0,"resetsAt":"2026-12-30T20:00:00+00:00"},
              "scoped":[{"pct":99.0,"name":"Fable","resetsAt":"2026-12-30T20:00:00+00:00"}]},
     "plan":{"label":"Ultra","tier":"default_claude_max_20x"},
     "usageFetchedAt":"2026-12-20T17:17:03Z"},
    {"number":2,"email":"work@example.test","alias":"work","active":true,"usageStatus":"ok",
     "usage":{"fiveHour":{"pct":0.0},
              "sevenDay":{"pct":22.0,"resetsAt":"2027-01-01T12:00:00+00:00"},
              "scoped":[{"pct":0.0,"name":"Fable"}]},
     "plan":{"label":"Max","tier":"default_claude_max_20x"},
     "usageFetchedAt":"2026-12-20T17:18:03Z"},
    {"number":3,"email":"disabled@example.test","alias":"disabled","disabled":true,
     "usage":{"fiveHour":{"pct":99.0},"sevenDay":{"pct":99.0}}},
    {"number":4,"email":"nousage@example.test","alias":"nousage","usage":{"fiveHour":{},"sevenDay":{"resetsAt":"2026-12-30T20:00:00Z"}}},
    {"number":5,"email":"noalias@example.test","usage":{"sevenDay":{"pct":44.0}}}
  ]
}`

func TestParseCswapQuotaKeepsAccountsAndIgnoresScopedAndDisabled(t *testing.T) {
	lims, err := ParseCswapQuota([]byte(cswapFixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(lims) != 3 {
		t.Fatalf("got %d limits, want 3 (disabled and usage-less accounts omitted): %+v", len(lims), lims)
	}
	p, w, raw := lims[0], lims[1], lims[2]
	if p.Harness != core.HarnessClaude || p.Account != "personal" || p.Plan != "Ultra" || p.FiveHourPct != nil || p.SevenDayPct == nil || *p.SevenDayPct != 57 {
		t.Fatalf("personal: %+v", p)
	}
	if p.SevenDayResets != "2026-12-30T20:00:00Z" || p.UpdatedAt != "2026-12-20T17:17:03Z" {
		t.Errorf("personal times: resets %q updated %q", p.SevenDayResets, p.UpdatedAt)
	}
	if QuotaLimitWarns(p) {
		t.Errorf("a 99%% scoped model allowance must not warn the whole account: %+v", p)
	}
	if w.Account != "work" || w.FiveHourPct == nil || *w.FiveHourPct != 0 || w.SevenDayPct == nil || *w.SevenDayPct != 22 || w.Plan != "Max" {
		t.Fatalf("work: %+v", w)
	}
	if w.FiveHourResets != "" || w.ShortWindowMinutes != shortWindowMinutes || w.LongWindowMinutes != longWindowMinutes {
		t.Errorf("work windows: %+v", w)
	}
	if raw.Account != "noalias@example.test" || raw.UpdatedAt != "" || raw.SevenDayPct == nil || *raw.SevenDayPct != 44 {
		t.Errorf("email fallback: %+v", raw)
	}
	if _, err := ParseCswapQuota([]byte(`{"schemaVersion":9,"accounts":[]}`)); err == nil {
		t.Error("an unknown schema version must be refused")
	}
	if _, err := ParseCswapQuota([]byte(`not json`)); err == nil {
		t.Error("bad JSON must be refused")
	}
}

func TestCswapQuotaMissingBinaryIsGraceful(t *testing.T) {
	lims, err := CswapQuota(context.Background(), "/nonexistent/cswap-for-abacus-test")
	if err == nil || len(lims) != 0 {
		t.Fatalf("missing cswap: lims=%v err=%v, want an error and no invented limits", lims, err)
	}
}

func TestLocalCswapAccountsPreferCswapAndFallBackToStatusLine(t *testing.T) {
	fresh := `{"five_hour":{"used_percentage":35,"resets_at":1767268800},"seven_day":{"used_percentage":12,"resets_at":1767355200},"updated_at":1767265200}`
	fsys := fstest.MapFS{"home/u/.claude/abtop-rate-limits.json": file(fresh, time.Minute)}
	cswapTwo := []core.RateLimit{
		{Harness: core.HarnessClaude, Account: "personal", SevenDayPct: func() *float64 { v := 57.0; return &v }(), UpdatedAt: "2026-01-01T11:59:00Z"},
		{Harness: core.HarnessClaude, Account: "work", FiveHourPct: func() *float64 { v := 0.0; return &v }(), UpdatedAt: "2026-01-01T11:59:30Z"},
	}
	clock := now
	l := NewLocal(Options{
		FS: fsys, Home: "/home/u", Now: func() time.Time { return clock },
		Procs: func(context.Context) ([]Proc, error) { return nil, nil },
		Panes: func(context.Context) ([]Pane, error) { return nil, nil },
		Dirty: func(context.Context, string) (core.AgentGit, bool) { return core.AgentGit{}, false },
		Host:  fixtureHost,
		Cswap: func(context.Context) ([]core.RateLimit, error) { return cswapTwo, nil },
	})
	got := l.rateLimits(context.Background(), nil)
	if len(got) != 2 || got[0].Account != "personal" || got[1].Account != "work" {
		t.Fatalf("cswap accounts must replace the single status-line reading: %+v", got)
	}
	// Advance past the cache TTL so the failing cswap triggers fallback.
	clock = clock.Add(cswapTTL + time.Second)
	l.o.Cswap = func(context.Context) ([]core.RateLimit, error) { return nil, errors.New("cswap missing") }
	got = l.rateLimits(context.Background(), nil)
	if len(got) != 1 || got[0].Account != "" || got[0].FiveHourPct == nil || *got[0].FiveHourPct != 35 {
		t.Fatalf("fallback to the status-line reading: %+v", got)
	}
	if len(got) != 1 || strings.Contains(got[0].Account, "cswap") {
		t.Fatalf("unexpected fallback shape: %+v", got)
	}
}

func TestLocalCswapCacheTTLBackoffCoalescingAndIsolation(t *testing.T) {
	clock := now
	var calls atomic.Int32
	v1 := 42.0
	v2 := 77.0
	failNext := false
	l := NewLocal(Options{
		FS: fstest.MapFS{}, Home: "/home/u", Now: func() time.Time { return clock },
		Procs: func(context.Context) ([]Proc, error) { return nil, nil },
		Panes: func(context.Context) ([]Pane, error) { return nil, nil },
		Dirty: func(context.Context, string) (core.AgentGit, bool) { return core.AgentGit{}, false },
		Host:  fixtureHost,
		Cswap: func(ctx context.Context) ([]core.RateLimit, error) {
			n := calls.Add(1)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if failNext {
				return nil, errors.New("cswap broken")
			}
			pct := v1
			if n > 1 {
				pct = v2
			}
			return []core.RateLimit{{Harness: core.HarnessClaude, Account: "work", FiveHourPct: &pct}}, nil
		},
	})

	// First Agents call populates the cache; repeated reads within TTL reuse it without re-invoking cswap.
	_, extra1, err := l.Agents(context.Background())
	if err != nil {
		t.Fatalf("Agents 1: %v", err)
	}
	if len(extra1.RateLimits) != 1 || *extra1.RateLimits[0].FiveHourPct != 42 {
		t.Fatalf("first read = %+v", extra1.RateLimits)
	}
	// Mutating the returned pointer must never corrupt the cached copy.
	*extra1.RateLimits[0].FiveHourPct = 99
	clock = clock.Add(10 * time.Second)
	_, extra2, err := l.Agents(context.Background())
	if err != nil {
		t.Fatalf("Agents 2: %v", err)
	}
	if calls.Load() != 1 || len(extra2.RateLimits) != 1 || *extra2.RateLimits[0].FiveHourPct != 42 {
		t.Fatalf("cached read = %+v (calls=%d), want 42 and 1 call", extra2.RateLimits, calls.Load())
	}

	// Advancing past TTL triggers a fresh cswap read.
	clock = clock.Add(cswapTTL)
	_, extra3, err := l.Agents(context.Background())
	if err != nil {
		t.Fatalf("Agents 3: %v", err)
	}
	if calls.Load() != 2 || len(extra3.RateLimits) != 1 || *extra3.RateLimits[0].FiveHourPct != 77 {
		t.Fatalf("refreshed read = %+v (calls=%d), want 77 and 2 calls", extra3.RateLimits, calls.Load())
	}

	// A canceled caller keeps the last settled limits without backing off.
	clock = clock.Add(cswapTTL)
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	gotCanceled := l.readCswap(canceledCtx, clock)
	if len(gotCanceled) != 1 || *gotCanceled[0].FiveHourPct != 77 {
		t.Fatalf("canceled read = %+v, want last settled 77", gotCanceled)
	}
	// Because the previous call was canceled, the next non-canceled call retries immediately.
	failNext = true
	gotErr := l.readCswap(context.Background(), clock)
	if len(gotErr) != 0 {
		t.Fatalf("non-canceled failure must clear limits for fallback, got %+v", gotErr)
	}
	callsAfterErr := calls.Load()
	// Repeated polls within TTL honor the failure backoff instead of hammering cswap.
	clock = clock.Add(5 * time.Second)
	_ = l.readCswap(context.Background(), clock)
	if calls.Load() != callsAfterErr {
		t.Fatalf("failure backoff violated: calls %d -> %d", callsAfterErr, calls.Load())
	}

	// Concurrent overlapping probes coalesce into a single cswap invocation.
	started := make(chan struct{})
	release := make(chan struct{})
	var probeCalls atomic.Int32
	l2 := NewLocal(Options{
		FS: fstest.MapFS{}, Home: "/home/u", Now: func() time.Time { return clock },
		Procs: func(context.Context) ([]Proc, error) { return nil, nil },
		Panes: func(context.Context) ([]Pane, error) { return nil, nil },
		Dirty: func(context.Context, string) (core.AgentGit, bool) { return core.AgentGit{}, false },
		Host:  fixtureHost,
		Cswap: func(context.Context) ([]core.RateLimit, error) {
			if probeCalls.Add(1) == 1 {
				close(started)
				<-release
			}
			pct := 55.0
			return []core.RateLimit{{Harness: core.HarnessClaude, Account: "work", FiveHourPct: &pct}}, nil
		},
	})
	done := make(chan []core.RateLimit, 1)
	go func() {
		done <- l2.readCswap(context.Background(), clock)
	}()
	<-started
	// Second overlapping call must not block or launch a duplicate cswap invocation.
	if overlap := l2.readCswap(context.Background(), clock); len(overlap) != 0 {
		t.Fatalf("overlapping cold probe returned %+v, want empty last settled", overlap)
	}
	close(release)
	first := <-done
	if probeCalls.Load() != 1 || len(first) != 1 || *first[0].FiveHourPct != 55 {
		t.Fatalf("coalesced probe: calls=%d first=%+v", probeCalls.Load(), first)
	}
}

// The cswap read that Agents overlaps with the file walk runs on a goroutine of its own, where the caller's
// recovery cannot see a panic: a reader that panics costs that poll its cswap quota, not the process.
func TestAPanickingCswapReaderCostsThePollItsQuotaNotTheProcess(t *testing.T) {
	var calls atomic.Int32
	l := NewLocal(Options{
		FS: fstest.MapFS{}, Home: "/home/u", Now: func() time.Time { return now },
		Procs: func(context.Context) ([]Proc, error) { return nil, nil },
		Panes: func(context.Context) ([]Pane, error) { return nil, nil },
		Dirty: func(context.Context, string) (core.AgentGit, bool) { return core.AgentGit{}, false },
		Host:  fixtureHost,
		Cswap: func(context.Context) ([]core.RateLimit, error) {
			if calls.Add(1) == 1 {
				panic("cswap reader bug")
			}
			pct := 12.0
			return []core.RateLimit{{Harness: core.HarnessClaude, Account: "work", FiveHourPct: &pct}}, nil
		},
	})
	_, extra, err := l.Agents(context.Background())
	if err != nil {
		t.Fatalf("Agents with a panicking cswap reader: %v", err)
	}
	if len(extra.RateLimits) != 0 || calls.Load() != 1 {
		t.Fatalf("a panicked read: limits=%+v calls=%d, want no cswap limits and one call", extra.RateLimits, calls.Load())
	}
	// Nothing was remembered and the probe is not left in flight, so the next poll reads again and gets the real answer.
	l.mu.Lock()
	probing := l.cswap.probing
	l.mu.Unlock()
	if probing {
		t.Fatal("the panicked probe is still recorded as in flight")
	}
	_, extra, err = l.Agents(context.Background())
	if err != nil {
		t.Fatalf("Agents after the panic: %v", err)
	}
	if calls.Load() != 2 || len(extra.RateLimits) != 1 || *extra.RateLimits[0].FiveHourPct != 12 {
		t.Fatalf("the poll after the panic: limits=%+v calls=%d, want 12 and two calls", extra.RateLimits, calls.Load())
	}
}
