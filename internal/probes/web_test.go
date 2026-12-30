package probes

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHostServer_WebIndexServedAtRoot(t *testing.T) {
	t.Parallel()

	srv := NewHostServer(HostServerConfig{Host: "nucbox"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	if xcto := resp.Header.Get("X-Content-Type-Options"); xcto != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", xcto)
	}
	if xfo := resp.Header.Get("X-Frame-Options"); xfo != "DENY" {
		t.Fatalf("X-Frame-Options = %q, want DENY", xfo)
	}
	if rp := resp.Header.Get("Referrer-Policy"); rp != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q, want no-referrer", rp)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "connect-src 'self'") {
		t.Fatalf("Content-Security-Policy = %q, missing expected directives", csp)
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	body := string(bodyBytes)
	for _, want := range []string{
		"<!DOCTYPE html>",
		"/healthz",
		"/quota",
		"/spend",
		"/tasks",
		"/cards",
		"sessionStorage",
		"textContent",
		"host-pills",
		"attention-only-toggle",
		"card-search",
		"card-stale-toggle",
		"detail-drawer",
		"blocksMatchQuery",
		"openTaskDrawer",
		"openFactoryItemDrawer",
		"sortCardTableRows",
		"cardSeverityRank",
		"spark-svg",
		"/factory",
		"stat-grid",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("GET / HTML missing %q", want)
		}
	}
	if strings.Contains(body, "innerHTML") {
		t.Fatalf("GET / HTML must not use innerHTML")
	}
	if strings.Contains(body, "onclick=") {
		t.Fatalf("GET / HTML must not use inline onclick handlers")
	}
}

func TestHostServer_WebIndexMethodsAndNotFound(t *testing.T) {
	t.Parallel()

	srv := NewHostServer(HostServerConfig{Host: "nucbox"})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	headResp, err := http.Head(ts.URL + "/")
	if err != nil {
		t.Fatalf("HEAD /: %v", err)
	}
	headBody, _ := io.ReadAll(headResp.Body)
	headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD / status = %d, want 200", headResp.StatusCode)
	}
	if len(headBody) != 0 {
		t.Fatalf("HEAD / body len = %d, want 0", len(headBody))
	}
	if headResp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("HEAD / missing Content-Security-Policy header")
	}

	postResp, err := http.Post(ts.URL+"/", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST /: %v", err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST / status = %d, want 405", postResp.StatusCode)
	}

	nfResp, err := http.Get(ts.URL + "/does-not-exist")
	if err != nil {
		t.Fatalf("GET /does-not-exist: %v", err)
	}
	nfBody, _ := io.ReadAll(nfResp.Body)
	nfResp.Body.Close()
	if nfResp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /does-not-exist status = %d, want 404", nfResp.StatusCode)
	}
	if ct := nfResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("404 Content-Type = %q, want application/json", ct)
	}
	var errPayload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(nfBody, &errPayload); err != nil || errPayload.Error != "not found" {
		t.Fatalf("404 body = %q, want JSON error", string(nfBody))
	}
}

func TestHostServer_WebIndexAndJSONEndpointsWithBearerAuth(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	srv := NewHostServer(HostServerConfig{
		Host:        "nucbox",
		BearerToken: "secret-token",
		Now:         func() time.Time { return now },
		QuotaProducer: func(context.Context) (QuotaPayload, error) {
			return QuotaPayload{
				Schema:      SchemaQuotaV1,
				Host:        "nucbox",
				CollectedAt: now.Format(time.RFC3339),
				Entries:     []QuotaEntry{},
			}, nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Web shell loads without auth so the user can enter the bearer token in the UI.
	rootResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	rootResp.Body.Close()
	if rootResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rootResp.StatusCode)
	}

	// Healthz remains unauthenticated.
	hzResp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	hzResp.Body.Close()
	if hzResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", hzResp.StatusCode)
	}

	// All JSON probe endpoints remain protected when BearerToken is set.
	protected := []string{
		"/quota", "/v1/quota",
		"/spend", "/v1/spend",
		"/tasks", "/v1/tasks",
		"/cards", "/v1/cards",
	}
	client := &http.Client{}
	for _, path := range protected {
		unauthResp, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		unauthResp.Body.Close()
		if unauthResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated GET %s status = %d, want 401", path, unauthResp.StatusCode)
		}

		req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if err != nil {
			t.Fatalf("NewRequest %s: %v", path, err)
		}
		req.Header.Set("Authorization", "Bearer secret-token")
		authResp, err := client.Do(req)
		if err != nil {
			t.Fatalf("authorized GET %s: %v", path, err)
		}
		ct := authResp.Header.Get("Content-Type")
		authResp.Body.Close()
		if authResp.StatusCode != http.StatusOK {
			t.Fatalf("authorized GET %s status = %d, want 200", path, authResp.StatusCode)
		}
		if !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("GET %s Content-Type = %q, want application/json", path, ct)
		}
	}
}
