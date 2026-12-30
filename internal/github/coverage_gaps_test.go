package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateBaseURLEdgeCases(t *testing.T) {
	t.Parallel()
	ok := []struct {
		raw, allow, scheme, host string
	}{
		{"", "", "https", "api.github.com"},
		{" https://ghe.example.com/ ", "", "https", "ghe.example.com"},
		{"http://localhost:8080", "", "http", "localhost:8080"},
		{"http://127.0.0.1:9/", "", "http", "127.0.0.1:9"},
		{"http://[::1]:9", "", "http", "[::1]:9"},
		{"http://api.example.com", "yes", "http", "api.example.com"},
	}
	for _, tc := range ok {
		u, err := validateBaseURL(tc.raw, tc.allow != "")
		if err != nil || u.Scheme != tc.scheme || u.Host != tc.host {
			t.Errorf("validateBaseURL(%q, %v) = (%v, %v), want %s://%s", tc.raw, tc.allow != "", u, err, tc.scheme, tc.host)
		}
	}
	bad := []struct {
		raw, allow, want string
	}{
		{"http://api.example.com", "", "must use https"},
		{"ftp://api.example.com", "", "unsupported GitHub base URL scheme"},
		{"https://", "", "missing host"},
		{"not a url", "", "missing host"},
		{"://bad", "", "invalid GitHub base URL"},
	}
	for _, tc := range bad {
		if _, err := validateBaseURL(tc.raw, tc.allow != ""); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("validateBaseURL(%q) error = %v, want substring %q", tc.raw, err, tc.want)
		}
	}
}

func TestParseIssueIDBranches(t *testing.T) {
	t.Parallel()
	p, err := New(Config{Owner: "Octo", Repo: "Demo"})
	if err != nil {
		t.Fatal(err)
	}
	valid := map[string]int{
		"42": 42, "#42": 42, "Octo/Demo#42": 42, "octo/demo#7": 7,
		"https://github.com/Octo/Demo#9": 9,
	}
	for id, wantNum := range valid {
		owner, repo, num, err := p.parseIssueID(id)
		if err != nil || owner != "Octo" || repo != "Demo" || num != wantNum {
			t.Errorf("parseIssueID(%q) = (%q, %q, %d, %v)", id, owner, repo, num, err)
		}
	}
	for _, id := range []string{"", "abc", "0", "#0", "#abc", "Octo/Demo#", "other/repo#1", "bad#1", "not/a/repo#5"} {
		if _, _, _, err := p.parseIssueID(id); err == nil {
			t.Errorf("parseIssueID(%q) succeeded, want error", id)
		}
	}
}

func TestHTTPErrorBranches(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	anon, _ := New(Config{Owner: "Octo", Repo: "Demo", Now: func() time.Time { return fixedNow }})
	authed, _ := New(Config{Owner: "Octo", Repo: "Demo", Token: "tok", Now: func() time.Time { return fixedNow }})

	cases := []struct {
		name    string
		p       *Provider
		status  int
		headers map[string]string
		body    string
		want    []string
		notWant []string
	}{
		{"401 with message", anon, 401, nil, `{"message":"bad token"}`, []string{"authentication failed (HTTP 401): bad token"}, nil},
		{"401 without message", anon, 401, nil, `{}`, []string{"check token"}, nil},
		{"403 primary rate limit", anon, 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1798503000"}, `{}`, []string{"rate limit exceeded", "resets at ", "configure a GitHub token"}, nil},
		{"403 primary with token", authed, 403, map[string]string{"X-RateLimit-Remaining": "0"}, `{}`, []string{"rate limit exceeded"}, []string{"configure a GitHub token"}},
		{"403 secondary negative retry", anon, 403, map[string]string{"Retry-After": "-5"}, `{"message":"secondary rate limit"}`, []string{"secondary rate limit exceeded", "retry after 0s"}, nil},
		{"403 secondary text retry", anon, 403, map[string]string{"Retry-After": "soon"}, `{"message":"secondary rate limit"}`, []string{"retry after soon"}, nil},
		{"403 secondary past date retry", anon, 403, map[string]string{"Retry-After": "Mon, 29 Dec 2026 11:00:00 GMT"}, `{"message":"secondary rate limit"}`, []string{"retry after 2026-12-29T11:00:00Z"}, nil},
		{"403 access denied message", anon, 403, nil, `{"message":"forbidden repo"}`, []string{"access denied (HTTP 403): forbidden repo"}, nil},
		{"403 access denied bare", anon, 403, nil, `{}`, []string{"access denied (HTTP 403)"}, nil},
		{"404 anonymous", anon, 404, nil, `{}`, []string{"if private, configure a token"}, nil},
		{"404 authenticated", authed, 404, nil, `{}`, []string{"not found (HTTP 404)"}, []string{"configure a token"}},
		{"500 message", anon, 500, nil, `{"message":"boom"}`, []string{"API error (HTTP 500): boom"}, nil},
		{"500 bare", anon, 500, nil, `{}`, []string{"API error (HTTP 500)"}, nil},
	}
	for _, tc := range cases {
		hdr := make(http.Header)
		for k, v := range tc.headers {
			hdr.Set(k, v)
		}
		err := tc.p.httpError(tc.status, hdr, []byte(tc.body))
		if err == nil {
			t.Errorf("%s: expected error", tc.name)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q missing %q", tc.name, err, w)
			}
		}
		for _, nw := range tc.notWant {
			if strings.Contains(err.Error(), nw) {
				t.Errorf("%s: %q unexpectedly contains %q", tc.name, err, nw)
			}
		}
	}
}

func TestReadProjectTaskNotFound(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"user": map[string]any{
					"projectV2": map[string]any{
						"title": "Empty board",
						"items": map[string]any{
							"pageInfo": map[string]any{"hasNextPage": false},
							"nodes":    []any{},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	p, err := New(Config{Owner: "acme", ProjectNumber: 5, Token: "tok", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ReadTask(context.Background(), "acme/abacus#404"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("ReadTask missing project item error = %v, want not found", err)
	}
}

func TestReadProjectTaskSnapshotError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"backend exploded"}`, http.StatusInternalServerError)
	}))
	defer srv.Close()

	p, err := New(Config{Owner: "acme", ProjectNumber: 5, Token: "tok", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ReadTask(context.Background(), "acme/abacus#1"); err == nil || !strings.Contains(err.Error(), "backend exploded") {
		t.Fatalf("ReadTask snapshot error = %v, want backend failure", err)
	}
}
