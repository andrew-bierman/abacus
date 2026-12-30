package probes

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPFetcher_QuotaCachingAndBearerAuth(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	var gotAuth atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=30")
		_, _ = w.Write([]byte(`{
  "schema": "abacus.quota.v1",
  "host": "mini",
  "collected_at": "2026-12-28T23:00:00Z",
  "entries": [
    {
      "provider": "claude",
      "account": "andrew",
      "windows": [
        {"name": "5h", "used_pct": 42.5},
        {"name": "7d", "used_pct": 18.0}
      ]
    }
  ]
}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 28, 23, 0, 5, 0, time.UTC)
	fetcher, err := NewHTTPFetcher(HTTPConfig{
		URL:         srv.URL,
		BearerToken: "secret-token",
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewHTTPFetcher: %v", err)
	}

	r1, err := fetcher.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch 1: %v", err)
	}
	if r1.FromCache || r1.Quota == nil || hits.Load() != 1 {
		t.Fatalf("unexpected first fetch: cached=%v quota=%v hits=%d", r1.FromCache, r1.Quota, hits.Load())
	}
	if auth, _ := gotAuth.Load().(string); auth != "Bearer secret-token" {
		t.Fatalf("Authorization = %q, want Bearer secret-token", auth)
	}

	// Within max-age=30s -> served from cache without hitting server.
	now = now.Add(10 * time.Second)
	r2, err := fetcher.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch 2: %v", err)
	}
	if !r2.FromCache || hits.Load() != 1 {
		t.Fatalf("expected cache hit on Fetch 2: cached=%v hits=%d", r2.FromCache, hits.Load())
	}

	// Rate limit conversion helper works on cached quota.
	limits, err := fetcher.FetchRateLimits(context.Background(), "fallback")
	if err != nil || len(limits) != 1 || limits[0].Harness != "claude" {
		t.Fatalf("FetchRateLimits = %+v, err=%v", limits, err)
	}

	// After 30s -> cache expires and server is polled again.
	now = now.Add(25 * time.Second)
	r3, err := fetcher.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch 3: %v", err)
	}
	if r3.FromCache || hits.Load() != 2 {
		t.Fatalf("expected fresh fetch after expiry: cached=%v hits=%d", r3.FromCache, hits.Load())
	}
}

func TestHTTPFetcher_SpendPayloadAndNoStore(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(`{
  "schema": "abacus.spend.v1",
  "collected_at": "2026-12-28T23:00:00Z",
  "ttl_seconds": 120,
  "entries": [
    {"provider": "codex", "period": "day", "cost_usd": 12.34}
  ]
}`))
	}))
	defer srv.Close()

	fetcher, err := NewHTTPFetcher(HTTPConfig{URL: srv.URL})
	if err != nil {
		t.Fatalf("NewHTTPFetcher: %v", err)
	}

	s1, err := fetcher.FetchSpend(context.Background())
	if err != nil {
		t.Fatalf("FetchSpend 1: %v", err)
	}
	if len(s1.Entries) != 1 || s1.Entries[0].Provider != "codex" {
		t.Fatalf("unexpected spend: %+v", s1)
	}
	if _, err := fetcher.FetchQuota(context.Background()); err == nil {
		t.Fatal("expected FetchQuota to reject spend payload")
	}
	if hits.Load() != 2 {
		t.Fatalf("expected Cache-Control: no-store to bypass cache, hits=%d", hits.Load())
	}
}

func TestHTTPFetcher_ErrorsAndPayloadCap(t *testing.T) {
	t.Parallel()

	t.Run("rejects invalid URLs", func(t *testing.T) {
		t.Parallel()
		for _, bad := range []string{"", "ftp://example.com/probe", "http:///missing-host"} {
			if _, err := NewHTTPFetcher(HTTPConfig{URL: bad}); err == nil {
				t.Fatalf("expected error for URL %q", bad)
			}
		}
	})

	t.Run("rejects non-2xx status", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "bad gateway", http.StatusBadGateway)
		}))
		defer srv.Close()

		f, _ := NewHTTPFetcher(HTTPConfig{URL: srv.URL})
		if _, err := f.Fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "502") {
			t.Fatalf("expected HTTP 502 error, got %v", err)
		}
	})

	t.Run("enforces MaxPayloadBytes cap", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat(" ", MaxPayloadBytes+10)))
		}))
		defer srv.Close()

		f, _ := NewHTTPFetcher(HTTPConfig{URL: srv.URL})
		if _, err := f.Fetch(context.Background()); !errors.Is(err, ErrPayloadTooLarge) {
			t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
		}
	})
}

func TestHTTPFetcher_TasksAndCardsWithHostServer(t *testing.T) {
	t.Parallel()
	srv := NewHostServer(HostServerConfig{
		Host:       "nucbox",
		DefaultTTL: 30 * time.Second,
		TasksProducer: func(context.Context) (TasksPayload, error) {
			return TasksPayload{
				Schema:      SchemaTasksV1,
				Host:        "nucbox",
				Tracker:     "abacus",
				CollectedAt: "2026-12-29T01:30:00Z",
				Entries:     []TaskEntry{{ID: "t-1", Title: "Verify probes", Status: "open"}},
			}, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	tasksFetcher, err := NewHTTPFetcher(HTTPConfig{URL: ts.URL + "/tasks"})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := tasksFetcher.FetchTaskSnapshot(context.Background(), "fallback")
	if err != nil {
		t.Fatalf("FetchTaskSnapshot: %v", err)
	}
	if snap.Tracker != "abacus" || len(snap.Issues) != 1 || snap.Issues[0].ID != "t-1" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	cardsFetcher, err := NewHTTPFetcher(HTTPConfig{URL: ts.URL + "/cards"})
	if err != nil {
		t.Fatal(err)
	}
	cards, err := cardsFetcher.FetchCards(context.Background())
	if err != nil {
		t.Fatalf("FetchCards: %v", err)
	}
	if len(cards) != 1 || cards[0].Schema != SchemaCardV1 || cards[0].Host != "nucbox" {
		t.Fatalf("unexpected cards: %+v", cards)
	}
	// Second FetchCards call hits TTL cache.
	cards2, err := cardsFetcher.FetchCards(context.Background())
	if err != nil || len(cards2) != 1 {
		t.Fatalf("cached FetchCards failed: %v", err)
	}
}

func TestHTTPFetcherCoalescesConcurrentMisses(t *testing.T) {
	var hits atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(entered)
		}
		<-release
		_, _ = w.Write([]byte(`{"schema":"abacus.quota.v1","probe":"ccswap","host":"nucbox","collected_at":"2026-12-29T12:00:00Z","entries":[]}`))
	}))
	defer ts.Close()

	f, err := NewHTTPFetcher(HTTPConfig{URL: ts.URL, DefaultTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}

	const waiters = 8
	errs := make(chan error, waiters)
	for i := 0; i < waiters; i++ {
		go func() {
			_, ferr := f.Fetch(context.Background())
			errs <- ferr
		}()
	}
	<-entered
	close(release)
	for i := 0; i < waiters; i++ {
		if ferr := <-errs; ferr != nil {
			t.Fatalf("concurrent fetch %d failed: %v", i, ferr)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 upstream HTTP request across %d concurrent misses, got %d", waiters, got)
	}
}

func TestHTTPFetcherCanceledWaiterDoesNotAbortSharedFetch(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = w.Write([]byte(`{"schema":"abacus.quota.v1","probe":"ccswap","host":"nucbox","collected_at":"2026-12-29T12:00:00Z","entries":[]}`))
	}))
	defer ts.Close()

	f, err := NewHTTPFetcher(HTTPConfig{URL: ts.URL, DefaultTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}

	cctx, cancel := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		_, ferr := f.Fetch(cctx)
		leaderErr <- ferr
	}()
	<-entered

	followerErr := make(chan error, 1)
	go func() {
		_, ferr := f.Fetch(context.Background())
		followerErr <- ferr
	}()

	cancel()
	if ferr := <-leaderErr; !errors.Is(ferr, context.Canceled) {
		t.Fatalf("expected canceled leader to return context.Canceled, got %v", ferr)
	}
	close(release)
	if ferr := <-followerErr; ferr != nil {
		t.Fatalf("expected follower to succeed despite canceled leader, got %v", ferr)
	}
}

func TestResolveTTLCapsWhatAPeerAsksFor(t *testing.T) {
	t.Parallel()
	quota := func(secs int) QuotaPayload { return QuotaPayload{TTLSeconds: &secs} }
	spend := func(secs int) SpendPayload { return SpendPayload{TTLSeconds: &secs} }

	cases := []struct {
		name         string
		cacheControl string
		decoded      any
		defaultTTL   time.Duration
		want         time.Duration
	}{
		{"max-age under the cap", "max-age=30", nil, time.Minute, 30 * time.Second},
		{"max-age at the cap", "max-age=3600", nil, time.Minute, maxRemoteTTL},
		{"max-age of one year", "max-age=31536000", nil, time.Minute, maxRemoteTTL},
		{"quoted max-age of one year", `public, max-age="31536000"`, nil, time.Minute, maxRemoteTTL},
		{"max-age overflows time.Duration", "max-age=9223372037", nil, time.Minute, maxRemoteTTL},
		{"max-age wraps time.Duration to a small positive value", "max-age=18446744074", nil, time.Minute, maxRemoteTTL},
		{"max-age is the largest int64", "max-age=9223372036854775807", nil, time.Minute, maxRemoteTTL},
		{"max-age overflows int64", "max-age=99999999999999999999999", nil, time.Minute, maxRemoteTTL},
		{"negative max-age overflows int64", "max-age=-99999999999999999999999", nil, time.Minute, 0},
		{"negative max-age", "max-age=-1", nil, time.Minute, 0},
		{"max-age=0", "max-age=0", quota(120), time.Minute, 0},
		{"no-store", "no-store", quota(120), time.Minute, 0},
		{"no-cache", "no-cache", spend(120), time.Minute, 0},
		{"unreadable max-age falls back to ttl_seconds", "max-age=soon", quota(120), time.Minute, 2 * time.Minute},
		{"max-age wins over ttl_seconds", "max-age=30", quota(120), time.Minute, 30 * time.Second},
		{"quota ttl_seconds under the cap", "", quota(120), time.Minute, 2 * time.Minute},
		{"quota ttl_seconds huge", "", quota(math.MaxInt), time.Minute, maxRemoteTTL},
		{"quota ttl_seconds zero", "", quota(0), time.Minute, 0},
		{"spend ttl_seconds under the cap", "", spend(120), time.Minute, 2 * time.Minute},
		{"spend ttl_seconds huge", "", spend(math.MaxInt), time.Minute, maxRemoteTTL},
		{"no hint uses the default", "", QuotaPayload{}, time.Minute, time.Minute},
		{"your own default is not capped", "", QuotaPayload{}, 2 * time.Hour, 2 * time.Hour},
		{"a negative default means no caching", "", QuotaPayload{}, -1, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := resolveTTL(tc.cacheControl, tc.decoded, tc.defaultTTL); got != tc.want {
				t.Fatalf("resolveTTL(%q, %+v, %s) = %s, want %s", tc.cacheControl, tc.decoded, tc.defaultTTL, got, tc.want)
			}
		})
	}
}

func TestHTTPFetcher_PeerCannotPinAResponsePastTheCap(t *testing.T) {
	t.Parallel()
	const body = `{"schema":"abacus.quota.v1","collected_at":"2026-12-28T23:00:00Z","entries":[]%s}`

	for name, tc := range map[string]struct{ cacheControl, ttlField string }{
		"max-age of one year":          {"max-age=31536000", ""},
		"max-age overflows a duration": {"max-age=9223372036854775807", ""},
		"huge ttl_seconds":             {"", `,"ttl_seconds":2147483647`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				if tc.cacheControl != "" {
					w.Header().Set("Cache-Control", tc.cacheControl)
				}
				_, _ = w.Write([]byte(strings.Replace(body, "%s", tc.ttlField, 1)))
			}))
			defer srv.Close()

			now := time.Date(2026, 12, 28, 23, 0, 5, 0, time.UTC)
			f, err := NewHTTPFetcher(HTTPConfig{URL: srv.URL, Now: func() time.Time { return now }})
			if err != nil {
				t.Fatalf("NewHTTPFetcher: %v", err)
			}
			first, err := f.Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch 1: %v", err)
			}
			if got := first.ExpiresAt.Sub(first.FetchedAt); got != maxRemoteTTL {
				t.Fatalf("cached for %s, want %s", got, maxRemoteTTL)
			}

			now = now.Add(maxRemoteTTL - time.Second)
			if r, err := f.Fetch(context.Background()); err != nil || !r.FromCache || hits.Load() != 1 {
				t.Fatalf("inside the cap: cached=%v hits=%d err=%v", r.FromCache, hits.Load(), err)
			}
			now = now.Add(time.Second)
			if r, err := f.Fetch(context.Background()); err != nil || r.FromCache || hits.Load() != 2 {
				t.Fatalf("at the cap: cached=%v hits=%d err=%v", r.FromCache, hits.Load(), err)
			}
		})
	}
}
