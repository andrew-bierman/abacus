package agents

import (
	"context"
	"errors"
	"strings"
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
	l := NewLocal(Options{
		FS: fsys, Home: "/home/u", Now: func() time.Time { return now },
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
	l.o.Cswap = func(context.Context) ([]core.RateLimit, error) { return nil, errors.New("cswap missing") }
	got = l.rateLimits(context.Background(), nil)
	if len(got) != 1 || got[0].Account != "" || got[0].FiveHourPct == nil || *got[0].FiveHourPct != 35 {
		t.Fatalf("fallback to the status-line reading: %+v", got)
	}
	if len(got) != 1 || strings.Contains(got[0].Account, "cswap") {
		t.Fatalf("unexpected fallback shape: %+v", got)
	}
}
