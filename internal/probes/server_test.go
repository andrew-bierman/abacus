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
