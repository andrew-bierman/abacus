package probes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestHostServer_TTLCachingAndBearerAuth(t *testing.T) {
	t.Parallel()
	var quotaCalls atomic.Int32
	now := time.Date(2026, 12, 28, 23, 50, 0, 0, time.UTC)

	srv := NewHostServer(HostServerConfig{
		Host:        "test-host",
		BearerToken: "top-secret",
		DefaultTTL:  30 * time.Second,
		Now:         func() time.Time { return now },
		QuotaProducer: func(context.Context) (QuotaPayload, error) {
			quotaCalls.Add(1)
			return QuotaPayload{
				Schema:      SchemaQuotaV1,
				Host:        "test-host",
				CollectedAt: now.Format(time.RFC3339),
				Entries: []QuotaEntry{
					{Provider: "claude", Windows: []QuotaWindow{{Name: "5h", UsedPct: float64Ptr(25)}}},
				},
			}, nil
		},
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthorized without bearer token
	resp, err := http.Get(ts.URL + "/quota")
	if err != nil {
		t.Fatalf("GET /quota: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}

	// Healthz is unauthenticated
	hresp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	hresp.Body.Close()
	if hresp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", hresp.StatusCode)
	}

	// Authorized HTTPFetcher hits /quota once, then caches
	fetcher, err := NewHTTPFetcher(HTTPConfig{
		URL:         ts.URL + "/quota",
		BearerToken: "top-secret",
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	q1, err := fetcher.FetchQuota(context.Background())
	if err != nil || len(q1.Entries) != 1 || quotaCalls.Load() != 1 {
		t.Fatalf("FetchQuota 1: q=%+v err=%v calls=%d", q1, err, quotaCalls.Load())
	}

	// Invalidate client cache, server still serves from its own 30s cache
	fetcher.Invalidate()
	now = now.Add(10 * time.Second)
	if _, err := fetcher.FetchQuota(context.Background()); err != nil {
		t.Fatal(err)
	}
	if quotaCalls.Load() != 1 {
		t.Fatalf("expected server TTL cache hit, quotaCalls=%d", quotaCalls.Load())
	}

	// After 30s, server refreshes
	fetcher.Invalidate()
	now = now.Add(25 * time.Second)
	if _, err := fetcher.FetchQuota(context.Background()); err != nil {
		t.Fatal(err)
	}
	if quotaCalls.Load() != 2 {
		t.Fatalf("expected server refresh after TTL, quotaCalls=%d", quotaCalls.Load())
	}
}

func TestHostServer_StartAndRenderQR(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := NewHostServer(HostServerConfig{ListenAddr: "127.0.0.1:0"})
	addr, shutdown, err := srv.Start(ctx)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = shutdown(context.Background()) }()

	resp, err := http.Get("http://" + addr + "/spend")
	if err != nil {
		t.Fatalf("GET /spend: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/spend status = %d, want 200", resp.StatusCode)
	}

	qr := RenderPairingQR("http://" + addr)
	if !strings.Contains(qr, "█") && !strings.Contains(qr, "▀") {
		t.Fatalf("expected Unicode block QR output, got %q", qr)
	}
}

func float64Ptr(v float64) *float64 { return &v }

func TestHostServer_ETagAndConditional304(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	srv := NewHostServer(HostServerConfig{
		Host:       "macmini",
		DefaultTTL: 60 * time.Second,
		Now:        func() time.Time { return now },
		QuotaProducer: func(context.Context) (QuotaPayload, error) {
			return QuotaPayload{
				Schema:      SchemaQuotaV1,
				Host:        "macmini",
				CollectedAt: now.Format(time.RFC3339),
				Entries:     []QuotaEntry{},
			}, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Initial GET returns 200 with ETag
	resp1, err := http.Get(ts.URL + "/quota")
	if err != nil {
		t.Fatal(err)
	}
	resp1.Body.Close()
	etag := resp1.Header.Get("ETag")
	if resp1.StatusCode != http.StatusOK || etag == "" {
		t.Fatalf("GET #1 status=%d etag=%q", resp1.StatusCode, etag)
	}

	// 2. Conditional GET with matching If-None-Match returns 304 Not Modified
	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/quota", nil)
	req2.Header.Set("If-None-Match", etag)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", resp2.StatusCode)
	}

	// 3. HTTPFetcher caches ETag and handles 304 transparently after local TTL expires
	fetcherNow := now
	fetcher, err := NewHTTPFetcher(HTTPConfig{
		URL:        ts.URL + "/quota",
		DefaultTTL: 10 * time.Second,
		Now:        func() time.Time { return fetcherNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	res1, err := fetcher.Fetch(context.Background())
	if err != nil || res1.ETag != etag || res1.FromCache {
		t.Fatalf("fetcher #1 err=%v etag=%q fromCache=%v", err, res1.ETag, res1.FromCache)
	}
	// Advance past local fetcher TTL (10s) while server still has same ETag
	fetcherNow = fetcherNow.Add(15 * time.Second)
	res2, err := fetcher.Fetch(context.Background())
	if err != nil || !res2.FromCache || res2.Quota == nil || res2.Quota.Host != "macmini" {
		t.Fatalf("fetcher #2 (304) err=%v fromCache=%v quota=%+v", err, res2.FromCache, res2.Quota)
	}
}

func TestHostServer_CardsDeckProducer(t *testing.T) {
	t.Parallel()
	srv := NewHostServer(HostServerConfig{
		Host: "nucbox",
		CardsDeckProducer: func(context.Context) ([]CardPayload, error) {
			return []CardPayload{
				{
					Schema:      SchemaCardV1,
					ID:          "card-1",
					Title:       "Docker",
					CollectedAt: "2026-12-28T23:55:00Z",
					Blocks:      []CardBlock{{Type: BlockBadge, Label: "ok"}},
				},
				{
					Schema:      SchemaCardV1,
					ID:          "card-2",
					Title:       "NVMe",
					CollectedAt: "2026-12-28T23:55:00Z",
					Blocks:      []CardBlock{{Type: BlockBadge, Label: "healthy"}},
				},
			}, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	fetcher, err := NewHTTPFetcher(HTTPConfig{URL: ts.URL + "/cards"})
	if err != nil {
		t.Fatal(err)
	}
	cards, err := fetcher.FetchCards(context.Background())
	if err != nil {
		t.Fatalf("FetchCards: %v", err)
	}
	if len(cards) != 2 || cards[0].ID != "card-1" || cards[1].ID != "card-2" {
		t.Fatalf("cards = %+v, want [card-1 card-2]", cards)
	}
}

func TestHostServer_SingleflightCoalescesConcurrentMisses(t *testing.T) {
	t.Parallel()
	var quotaCalls, spendCalls, tasksCalls, cardsCalls atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 4)

	srv := NewHostServer(HostServerConfig{
		Host:       "nucbox",
		DefaultTTL: 30 * time.Second,
		QuotaProducer: func(context.Context) (QuotaPayload, error) {
			if quotaCalls.Add(1) == 1 {
				started <- struct{}{}
			}
			<-gate
			return QuotaPayload{Schema: SchemaQuotaV1, Host: "nucbox", Entries: []QuotaEntry{}}, nil
		},
		SpendProducer: func(context.Context) (SpendPayload, error) {
			if spendCalls.Add(1) == 1 {
				started <- struct{}{}
			}
			<-gate
			return SpendPayload{Schema: SchemaSpendV1, Host: "nucbox", Currency: "USD", Entries: []SpendEntry{}}, nil
		},
		TasksProducer: func(context.Context) (TasksPayload, error) {
			if tasksCalls.Add(1) == 1 {
				started <- struct{}{}
			}
			<-gate
			return TasksPayload{Schema: SchemaTasksV1, Host: "nucbox", Entries: []TaskEntry{}}, nil
		},
		CardsDeckProducer: func(context.Context) ([]CardPayload, error) {
			if cardsCalls.Add(1) == 1 {
				started <- struct{}{}
			}
			<-gate
			return []CardPayload{{
				Schema: SchemaCardV1,
				ID:     "c1",
				Title:  "Status",
				Blocks: []CardBlock{{Type: BlockBadge, Label: "ok"}},
			}}, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	endpoints := []string{"/quota", "/spend", "/tasks", "/cards"}
	const perEndpoint = 6
	var wg sync.WaitGroup
	errs := make(chan error, len(endpoints)*perEndpoint)
	for _, ep := range endpoints {
		for i := 0; i < perEndpoint; i++ {
			wg.Add(1)
			go func(path string) {
				defer wg.Done()
				resp, err := http.Get(ts.URL + path)
				if err != nil {
					errs <- err
					return
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK || resp.Header.Get("ETag") == "" {
					errs <- http.ErrHandlerTimeout
				}
			}(ep)
		}
	}
	for range endpoints {
		<-started
	}
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent GET failed: %v", err)
	}
	if quotaCalls.Load() != 1 || spendCalls.Load() != 1 || tasksCalls.Load() != 1 || cardsCalls.Load() != 1 {
		t.Fatalf("expected 1 producer call per endpoint, got quota=%d spend=%d tasks=%d cards=%d",
			quotaCalls.Load(), spendCalls.Load(), tasksCalls.Load(), cardsCalls.Load())
	}
}

func TestHostServer_SingleflightLeaderCancelDoesNotAbortWaiters(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})

	srv := NewHostServer(HostServerConfig{
		Host:       "macmini",
		DefaultTTL: 30 * time.Second,
		QuotaProducer: func(ctx context.Context) (QuotaPayload, error) {
			if calls.Add(1) == 1 {
				close(entered)
			}
			select {
			case <-release:
			case <-ctx.Done():
				return QuotaPayload{}, ctx.Err()
			}
			return QuotaPayload{Schema: SchemaQuotaV1, Host: "macmini", Entries: []QuotaEntry{}}, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderDone := make(chan error, 1)
	go func() {
		req, _ := http.NewRequestWithContext(leaderCtx, http.MethodGet, ts.URL+"/quota", nil)
		resp, err := http.DefaultClient.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		leaderDone <- err
	}()
	<-entered

	waiterStatus := make(chan int, 1)
	go func() {
		resp, err := http.Get(ts.URL + "/quota")
		if err != nil {
			waiterStatus <- 0
			return
		}
		resp.Body.Close()
		waiterStatus <- resp.StatusCode
	}()
	time.Sleep(25 * time.Millisecond)
	cancelLeader()
	<-leaderDone
	close(release)

	if code := <-waiterStatus; code != http.StatusOK {
		t.Fatalf("waiter status = %d, want 200", code)
	}
	if calls.Load() != 1 {
		t.Fatalf("producer calls = %d, want 1", calls.Load())
	}
}

func TestHostServer_FactoryEndpointCachingETagAuthAndPairDiscovery(t *testing.T) {
	t.Parallel()
	var factoryCalls atomic.Int32
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)

	srv := NewHostServer(HostServerConfig{
		Host:        "nucbox",
		BearerToken: "secret-tok",
		DefaultTTL:  30 * time.Second,
		Now:         func() time.Time { return now },
		FactoryProducer: func(context.Context) (core.FactorySnapshot, error) {
			factoryCalls.Add(1)
			return core.FactorySnapshot{
				HostCount: 1,
				TotalRuns: 2,
				Lanes: []core.FactoryHostLane{
					{Host: "nucbox", ActiveCount: 2, Items: []core.FactoryLaneItem{{Key: "run:1", Kind: "run", ID: "ab-1", Host: "nucbox", State: "running"}}},
				},
			}, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. /pair and /v1/pair are unauthenticated and advertise capabilities without leaking secrets.
	for _, path := range []string{"/pair", "/v1/pair"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		var info PairInfo
		decErr := json.NewDecoder(resp.Body).Decode(&info)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || decErr != nil {
			t.Fatalf("GET %s status=%d err=%v", path, resp.StatusCode, decErr)
		}
		if info.Host != "nucbox" || !info.AuthRequired || info.TTLSeconds != 30 {
			t.Fatalf("unexpected pair info: %+v", info)
		}
		if !strings.Contains(strings.Join(info.Endpoints, ","), "/factory") {
			t.Fatalf("expected /factory in pair endpoints, got %v", info.Endpoints)
		}
	}

	// 2. /factory rejects unauthenticated requests.
	unauth, err := http.Get(ts.URL + "/factory")
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /factory = %d, want 401", unauth.StatusCode)
	}

	// 3. Authorized GET /v1/factory returns snapshot with ETag and non-nil slices.
	req1, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/factory", nil)
	req1.Header.Set("Authorization", "Bearer secret-tok")
	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	var snap core.FactorySnapshot
	decErr := json.NewDecoder(resp1.Body).Decode(&snap)
	resp1.Body.Close()
	etag := resp1.Header.Get("ETag")
	if resp1.StatusCode != http.StatusOK || decErr != nil || etag == "" {
		t.Fatalf("authorized /v1/factory status=%d err=%v etag=%q", resp1.StatusCode, decErr, etag)
	}
	if snap.HostCount != 1 || snap.TotalRuns != 2 || snap.CollectedAt == "" || snap.Attention == nil || snap.Events == nil {
		t.Fatalf("unexpected factory snapshot: %+v", snap)
	}

	// 4. Matching If-None-Match hits cache and returns 304 without re-invoking producer.
	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/factory", nil)
	req2.Header.Set("Authorization", "Bearer secret-tok")
	req2.Header.Set("If-None-Match", etag)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotModified || factoryCalls.Load() != 1 {
		t.Fatalf("conditional /factory status=%d calls=%d, want 304 / 1", resp2.StatusCode, factoryCalls.Load())
	}

	// 5. Default HostServer without FactoryProducer serves empty valid JSON arrays.
	defaultSrv := httptest.NewServer(NewHostServer(HostServerConfig{Host: "idle"}).Handler())
	defer defaultSrv.Close()
	defResp, err := http.Get(defaultSrv.URL + "/factory")
	if err != nil {
		t.Fatal(err)
	}
	var defSnap core.FactorySnapshot
	defErr := json.NewDecoder(defResp.Body).Decode(&defSnap)
	defResp.Body.Close()
	if defResp.StatusCode != http.StatusOK || defErr != nil || defSnap.Attention == nil || defSnap.Lanes == nil || defSnap.Events == nil {
		t.Fatalf("default /factory status=%d err=%v snap=%+v", defResp.StatusCode, defErr, defSnap)
	}
}
