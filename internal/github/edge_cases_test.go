package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestNewValidationAndMetadataEdgeCases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{
			name: "negative project number",
			cfg:  Config{Owner: "acme", Repo: "abacus", ProjectNumber: -1},
			want: "invalid GitHub project number",
		},
		{
			name: "project without token",
			cfg:  Config{Owner: "acme", ProjectNumber: 5},
			want: "requires a token",
		},
		{
			name: "invalid state",
			cfg:  Config{Owner: "acme", Repo: "abacus", State: "archived"},
			want: "invalid GitHub issue state",
		},
		{
			name: "non-loopback http rejected",
			cfg:  Config{Owner: "acme", Repo: "abacus", BaseURL: "http://api.example.com"},
			want: "HTTPS",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := New(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("New(%+v) err = %v, want substring %q", tc.cfg, err, tc.want)
			}
		})
	}

	p, err := New(Config{
		Owner:             "acme",
		Repo:              "abacus",
		ProjectNumber:     7,
		Token:             "tok",
		MaxPages:          maxAllowedPages + 50,
		BaseURL:           "http://127.0.0.1:8080",
		AllowInsecureHTTP: false,
	})
	if err != nil {
		t.Fatalf("New loopback: %v", err)
	}
	if p.maxPages != maxAllowedPages {
		t.Errorf("maxPages = %d, want %d", p.maxPages, maxAllowedPages)
	}
	if got := p.TrackerName(); got != "acme/abacus (project #7)" {
		t.Errorf("TrackerName = %q", got)
	}
	if got := p.Root(); got != "github:acme/abacus/project/7" {
		t.Errorf("Root = %q", got)
	}
}

func TestHTTPErrorAndParseNextLinkEdgeCases(t *testing.T) {
	t.Parallel()

	pNoTok := &Provider{owner: "acme", repo: "abacus"}
	pTok := &Provider{owner: "acme", repo: "abacus", token: "secret"}

	if err := pNoTok.httpError(http.StatusUnauthorized, nil, []byte(`{"message":"Bad credentials"}`)); !strings.Contains(err.Error(), "Bad credentials") {
		t.Errorf("401 with message = %v", err)
	}
	if err := pNoTok.httpError(http.StatusUnauthorized, nil, nil); !strings.Contains(err.Error(), "check token") {
		t.Errorf("401 empty = %v", err)
	}
	hdr := http.Header{}
	hdr.Set("X-RateLimit-Remaining", "0")
	hdr.Set("X-RateLimit-Reset", "1798503300")
	if err := pNoTok.httpError(http.StatusForbidden, hdr, nil); !strings.Contains(err.Error(), "configure a GitHub token") || !strings.Contains(err.Error(), "resets at") {
		t.Errorf("403 rate limit no token = %v", err)
	}
	if err := pTok.httpError(http.StatusForbidden, http.Header{}, []byte(`{"message":"forbidden"}`)); !strings.Contains(err.Error(), "access denied") {
		t.Errorf("403 access denied = %v", err)
	}
	if err := pNoTok.httpError(http.StatusNotFound, nil, nil); !strings.Contains(err.Error(), "if private") {
		t.Errorf("404 no token = %v", err)
	}
	if err := pTok.httpError(http.StatusNotFound, nil, nil); strings.Contains(err.Error(), "if private") {
		t.Errorf("404 with token = %v", err)
	}
	if err := pTok.httpError(http.StatusInternalServerError, nil, []byte(`{"message":"boom"}`)); !strings.Contains(err.Error(), "boom") {
		t.Errorf("500 with message = %v", err)
	}
	if err := pTok.httpError(http.StatusBadGateway, nil, nil); !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("502 empty = %v", err)
	}

	if got := parseNextLink(`<https://api.github.com/items?page=2>; rel=next, <https://api.github.com/items?page=5>; rel="last"`); got != "https://api.github.com/items?page=2" {
		t.Errorf("parseNextLink unquoted = %q", got)
	}
	if got := parseNextLink(`invalid, <>; rel="next"`); got != "" {
		t.Errorf("parseNextLink invalid = %q", got)
	}
}

func TestTasksReportReadTaskErrorsAndConcurrentFingerprint(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/abacus/issues":
			w.Header().Set("ETag", `"etag-1"`)
			if r.Header.Get("If-None-Match") == `"etag-1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"number": 10, "title": "Open issue", "state": "open", "updated_at": "2026-12-29T10:00:00Z"},
				{"number": 11, "title": "Closed issue", "state": "closed", "updated_at": "2026-12-29T09:00:00Z"},
			})
		case "/repos/acme/abacus/issues/12":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":       12,
				"title":        "PR item",
				"state":        "open",
				"pull_request": map[string]any{},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p, err := New(Config{Owner: "acme", Repo: "abacus", BaseURL: srv.URL, Token: "tok"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	rep, err := p.Tasks(ctx)
	if err != nil {
		t.Fatalf("Tasks: %v", err)
	}
	if rep.Counts.Total != 2 || rep.Counts.Ready != 1 || rep.Counts.Closed != 1 {
		t.Errorf("Tasks counts = %+v", rep.Counts)
	}

	for _, badID := range []string{"", "0", "other/abacus#10", "not-a-number", "bad/slug/extra#10", "#12"} {
		if _, err := p.ReadTask(ctx, badID); err == nil {
			t.Errorf("ReadTask(%q) expected error", badID)
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fp, err := p.Fingerprint(ctx)
			if err != nil || fp == "" {
				t.Errorf("Fingerprint = (%q, %v)", fp, err)
			}
		}()
	}
	wg.Wait()
}
