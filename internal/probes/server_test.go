package probes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
