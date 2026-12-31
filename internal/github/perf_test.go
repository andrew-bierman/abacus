package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func BenchmarkMapRestIssue(b *testing.B) {
	in := restIssue{
		Number: 42, Title: "Fix thing", Body: "Blocked by #7 and depends on owner/repo#9",
		State: "open", Labels: []restLabel{{Name: "p1"}, {Name: "bug"}, {Name: "p1"}},
		Assignee: &restUser{Login: "ada"}, CreatedAt: "2026-12-28T20:00:00Z", UpdatedAt: "2026-12-28T20:00:00Z",
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = mapRestIssue(in, "")
	}
}

func BenchmarkMapProjectItem(b *testing.B) {
	p := &Provider{owner: "acme", repo: "widgets"}
	item := gqlProjectItem{UpdatedAt: "2026-12-28T20:00:00Z", Content: &gqlItemContent{
		TypeName: "Issue", Number: 42, Title: "Fix thing", Body: "Blocked by #7",
		State: "open", CreatedAt: "2026-12-28T20:00:00Z", UpdatedAt: "2026-12-28T20:00:00Z",
	}}
	item.Content.Repository.NameWithOwner = "acme/widgets"
	item.Content.Labels.Nodes = []restLabel{{Name: "p1"}, {Name: "bug"}}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = p.mapProjectItem(item)
	}
}

func BenchmarkSummarizeSnapshot(b *testing.B) {
	snap := core.TaskSnapshot{Issues: make([]core.TaskIssue, 0, 100)}
	for i := range 100 {
		snap.Issues = append(snap.Issues, core.TaskIssue{
			ID: "#" + strconv.Itoa(i), Status: "open", UpdatedAt: time.Unix(int64(i), 0).UTC(),
		})
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = summarizeSnapshot(snap)
	}
}

func TestSummarizeSnapshotCapsRecentAndOrdersByUpdatedAt(t *testing.T) {
	t.Parallel()
	issues := make([]core.TaskIssue, 0, 25)
	for i := range 25 {
		issues = append(issues, core.TaskIssue{
			ID: "#" + strconv.Itoa(i), Status: "open",
			UpdatedAt: time.Unix(int64(i), 0).UTC(),
		})
	}
	rep := summarizeSnapshot(core.TaskSnapshot{Issues: issues})
	if len(rep.Recent) != recentTasksSummaryCap {
		t.Fatalf("Recent len = %d, want %d", len(rep.Recent), recentTasksSummaryCap)
	}
	if rep.Recent[0].ID != "#24" || rep.Recent[len(rep.Recent)-1].ID != "#5" {
		t.Fatalf("Recent order = %s..%s, want #24..#5", rep.Recent[0].ID, rep.Recent[len(rep.Recent)-1].ID)
	}
	if rep.Counts.Total != 25 || rep.Counts.Open != 25 || rep.Counts.Ready != 25 {
		t.Fatalf("Counts = %+v, want Total/Open/Ready 25", rep.Counts)
	}
}

func TestSnapshotCoalescesConcurrentRequests(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		w.Header().Set("ETag", `"v1"`)
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"number":     1,
				"title":      "Coalesced issue",
				"body":       "Blocked by #2",
				"state":      "open",
				"labels":     []map[string]any{{"name": "p1"}},
				"updated_at": "2026-12-28T20:00:00Z",
			},
		})
	}))
	defer srv.Close()

	p, err := New(Config{Owner: "octo", Repo: "demo", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	const callers = 6
	var wg sync.WaitGroup
	snaps := make([]core.TaskSnapshot, callers)
	errs := make([]error, callers)

	wg.Add(1)
	go func() {
		defer wg.Done()
		snaps[0], errs[0] = p.Snapshot(context.Background())
	}()
	<-started

	for i := 1; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			snaps[idx], errs[idx] = p.Snapshot(context.Background())
		}(i)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("concurrent Snapshot requests hit server %d times, want 1", got)
	}
	// Mutate caller 0's slices to ensure defensive cloning isolates concurrent callers.
	snaps[0].Issues[0].Title = "mutated"
	snaps[0].Issues[0].Labels[0] = "mutated"
	snaps[0].Issues[0].Deps[0].DependsOn = "#999"

	for i := 1; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d err = %v", i, errs[i])
		}
		if len(snaps[i].Issues) != 1 || snaps[i].Issues[0].Title != "Coalesced issue" || snaps[i].Issues[0].Labels[0] != "p1" || snaps[i].Issues[0].Deps[0].DependsOn != "#2" {
			t.Fatalf("caller %d snapshot corrupted: %+v", i, snaps[i].Issues)
		}
	}
}

func TestRestETag304ReusesDecodedIssuesDefensively(t *testing.T) {
	t.Parallel()
	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		if r.Header.Get("If-None-Match") == `"issues-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"issues-v1"`)
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"number":     7,
				"title":      "Cached issue",
				"body":       "Depends on #3",
				"state":      "open",
				"labels":     []map[string]any{{"name": "bug"}},
				"updated_at": "2026-12-28T20:00:00Z",
			},
		})
	}))
	defer srv.Close()

	p, err := New(Config{Owner: "octo", Repo: "demo", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	s1, err := p.Snapshot(context.Background())
	if err != nil || len(s1.Issues) != 1 {
		t.Fatalf("Snapshot 1 = (%+v, %v)", s1, err)
	}
	s1.Issues[0].Title = "corrupted"
	s1.Issues[0].Labels[0] = "corrupted"
	s1.Issues[0].Deps[0].DependsOn = "#999"

	s2, err := p.Snapshot(context.Background())
	if err != nil || len(s2.Issues) != 1 {
		t.Fatalf("Snapshot 2 (304) = (%+v, %v)", s2, err)
	}
	if s2.Issues[0].Title != "Cached issue" || s2.Issues[0].Labels[0] != "bug" || s2.Issues[0].Deps[0].DependsOn != "#3" {
		t.Fatalf("304 cached issue mutated: %+v", s2.Issues[0])
	}
	hits, misses, entries := p.cacheStats()
	if hits != 1 || misses != 1 || entries != 1 || reqCount.Load() != 2 {
		t.Fatalf("stats = (hits=%d misses=%d entries=%d reqs=%d), want (1, 1, 1, 2)", hits, misses, entries, reqCount.Load())
	}
}

func TestProjectCachesResolvedOrganizationOwnerKind(t *testing.T) {
	t.Parallel()
	var userCalls, orgCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode gql: %v", err)
		}
		if strings.Contains(req.Query, "user(login:") {
			userCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data":   map[string]any{"user": nil},
				"errors": []map[string]any{{"type": "NOT_FOUND", "message": "Could not resolve to a User"}},
			})
			return
		}
		orgCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"organization": map[string]any{
					"projectV2": map[string]any{
						"title": "Org Roadmap",
						"items": map[string]any{
							"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
							"nodes": []map[string]any{
								{
									"id":        "PVTI_1",
									"updatedAt": "2026-12-28T20:00:00Z",
									"content": map[string]any{
										"__typename": "Issue",
										"number":     12,
										"title":      "Org item",
										"state":      "OPEN",
										"updatedAt":  "2026-12-28T20:00:00Z",
										"repository": map[string]any{"nameWithOwner": "acme/abacus"},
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

	p, err := New(Config{Owner: "acme", ProjectNumber: 5, Token: "tok", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// First Snapshot resolves user -> NOT_FOUND -> organization (1 user call + 1 org call).
	if snap, err := p.Snapshot(context.Background()); err != nil || len(snap.Issues) != 1 {
		t.Fatalf("Snapshot 1 = (%+v, %v)", snap, err)
	}
	// Subsequent Snapshot and Fingerprint must reuse cached "organization" with zero extra "user" probes.
	if snap, err := p.Snapshot(context.Background()); err != nil || len(snap.Issues) != 1 {
		t.Fatalf("Snapshot 2 = (%+v, %v)", snap, err)
	}
	if fp, err := p.Fingerprint(context.Background()); err != nil || fp == "" {
		t.Fatalf("Fingerprint = (%q, %v)", fp, err)
	}

	if got := userCalls.Load(); got != 1 {
		t.Fatalf("user fallback probe ran %d times across 3 polls, want 1", got)
	}
	if got := orgCalls.Load(); got != 3 {
		t.Fatalf("organization queries = %d, want 3", got)
	}
}
