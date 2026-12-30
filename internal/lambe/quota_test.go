package lambe

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func floatPtr(v float64) *float64 { return &v }
func boolPtr(v bool) *bool        { return &v }

func TestClientQuotaReadsCswapAndSpend(t *testing.T) {
	const token = "quota-bearer-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/api/v1/quota" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		resp := QuotaResponse{
			SchemaVersion: 1,
			Daemon:        Daemon{PID: 42, Machine: "nucbox"},
			AsOf:          "2026-12-28T20:10:00Z",
			Cswap: CswapQuota{
				Available:           true,
				ActiveAccountNumber: 1,
				Accounts: []CswapAccount{{
					Number:         1,
					Alias:          "personal",
					Plan:           "Ultra",
					UsageFetchedAt: "2026-12-28T20:09:00Z",
					SevenDay: &CswapWindow{
						Pct:                   floatPtr(57),
						ResetsAt:              "2026-12-30T20:00:00Z",
						ExpectedPct:           floatPtr(71.4),
						AheadOfPace:           boolPtr(false),
						WillLastToReset:       boolPtr(true),
						ProjectedExhaustionAt: "2027-01-01T14:21:08Z",
					},
				}},
			},
		}
		if r.URL.Query().Get("spend") == "1" {
			resp.Spend = &SpendSummary{
				Available:    true,
				TTLSeconds:   600,
				TotalCostUSD: 14.5,
				TotalTokens:  900000,
				Harnesses:    []HarnessSpend{{Harness: "claude", TotalCostUSD: 14.5, TotalTokens: 900000}},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)

	c, err := NewPeerClient(Peer{Name: "nucbox", Addr: srv.Listener.Addr().String(), BearerToken: token}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	q, err := c.Quota(context.Background(), false)
	if err != nil {
		t.Fatalf("Quota(false): %v", err)
	}
	if !q.Cswap.Available || q.Spend != nil || len(q.Cswap.Accounts) != 1 {
		t.Fatalf("q = %+v", q)
	}
	sd := q.Cswap.Accounts[0].SevenDay
	if sd == nil || *sd.ExpectedPct != 71.4 || !*sd.WillLastToReset || *sd.AheadOfPace {
		t.Fatalf("seven_day = %+v", sd)
	}

	qs, err := c.Quota(context.Background(), true)
	if err != nil {
		t.Fatalf("Quota(true): %v", err)
	}
	if qs.Spend == nil || !qs.Spend.Available || qs.Spend.TotalCostUSD != 14.5 {
		t.Fatalf("spend = %+v", qs.Spend)
	}
}

func TestModuleQuotaRateLimitsAggregatesPeersAndKeepsFreshest(t *testing.T) {
	const tokA = "token-peer-a"
	const tokB = "token-peer-b"
	const tokC = "token-peer-c"

	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tokA || r.URL.Path != "/api/v1/quota" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(QuotaResponse{
			SchemaVersion: 1,
			Daemon:        Daemon{Machine: "nucbox"},
			Cswap: CswapQuota{
				Available: true,
				Accounts: []CswapAccount{
					{
						Alias:          "personal",
						Plan:           "Ultra",
						UsageFetchedAt: "2026-12-28T19:00:00Z", // older than srvB
						SevenDay:       &CswapWindow{Pct: floatPtr(50), ExpectedPct: floatPtr(70), WillLastToReset: boolPtr(true)},
					},
					{
						Alias:          "work",
						Plan:           "Max",
						UsageFetchedAt: "2026-12-28T20:05:00Z",
						FiveHour:       &CswapWindow{Pct: floatPtr(82), ExpectedPct: floatPtr(40), AheadOfPace: boolPtr(true), WillLastToReset: boolPtr(false)},
					},
				},
			},
		})
	}))
	t.Cleanup(srvA.Close)

	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tokB || r.URL.Path != "/api/v1/quota" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(QuotaResponse{
			SchemaVersion: 1,
			Daemon:        Daemon{Machine: "macmini"},
			Cswap: CswapQuota{
				Available: true,
				Accounts: []CswapAccount{{
					Alias:          "personal",
					Plan:           "Ultra",
					UsageFetchedAt: "2026-12-28T20:08:00Z", // newer -> must win
					SevenDay: &CswapWindow{
						Pct:                   floatPtr(58),
						ResetsAt:              "2026-12-30T20:00:00Z",
						ExpectedPct:           floatPtr(71.4),
						AheadOfPace:           boolPtr(false),
						WillLastToReset:       boolPtr(true),
						ProjectedExhaustionAt: "2027-01-01T14:21:08Z",
					},
				}},
			},
		})
	}))
	t.Cleanup(srvB.Close)

	// Older peer without /api/v1/quota returns 404; healthy peers must still succeed.
	srvC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srvC.Close)

	peersPath := filepath.Join(t.TempDir(), "lambe-peers.json")
	rawPeers, _ := json.Marshal(map[string]any{
		"schema_version": 1,
		"peers": []map[string]string{
			{"name": "nucbox", "addr": srvA.Listener.Addr().String(), "bearer_token": tokA},
			{"name": "macmini", "addr": srvB.Listener.Addr().String(), "bearer_token": tokB},
			{"name": "old-peer", "addr": srvC.Listener.Addr().String(), "bearer_token": tokC},
		},
	})
	if err := os.WriteFile(peersPath, rawPeers, 0o600); err != nil {
		t.Fatal(err)
	}

	m := New(Options{
		StateDir:  t.TempDir(),
		PeersPath: peersPath,
		Timeout:   2 * time.Second,
	})
	lims, err := m.QuotaRateLimits(context.Background())
	if err != nil {
		t.Fatalf("QuotaRateLimits: %v", err)
	}
	if len(lims) != 2 {
		t.Fatalf("want 2 deduplicated accounts, got %d: %+v", len(lims), lims)
	}

	byAcct := map[string]core.RateLimit{}
	for _, l := range lims {
		byAcct[l.Account] = l
	}
	p := byAcct["personal"]
	if p.SourceHost != "macmini" || p.SevenDayPct == nil || *p.SevenDayPct != 58 ||
		p.SevenDayExpectedPct == nil || *p.SevenDayExpectedPct != 71.4 ||
		p.SevenDayWillLast == nil || !*p.SevenDayWillLast ||
		p.SevenDayExhaustionAt != "2027-01-01T14:21:08Z" {
		t.Fatalf("personal (expected fresher macmini) = %+v", p)
	}
	w := byAcct["work"]
	if w.SourceHost != "nucbox" || w.FiveHourPct == nil || *w.FiveHourPct != 82 ||
		w.FiveHourWillLast == nil || *w.FiveHourWillLast ||
		w.FiveHourAheadOfPace == nil || !*w.FiveHourAheadOfPace {
		t.Fatalf("work = %+v", w)
	}
}

func TestQuotaToRateLimitsIgnoresUnavailableAndSanitizes(t *testing.T) {
	if got := QuotaToRateLimits(QuotaResponse{Cswap: CswapQuota{Available: false}}, "nucbox"); got != nil {
		t.Fatalf("unavailable quota returned %+v", got)
	}
	got := QuotaToRateLimits(QuotaResponse{
		Daemon: Daemon{Machine: "nucbox\x1b[31m"},
		Cswap: CswapQuota{
			Available: true,
			Accounts: []CswapAccount{{
				Alias:    "personal\x1b[0m",
				Plan:     "Ultra",
				SevenDay: &CswapWindow{Pct: floatPtr(57), ExpectedPct: floatPtr(71)},
			}},
		},
	}, "")
	if len(got) != 1 || got[0].Account != "personal[0m" || got[0].SourceHost != "nucbox[31m" {
		t.Fatalf("sanitized = %+v", got)
	}
}

func TestTailscaleHostValidationAndQuotaSingleDiscover(t *testing.T) {
	for _, tc := range []struct {
		host string
		want bool
	}{
		{"100.64.0.1", true},
		{"100.127.255.254", true},
		{"100.63.0.1", false},
		{"fd7a:115c:a1e0::1", true},
		{"fd7a:115c:a1e1::1", false},
		{"nucbox.tail1234.ts.net", true},
		{"nucbox.tail1234.ts.net.", true},
		{"ts.net", false},
		{"foo..ts.net", false},
		{"-bad.tail.ts.net", false},
		{"bad-.tail.ts.net", false},
		{"bad_host.tail.ts.net", false},
	} {
		if got := tailscaleHost(tc.host); got != tc.want {
			t.Errorf("tailscaleHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}

	// Verify quotaSources discovers descriptors in a single pass even when multiple daemons exist.
	stateDir := t.TempDir()
	liveDir := filepath.Join(stateDir, "live")
	if err := os.MkdirAll(liveDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"a", "b"} {
		desc := fmt.Sprintf(`{"schema_version":1,"instance":%q,"pid":%d,"addr":"127.0.0.1:%d","bearer_token":"tok-%s"}`, name, 1000+i, 9100+i, name)
		if err := os.WriteFile(filepath.Join(liveDir, "stateapi-"+name+".json"), []byte(desc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	aliveChecks := 0
	m := New(Options{
		StateDir: stateDir,
		PidAlive: func(int) bool {
			aliveChecks++
			return true
		},
	})
	srcs := m.quotaSources(context.Background())
	if len(srcs) != 2 {
		t.Fatalf("quotaSources len = %d, want 2", len(srcs))
	}
	if aliveChecks != 2 {
		t.Fatalf("PidAlive called %d times across 2 daemons, want 2 (single DiscoverAll pass)", aliveChecks)
	}
}
