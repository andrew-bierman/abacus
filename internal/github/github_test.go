package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestParseRepoSlug(t *testing.T) {
	t.Parallel()
	good := []struct {
		in        string
		wantOwner string
		wantRepo  string
	}{
		{"andrew-bierman/abacus", "andrew-bierman", "abacus"},
		{"https://github.com/andrew-bierman/abacus", "andrew-bierman", "abacus"},
		{"https://github.com/andrew-bierman/abacus.git", "andrew-bierman", "abacus"},
		{"git@github.com:andrew-bierman/abacus.git", "andrew-bierman", "abacus"},
		{"  org_1/repo.2  ", "org_1", "repo.2"},
	}
	for _, tc := range good {
		o, r, err := ParseRepoSlug(tc.in)
		if err != nil {
			t.Fatalf("ParseRepoSlug(%q) unexpected error: %v", tc.in, err)
		}
		if o != tc.wantOwner || r != tc.wantRepo {
			t.Errorf("ParseRepoSlug(%q) = (%q, %q), want (%q, %q)", tc.in, o, r, tc.wantOwner, tc.wantRepo)
		}
	}

	bad := []string{
		"",
		"onlyowner",
		"a/b/c",
		"../secret",
		"owner/..repo",
		"https://gitlab.com/owner/repo",
		"owner/repo?foo=bar",
	}
	for _, in := range bad {
		if _, _, err := ParseRepoSlug(in); err == nil {
			t.Errorf("ParseRepoSlug(%q) succeeded, want error", in)
		}
	}
}

func TestNewConfigValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"missing owner", Config{Repo: "abacus"}, "invalid GitHub owner"},
		{"missing repo and project", Config{Owner: "andrew-bierman"}, "requires either Repo or ProjectNumber"},
		{"project requires token", Config{Owner: "andrew-bierman", ProjectNumber: 5}, "requires a token"},
		{"negative project", Config{Owner: "andrew-bierman", Repo: "abacus", ProjectNumber: -1}, "invalid GitHub project number"},
		{"insecure non-loopback http", Config{Owner: "andrew-bierman", Repo: "abacus", BaseURL: "http://api.example.com"}, "must use https"},
		{"invalid state", Config{Owner: "andrew-bierman", Repo: "abacus", State: "invalid"}, "invalid GitHub issue state"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := New(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("New(%+v) error = %v, want substring %q", tc.cfg, err, tc.want)
			}
		})
	}
}

func TestRestPublicZeroAuthSnapshotAndTasks(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("unexpected Authorization header on zero-auth request: %q", got)
		}
		if r.URL.Path != "/repos/octo/demo/issues" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("state") != "all" {
			t.Errorf("state query = %q, want all", r.URL.Query().Get("state"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"number":     1,
				"title":      "Root blocker \x1b[31mred\x1b[0m",
				"body":       "Line 1\nLine 2\x1b[2J",
				"state":      "open",
				"assignee":   map[string]any{"login": "alice"},
				"labels":     []map[string]any{{"name": "p1"}, {"name": "bug"}},
				"comments":   3,
				"created_at": "2026-12-20T10:00:00Z",
				"updated_at": "2026-12-28T20:00:00Z",
			},
			{
				"number":     2,
				"title":      "Blocked downstream",
				"body":       "Blocked by #1\nDetails here.",
				"state":      "open",
				"labels":     []map[string]any{{"name": "enhancement"}},
				"created_at": "2026-12-21T10:00:00Z",
				"updated_at": "2026-12-28T21:00:00Z",
			},
			{
				"number":     3,
				"title":      "Active work",
				"body":       "",
				"state":      "open",
				"labels":     []map[string]any{{"name": "in progress"}, {"name": "P0"}},
				"type":       map[string]any{"name": "Feature"},
				"created_at": "2026-12-22T10:00:00Z",
				"updated_at": "2026-12-28T22:00:00Z",
			},
			{
				"number":       4,
				"title":        "Done item",
				"body":         "",
				"state":        "closed",
				"state_reason": "completed",
				"created_at":   "2026-12-19T10:00:00Z",
				"updated_at":   "2026-12-27T10:00:00Z",
				"closed_at":    "2026-12-27T10:00:00Z",
			},
			{
				"number":       5,
				"title":        "A pull request that must be skipped",
				"state":        "open",
				"pull_request": map[string]any{"url": "https://api.github.com/repos/octo/demo/pulls/5"},
				"updated_at":   "2026-12-28T22:30:00Z",
			},
		})
	}))
	defer srv.Close()

	p, err := New(Config{
		Owner:   "octo",
		Repo:    "demo",
		BaseURL: srv.URL,
		Now:     func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Issues) != 4 {
		t.Fatalf("len(Issues) = %d, want 4 (PR #5 skipped)", len(snap.Issues))
	}
	if snap.Tracker != "octo/demo" || snap.Root != "github:octo/demo" || !snap.ReadAt.Equal(fixedNow) {
		t.Errorf("snapshot metadata = (%q, %q, %v)", snap.Tracker, snap.Root, snap.ReadAt)
	}

	it1 := snap.Issues[0]
	if it1.ID != "#1" || strings.Contains(it1.Title, "\x1b") || strings.Contains(it1.Description, "\x1b") || !strings.Contains(it1.Description, "\n") {
		t.Errorf("sanitization failed: id=%q title=%q desc=%q", it1.ID, it1.Title, it1.Description)
	}
	if it1.Status != "open" || it1.Priority != 1 || it1.Type != "bug" || it1.Assignee != "alice" || it1.CommentCount != 3 {
		t.Errorf("issue #1 mapped unexpectedly: %+v", it1)
	}

	it2 := snap.Issues[1]
	if len(it2.Deps) != 1 || it2.Deps[0].DependsOn != "#1" || it2.Deps[0].Type != "blocks" {
		t.Errorf("issue #2 deps = %+v, want blocks #1", it2.Deps)
	}

	it3 := snap.Issues[2]
	if it3.Status != "in_progress" || it3.Priority != 0 || it3.Type != "feature" {
		t.Errorf("issue #3 mapped unexpectedly: %+v", it3)
	}

	it4 := snap.Issues[3]
	if it4.Status != "closed" || it4.CloseReason != "completed" || it4.ClosedAt.IsZero() {
		t.Errorf("issue #4 mapped unexpectedly: %+v", it4)
	}

	// Verify Slim() preserves comment/description metadata cleanly.
	slim := snap.Slim()
	if !slim.Slimmed || !slim.Issues[0].HasDescription || slim.Issues[0].CommentCount != 3 {
		t.Errorf("Slim() unexpected: %+v", slim.Issues[0])
	}

	rep, err := p.Tasks(context.Background())
	if err != nil {
		t.Fatalf("Tasks: %v", err)
	}
	wantCounts := core.TaskCounts{Total: 4, Open: 2, InProgress: 1, Closed: 1, Ready: 1}
	if rep.Counts != wantCounts {
		t.Errorf("Counts = %+v, want %+v (issue #2 is blocked by open #1 so Ready=1)", rep.Counts, wantCounts)
	}
	if rep.Source != core.SourceLive {
		t.Errorf("Source = %q, want %q", rep.Source, core.SourceLive)
	}
	if len(rep.Recent) != 4 || rep.Recent[0].ID != "#3" {
		t.Errorf("Recent ordering = %+v, want #3 first", rep.Recent)
	}
	if rep.Recent[0].Labels != nil || rep.Recent[0].DependsOn != nil {
		t.Errorf("Tasks summary Recent must omit Labels/DependsOn per core.Task contract")
	}
}

func TestRestPaginationAndCrossOriginLinkGuard(t *testing.T) {
	t.Parallel()
	var baseURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch page {
		case "", "1":
			w.Header().Set("Link", `<`+baseURL+`/repos/octo/demo/issues?page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"number": 10, "title": "Page 1", "state": "open"}})
		case "2":
			// Malicious or misconfigured cross-origin Link must not be followed.
			w.Header().Set("Link", `<https://evil.example/steal?page=3>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"number": 11, "title": "Page 2", "state": "open"}})
		default:
			t.Errorf("unexpected page %q", page)
			http.Error(w, "unexpected", http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	baseURL = srv.URL

	p, err := New(Config{Owner: "octo", Repo: "demo", Token: "ghp_secret", BaseURL: srv.URL, MaxPages: 5})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Issues) != 2 {
		t.Fatalf("len(Issues) = %d, want 2", len(snap.Issues))
	}
	if len(snap.Warnings) != 1 || !strings.Contains(snap.Warnings[0], "outside GitHub API origin") {
		t.Errorf("Warnings = %v, want cross-origin warning", snap.Warnings)
	}
}

func TestRestPaginationMaxPagesWarning(t *testing.T) {
	t.Parallel()
	var baseURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Link", `<`+baseURL+`/repos/octo/demo/issues?page=2>; rel="next"`)
		_ = json.NewEncoder(w).Encode([]map[string]any{{"number": 1, "title": "One", "state": "open"}})
	}))
	defer srv.Close()
	baseURL = srv.URL

	p, err := New(Config{Owner: "octo", Repo: "demo", BaseURL: srv.URL, MaxPages: 1})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Warnings) != 1 || !strings.Contains(snap.Warnings[0], "truncated after 1 pages") {
		t.Errorf("Warnings = %v, want truncation warning", snap.Warnings)
	}
}

func TestRestAuthAndRateLimitErrorsNeverLeakToken(t *testing.T) {
	t.Parallel()
	const secret = "ghp_super_secret_token_value"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/authfail/issues":
			if r.Header.Get("Authorization") != "Bearer "+secret {
				t.Errorf("expected Bearer token header")
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
		case "/repos/octo/ratelimit/issues":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1798502400")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case "/repos/octo/private/issues":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	defer srv.Close()

	pAuth, _ := New(Config{Owner: "octo", Repo: "authfail", Token: secret, BaseURL: srv.URL})
	if _, err := pAuth.Snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), secret) {
		t.Fatalf("401 error = %v", err)
	}

	pRate, _ := New(Config{Owner: "octo", Repo: "ratelimit", BaseURL: srv.URL})
	if _, err := pRate.Snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "rate limit exceeded") || !strings.Contains(err.Error(), "configure a GitHub token") {
		t.Fatalf("403 rate-limit error = %v", err)
	}

	pPriv, _ := New(Config{Owner: "octo", Repo: "private", BaseURL: srv.URL})
	if _, err := pPriv.Snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "if private, configure a token") {
		t.Fatalf("404 error = %v", err)
	}
}

func TestRestReadTaskAndConditionalFingerprint(t *testing.T) {
	t.Parallel()
	var version atomic.Int32
	version.Store(1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octo/demo/issues/42":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":     42,
				"title":      "Single read",
				"body":       "Depends on #7",
				"state":      "open",
				"labels":     []map[string]any{{"name": "p1"}, {"name": "bug"}},
				"updated_at": "2026-12-28T23:00:00Z",
			})
		case "/repos/octo/demo/issues/99":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number":       99,
				"title":        "PR 99",
				"state":        "open",
				"pull_request": map[string]any{},
			})
		case "/repos/octo/demo/issues":
			v := version.Load()
			etag := `W/"etag-v1"`
			if v == 2 {
				etag = `W/"etag-v2"`
			}
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"number": int(v), "updated_at": "2026-12-28T23:00:00Z"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p, err := New(Config{Owner: "octo", Repo: "demo", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for _, id := range []string{"#42", "42", "octo/demo#42"} {
		task, err := p.ReadTask(context.Background(), id)
		if err != nil {
			t.Fatalf("ReadTask(%q): %v", id, err)
		}
		if task.ID != "#42" || task.Title != "Single read" || len(task.Labels) != 2 || len(task.DependsOn) != 1 || task.DependsOn[0] != "#7" {
			t.Errorf("ReadTask(%q) = %+v", id, task)
		}
	}
	if _, err := p.ReadTask(context.Background(), "#99"); err == nil || !strings.Contains(err.Error(), "pull request") {
		t.Errorf("ReadTask(#99 PR) = %v, want PR rejection", err)
	}
	if _, err := p.ReadTask(context.Background(), "other/repo#42"); err == nil {
		t.Errorf("ReadTask(foreign repo) succeeded, want error")
	}

	fp1, err := p.Fingerprint(context.Background())
	if err != nil || fp1 == "" {
		t.Fatalf("Fingerprint 1 = (%q, %v)", fp1, err)
	}
	fp2, err := p.Fingerprint(context.Background())
	if err != nil || fp2 != fp1 {
		t.Fatalf("Fingerprint 2 (304) = (%q, %v), want %q", fp2, err, fp1)
	}
	version.Store(2)
	fp3, err := p.Fingerprint(context.Background())
	if err != nil || fp3 == fp1 {
		t.Fatalf("Fingerprint 3 (changed) = (%q, %v), want different from %q", fp3, err, fp1)
	}
}

func TestRestFingerprintWrapsErrFingerprintFailed(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	p, _ := New(Config{Owner: "octo", Repo: "demo", BaseURL: srv.URL})
	_, err := p.Fingerprint(context.Background())
	if !errors.Is(err, core.ErrFingerprintFailed) {
		t.Fatalf("Fingerprint error = %v, want errors.Is(_, core.ErrFingerprintFailed)", err)
	}
}

func TestGraphQLProjectsV2UserToOrgFallbackPaginationAndMapping(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok_proj" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req gqlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode gql request: %v", err)
		}
		// Simulate an org-owned project: user query returns NOT_FOUND, organization query succeeds across 2 pages.
		if strings.Contains(req.Query, "user(login:") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data":   map[string]any{"user": nil},
				"errors": []map[string]any{{"type": "NOT_FOUND", "message": "Could not resolve to a User"}},
			})
			return
		}
		cursor, _ := req.Variables["cursor"].(string)
		if cursor == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"organization": map[string]any{
						"projectV2": map[string]any{
							"title": "HQ Roadmap",
							"items": map[string]any{
								"pageInfo": map[string]any{"hasNextPage": true, "endCursor": "c1"},
								"nodes": []map[string]any{
									{
										"id":         "PVTI_1",
										"isArchived": false,
										"updatedAt":  "2026-12-28T22:00:00Z",
										"fieldValues": map[string]any{
											"nodes": []map[string]any{
												{"name": "In Progress", "field": map[string]any{"name": "Status"}},
											},
										},
										"content": map[string]any{
											"__typename": "Issue",
											"number":     402,
											"title":      "Vanilla Abacus",
											"body":       "Blocked by #401",
											"state":      "OPEN",
											"createdAt":  "2026-12-28T20:00:00Z",
											"updatedAt":  "2026-12-28T21:00:00Z",
											"comments":   map[string]any{"totalCount": 2},
											"repository": map[string]any{"nameWithOwner": "acme/abacus"},
											"assignees":  map[string]any{"nodes": []map[string]any{{"login": "andrew"}}},
											"labels":     map[string]any{"nodes": []map[string]any{{"name": "p1"}, {"name": "feature"}}},
										},
									},
									{
										"id":         "PVTI_ARCH",
										"isArchived": true,
										"content": map[string]any{
											"__typename": "Issue",
											"number":     1,
											"title":      "Archived item",
											"state":      "CLOSED",
											"repository": map[string]any{"nameWithOwner": "acme/abacus"},
										},
									},
								},
							},
						},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"organization": map[string]any{
					"projectV2": map[string]any{
						"title": "HQ Roadmap",
						"items": map[string]any{
							"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
							"nodes": []map[string]any{
								{
									"id":         "PVTI_2",
									"isArchived": false,
									"updatedAt":  "2026-12-28T23:00:00Z",
									"fieldValues": map[string]any{
										"nodes": []map[string]any{
											{"name": "Needs Human", "field": map[string]any{"name": "Status"}},
										},
									},
									"content": map[string]any{
										"__typename": "DraftIssue",
										"id":         "DI_7",
										"title":      "Draft milestone",
										"body":       "Plan release",
										"createdAt":  "2026-12-28T19:00:00Z",
										"updatedAt":  "2026-12-28T23:00:00Z",
									},
								},
							},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	p, err := New(Config{
		Owner:         "acme",
		ProjectNumber: 5,
		Token:         "tok_proj",
		BaseURL:       srv.URL,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Issues) != 2 {
		t.Fatalf("len(Issues) = %d, want 2 (archived skipped)", len(snap.Issues))
	}
	if !strings.Contains(snap.Tracker, "HQ Roadmap") || snap.Root != "github:acme/project/5" {
		t.Errorf("tracker/root = (%q, %q)", snap.Tracker, snap.Root)
	}

	it0 := snap.Issues[0]
	if it0.ID != "acme/abacus#402" || it0.Status != "in_progress" || it0.Priority != 1 || it0.Type != "feature" || it0.Assignee != "andrew" || it0.Workspace != "acme/abacus" {
		t.Errorf("project issue 0 = %+v", it0)
	}
	if len(it0.Deps) != 1 || it0.Deps[0].DependsOn != "acme/abacus#401" {
		t.Errorf("project issue 0 deps = %+v", it0.Deps)
	}

	it1 := snap.Issues[1]
	if it1.ID != "draft:DI_7" || it1.Status != "blocked" || it1.Title != "Draft milestone" {
		t.Errorf("project draft 1 = %+v", it1)
	}

	task, err := p.ReadTask(context.Background(), "draft:DI_7")
	if err != nil || task.ID != "draft:DI_7" || task.Status != "blocked" {
		t.Fatalf("ReadTask(draft:DI_7) = (%+v, %v)", task, err)
	}

	fp1, err := p.Fingerprint(context.Background())
	fp2, err2 := p.Fingerprint(context.Background())
	if err != nil || err2 != nil || fp1 == "" || fp1 != fp2 {
		t.Fatalf("project fingerprints = (%q, %v) / (%q, %v)", fp1, err, fp2, err2)
	}
}

func TestRestSnapshotAndReadTaskETagCaching(t *testing.T) {
	t.Parallel()
	var baseURL string
	var version atomic.Int32
	version.Store(1)
	var page1NotModified atomic.Int32
	var page2NotModified atomic.Int32
	var issueNotModified atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := version.Load()
		switch r.URL.Path {
		case "/repos/octo/demo/issues":
			page := r.URL.Query().Get("page")
			if page == "2" {
				etag := `W/"p2-v1"`
				if v == 2 {
					etag = `W/"p2-v2"`
				}
				if r.Header.Get("If-None-Match") == etag {
					page2NotModified.Add(1)
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("ETag", etag)
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"number": 2, "title": "Second v" + strconv.Itoa(int(v)), "state": "open"},
				})
				return
			}
			etag := `W/"p1-v1"`
			if v == 2 {
				etag = `W/"p1-v2"`
			}
			if r.Header.Get("If-None-Match") == etag {
				page1NotModified.Add(1)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			w.Header().Set("Link", `<`+baseURL+`/repos/octo/demo/issues?page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"number": 1, "title": "First v" + strconv.Itoa(int(v)), "state": "open"},
			})
		case "/repos/octo/demo/issues/42":
			etag := `W/"i42-v1"`
			if r.Header.Get("If-None-Match") == etag {
				issueNotModified.Add(1)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 42,
				"title":  "Cached single task",
				"state":  "open",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	baseURL = srv.URL

	p, err := New(Config{Owner: "octo", Repo: "demo", BaseURL: srv.URL, MaxPages: 5})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	snap1, err := p.Snapshot(context.Background())
	if err != nil || len(snap1.Issues) != 2 {
		t.Fatalf("Snapshot 1 = (%d issues, %v)", len(snap1.Issues), err)
	}
	// Second snapshot must hit 304 on BOTH page 1 (reusing cached Link header) and page 2.
	snap2, err := p.Snapshot(context.Background())
	if err != nil || len(snap2.Issues) != 2 {
		t.Fatalf("Snapshot 2 = (%d issues, %v)", len(snap2.Issues), err)
	}
	if page1NotModified.Load() != 1 || page2NotModified.Load() != 1 {
		t.Fatalf("expected 1 304 per page, got p1=%d p2=%d", page1NotModified.Load(), page2NotModified.Load())
	}
	if snap2.Issues[0].Title != "First v1" || snap2.Issues[1].Title != "Second v1" {
		t.Errorf("cached titles = %q, %q", snap2.Issues[0].Title, snap2.Issues[1].Title)
	}

	// Mutating upstream ETag refreshes both pages.
	version.Store(2)
	snap3, err := p.Snapshot(context.Background())
	if err != nil || len(snap3.Issues) != 2 {
		t.Fatalf("Snapshot 3 = (%d issues, %v)", len(snap3.Issues), err)
	}
	if snap3.Issues[0].Title != "First v2" || snap3.Issues[1].Title != "Second v2" {
		t.Errorf("refreshed titles = %q, %q", snap3.Issues[0].Title, snap3.Issues[1].Title)
	}

	// Single-task ReadTask should also reuse cached response on 304.
	t1, err := p.ReadTask(context.Background(), "#42")
	t2, err2 := p.ReadTask(context.Background(), "#42")
	if err != nil || err2 != nil || t1.Title != "Cached single task" || t2.Title != t1.Title {
		t.Fatalf("ReadTask cached = (%+v, %v) / (%+v, %v)", t1, err, t2, err2)
	}
	if issueNotModified.Load() != 1 {
		t.Errorf("expected 1 304 on ReadTask, got %d", issueNotModified.Load())
	}
}

func TestRestPaginationLoopGuardAndDeduplication(t *testing.T) {
	t.Parallel()
	var baseURL string
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		page := r.URL.Query().Get("page")
		switch page {
		case "", "1":
			w.Header().Set("Link", `<`+baseURL+`/repos/octo/demo/issues?page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"number": 10, "title": "Issue 10", "state": "open"},
				{"number": 11, "title": "Issue 11", "state": "open"},
			})
		case "2":
			// Duplicate #11 shifted from page 1, plus a cyclic Link pointing back to page 2.
			w.Header().Set("Link", `<`+baseURL+`/repos/octo/demo/issues?page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"number": 11, "title": "Issue 11 duplicate", "state": "open"},
				{"number": 12, "title": "Issue 12", "state": "open"},
			})
		}
	}))
	defer srv.Close()
	baseURL = srv.URL

	p, err := New(Config{Owner: "octo", Repo: "demo", BaseURL: srv.URL, MaxPages: 5})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	snap, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2 (stopped on repeated URL)", calls.Load())
	}
	if len(snap.Issues) != 3 {
		t.Fatalf("len(Issues) = %d, want 3 deduplicated issues", len(snap.Issues))
	}
	if snap.Issues[1].Title != "Issue 11" {
		t.Errorf("expected first-seen issue #11 to win, got %q", snap.Issues[1].Title)
	}
	if len(snap.Warnings) != 1 || !strings.Contains(snap.Warnings[0], "repeated next page URL") {
		t.Errorf("Warnings = %v, want repeated URL warning", snap.Warnings)
	}
}

func TestParseNextLinkEdgeCases(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		header string
		want   string
	}{
		{
			name:   "standard quoted next and last",
			header: `<https://api.github.com/repos/o/r/issues?page=2>; rel="next", <https://api.github.com/repos/o/r/issues?page=5>; rel="last"`,
			want:   "https://api.github.com/repos/o/r/issues?page=2",
		},
		{
			name:   "comma inside url query",
			header: `<https://api.github.com/repos/o/r/issues?labels=bug,p1&page=2>; rel="next", <https://api.github.com/repos/o/r/issues?labels=bug,p1&page=3>; rel="last"`,
			want:   "https://api.github.com/repos/o/r/issues?labels=bug,p1&page=2",
		},
		{
			name:   "multi rel token and uppercase",
			header: `<https://api.github.com/repos/o/r/issues?page=1>; rel="prev", <https://api.github.com/repos/o/r/issues?page=3>; REL="alternate NEXT"`,
			want:   "https://api.github.com/repos/o/r/issues?page=3",
		},
		{
			name:   "unquoted rel next",
			header: `<https://api.github.com/repos/o/r/issues?page=2>; rel=next`,
			want:   "https://api.github.com/repos/o/r/issues?page=2",
		},
		{
			name:   "no next relation",
			header: `<https://api.github.com/repos/o/r/issues?page=1>; rel="prev", <https://api.github.com/repos/o/r/issues?page=1>; rel="first"`,
			want:   "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := parseNextLink(tc.header); got != tc.want {
				t.Errorf("parseNextLink(%q) = %q, want %q", tc.header, got, tc.want)
			}
		})
	}
}

func TestRestSecondaryRateLimitRetryAfter(t *testing.T) {
	t.Parallel()
	const secret = "ghp_never_leak_me"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "45")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"You have exceeded a secondary rate limit"}`))
	}))
	defer srv.Close()

	p, err := New(Config{Owner: "octo", Repo: "demo", Token: secret, BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = p.Snapshot(context.Background())
	if err == nil {
		t.Fatal("expected rate limit error")
	}
	if !strings.Contains(err.Error(), "rate limit exceeded") || !strings.Contains(err.Error(), "retry after 45s") {
		t.Errorf("error = %v, want rate limit + retry after 45s", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error leaked token: %v", err)
	}
}

func TestGraphQLProjectsV2CursorLoopGuardDedupAndOwnerCache(t *testing.T) {
	t.Parallel()
	var userCalls atomic.Int32
	var orgCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode gql request: %v", err)
		}
		if strings.Contains(req.Query, "user(login:") {
			userCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data":   map[string]any{"user": nil},
				"errors": []map[string]any{{"type": "NOT_FOUND", "message": "Not a user"}},
			})
			return
		}
		orgCalls.Add(1)
		cursor, _ := req.Variables["cursor"].(string)
		if cursor == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"organization": map[string]any{
						"projectV2": map[string]any{
							"title": "Board",
							"items": map[string]any{
								"pageInfo": map[string]any{"hasNextPage": true, "endCursor": "stuck-cursor"},
								"nodes": []map[string]any{
									{
										"id":         "PVTI_1",
										"isArchived": false,
										"updatedAt":  "2026-12-28T22:00:00Z",
										"fieldValues": map[string]any{
											"nodes": []map[string]any{
												{"name": "Todo", "field": map[string]any{"name": "Status"}},
												{"name": "P0", "field": map[string]any{"name": "Priority"}},
											},
										},
										"content": map[string]any{
											"__typename": "Issue",
											"number":     10,
											"title":      "Urgent item",
											"state":      "OPEN",
											"repository": map[string]any{"nameWithOwner": "acme/abacus"},
										},
									},
								},
							},
						},
					},
				},
			})
			return
		}
		// Page 2 returns duplicate #10 AND repeats endCursor "stuck-cursor".
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"organization": map[string]any{
					"projectV2": map[string]any{
						"title": "Board",
						"items": map[string]any{
							"pageInfo": map[string]any{"hasNextPage": true, "endCursor": "stuck-cursor"},
							"nodes": []map[string]any{
								{
									"id":         "PVTI_1",
									"isArchived": false,
									"updatedAt":  "2026-12-28T22:00:00Z",
									"content": map[string]any{
										"__typename": "Issue",
										"number":     10,
										"title":      "Duplicate urgent item",
										"state":      "OPEN",
										"repository": map[string]any{"nameWithOwner": "acme/abacus"},
									},
								},
								{
									"id":         "PVTI_2",
									"isArchived": false,
									"updatedAt":  "2026-12-28T22:05:00Z",
									"fieldValues": map[string]any{
										"nodes": []map[string]any{
											{"name": "High", "field": map[string]any{"name": "Priority"}},
										},
									},
									"content": map[string]any{
										"__typename": "DraftIssue",
										"id":         "DI_2",
										"title":      "High prio draft",
									},
								},
							},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	p, err := New(Config{Owner: "acme", ProjectNumber: 5, Token: "tok", BaseURL: srv.URL, MaxPages: 5})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	snap1, err := p.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot 1: %v", err)
	}
	if len(snap1.Issues) != 2 {
		t.Fatalf("len(Issues) = %d, want 2 deduplicated items", len(snap1.Issues))
	}
	if snap1.Issues[0].Priority != 0 {
		t.Errorf("issue priority from Project Priority field = %d, want 0", snap1.Issues[0].Priority)
	}
	if snap1.Issues[1].Priority != 1 {
		t.Errorf("draft priority from Project Priority field = %d, want 1", snap1.Issues[1].Priority)
	}
	if len(snap1.Warnings) != 1 || !strings.Contains(snap1.Warnings[0], "repeated GraphQL cursor") {
		t.Errorf("Warnings = %v, want repeated cursor warning", snap1.Warnings)
	}

	// Second Snapshot must reuse cached "organization" owner kind (no second "user" query).
	if _, err := p.Snapshot(context.Background()); err != nil {
		t.Fatalf("Snapshot 2: %v", err)
	}
	if userCalls.Load() != 1 {
		t.Errorf("user query calls = %d, want 1 (owner kind cached)", userCalls.Load())
	}
	if orgCalls.Load() != 4 {
		t.Errorf("org query calls = %d, want 4 (2 pages x 2 snapshots)", orgCalls.Load())
	}
}
