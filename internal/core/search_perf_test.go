package core_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// The path a front-end takes when a domain is re-read: derive the documents (SearchDocs) and index
// them. 20,000 tasks, plus as many documents again in each other domain, stay inside a budget that
// leaves the overlay responsive, and re-preparing one domain costs a fraction of all four.
func TestSearchBuildPathAtTwentyThousandDocuments(t *testing.T) {
	snap := core.TaskSnapshot{ReadAt: searchNow}
	for i := 0; i < 20000; i++ {
		snap.Issues = append(snap.Issues, core.TaskIssue{ID: fmt.Sprintf("ac-%05d", i), Title: fmt.Sprintf("Task %d about renewal", i), Description: "some longer description text for the body of the task",
			Status: "open", Priority: i % 5, Labels: []string{"core"}, UpdatedAt: searchNow.Add(-time.Duration(i) * time.Minute), CreatedAt: searchNow.Add(-time.Duration(i) * time.Hour)})
	}
	filler := func(d core.DomainID, k core.SearchKind) []core.SearchDoc {
		out := make([]core.SearchDoc, 5000)
		for i := range out {
			out[i] = core.SearchDoc{Domain: d, Kind: k, ID: fmt.Sprint(i), Ref: fmt.Sprint(i), Title: fmt.Sprint("item ", i, " renewal"), Body: "body text of an item"}
		}
		return out
	}
	start := time.Now()
	tasks := taskview.Build(snap, searchNow).SearchDocs()
	derive := time.Since(start)
	start = time.Now()
	ix := core.NewSearchIndex(core.SearchFeed{Domain: core.DomainTasks, Docs: tasks}, core.SearchFeed{Domain: core.DomainBoard, Docs: filler(core.DomainBoard, core.KindThread)},
		core.SearchFeed{Domain: core.DomainLeases, Docs: filler(core.DomainLeases, core.KindLease)}, core.SearchFeed{Domain: core.DomainQueues, Docs: filler(core.DomainQueues, core.KindRun)})
	all := time.Since(start)
	// Build the replacement documents outside the timed region, and keep the best of several runs: a shared
	// CI runner can stall any single measurement, and the point is the cost of the replace itself.
	boardDocs := filler(core.DomainBoard, core.KindThread)
	one := time.Duration(1 << 62)
	for i := 0; i < 5; i++ {
		start = time.Now()
		ix.Replace(core.SearchFeed{Domain: core.DomainBoard, Docs: boardDocs})
		if d := time.Since(start); d < one {
			one = d
		}
	}
	t.Logf("derive %v, index four domains %v, replace one small domain %v", derive, all, one)
	if derive+all > 1500*time.Millisecond {
		t.Errorf("derive + index took %v", derive+all)
	}
	if one > all/2+5*time.Millisecond { // generous: it is about a seventh
		t.Errorf("replacing one small domain took %v of %v for all four", one, all)
	}
	bestSearch := time.Duration(1 << 62)
	for i := 0; i < 5; i++ {
		s := time.Now()
		if _, err := ix.Search("renewal status:open", core.SearchOptions{Now: searchNow}); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(s); d < bestSearch {
			bestSearch = d
		}
	}
	if bestSearch > 200*time.Millisecond {
		t.Errorf("search took %v (best of 5), budget 200ms", bestSearch)
	}
}

// Indexing ASCII feeds, deriving task SearchDocs, and running compiled queries over thousands of
// documents should not allocate per document on the hot path.
func TestSearchIndexReplaceAndSearchAllocations(t *testing.T) {
	const n = 2000
	snap := core.TaskSnapshot{ReadAt: searchNow, Issues: make([]core.TaskIssue, n)}
	for i := 0; i < n; i++ {
		snap.Issues[i] = core.TaskIssue{
			ID:          fmt.Sprintf("ac-%04d", i),
			Title:       fmt.Sprintf("Task %d about Lease Renewal", i),
			Description: "Body text describing renewal retries and backoff",
			Status:      "open",
			Priority:    i % 5,
			Labels:      []string{"Core", "Backend"},
			UpdatedAt:   searchNow.Add(-time.Duration(i) * time.Minute),
			CreatedAt:   searchNow.Add(-time.Duration(i) * time.Hour),
		}
	}
	v := taskview.Build(snap, searchNow)
	deriveAllocs := testing.AllocsPerRun(5, func() {
		docs := v.SearchDocs()
		if len(docs) != n {
			t.Fatalf("got %d docs", len(docs))
		}
	})
	if deriveAllocs > 20 {
		t.Errorf("View.SearchDocs(%d unassigned ASCII tasks) allocated %.0f times, want <= 20", n, deriveAllocs)
	}

	docs := v.SearchDocs()
	ix := core.NewSearchIndex()
	replaceAllocs := testing.AllocsPerRun(10, func() {
		ix.Replace(core.SearchFeed{Domain: core.DomainTasks, Docs: docs, ReadAt: searchNow})
	})
	if replaceAllocs > 10 {
		t.Errorf("SearchIndex.Replace(%d ASCII docs) allocated %.0f times, want <= 10", n, replaceAllocs)
	}

	// Add a second domain that lacks the label field to verify feed-level kind pruning.
	leases := make([]core.SearchDoc, n)
	for i := range leases {
		leases[i] = core.SearchDoc{
			Domain: core.DomainLeases, Kind: core.KindLease,
			ID: fmt.Sprintf("lease-%04d", i), Ref: fmt.Sprintf("lease-%04d", i),
			Title: fmt.Sprintf("Lease %d renewal", i), Status: "held", Who: "ada",
		}
	}
	ix.Replace(core.SearchFeed{Domain: core.DomainLeases, Docs: leases, ReadAt: searchNow})

	searchAllocs := testing.AllocsPerRun(10, func() {
		rep, err := ix.Search("renewal status:open label:core is:ready", core.SearchOptions{Now: searchNow, Limit: 20})
		if err != nil || rep.Total != n {
			t.Fatalf("err=%v total=%d", err, rep.Total)
		}
	})
	// Only query compilation + top-20 SearchResult assembly should allocate, never per-doc.
	if searchAllocs > 350 {
		t.Errorf("SearchIndex.Search(%d docs, limit 20) allocated %.0f times, want <= 350", 2*n, searchAllocs)
	}
}

// Bounded top-K ranking, mixed-case ASCII folding, non-ASCII Unicode folding, and feed-level
// pruning must match full-limit ranking exactly across every small limit.
func TestSearchBoundedRankingMatchesFullRanking(t *testing.T) {
	docs := []core.SearchDoc{
		{Domain: core.DomainTasks, Kind: core.KindTask, ID: "ac-01", Ref: "ac-01", Title: "Renewal Heartbeat", Body: "body", Status: "open", Labels: []string{"Core"}, Updated: searchNow.Add(-10 * time.Minute)},
		{Domain: core.DomainTasks, Kind: core.KindTask, ID: "renewal", Ref: "renewal", Title: "Exact ID Match", Body: "body", Status: "open", Labels: []string{"Core"}, Updated: searchNow.Add(-50 * time.Minute)},
		{Domain: core.DomainTasks, Kind: core.KindTask, ID: "renewal-2", Ref: "renewal-2", Title: "Prefix ID Match", Body: "body", Status: "open", Labels: []string{"Core"}, Updated: searchNow.Add(-40 * time.Minute)},
		{Domain: core.DomainTasks, Kind: core.KindTask, ID: "ac-02", Ref: "ac-02", Title: "Subrenewal substring", Body: "body", Status: "open", Labels: []string{"Core"}, Updated: searchNow.Add(-5 * time.Minute)},
		{Domain: core.DomainTasks, Kind: core.KindTask, ID: "ac-03", Ref: "ac-03", Title: "CaféRenewal non-word boundary", Body: "body", Status: "open", Labels: []string{"Core"}, Updated: searchNow.Add(-2 * time.Minute)},
		{Domain: core.DomainTasks, Kind: core.KindTask, ID: "ac-04", Ref: "ac-04", Title: "Ⱥ RENEWAL whole word", Body: "body", Status: "open", Labels: []string{"Core"}, Updated: searchNow.Add(-1 * time.Minute)},
		{Domain: core.DomainTasks, Kind: core.KindTask, ID: "ac-05", Ref: "ac-05", Title: "Unrelated title", Body: "body", Status: "open", Labels: []string{"Renewal"}, Updated: searchNow},
		{Domain: core.DomainTasks, Kind: core.KindTask, ID: "ac-06", Ref: "ac-06", Title: "Other title", Body: "Mentions RENEWAL in body", Status: "open", Labels: []string{"Core"}, Updated: searchNow},
	}
	ix := core.NewSearchIndex(
		core.SearchFeed{Domain: core.DomainTasks, Docs: docs, ReadAt: searchNow},
		core.SearchFeed{Domain: core.DomainBoard, Docs: []core.SearchDoc{
			{Domain: core.DomainBoard, Kind: core.KindThread, ID: "t:1", Ref: "1", Title: "Board renewal thread", Channel: "ops", Updated: searchNow},
		}, ReadAt: searchNow},
	)

	for _, q := range []string{"renewal", "renewal status:open", "renewal in:tasks", "renewal -in:board", "status:open"} {
		full, err := ix.Search(q, core.SearchOptions{Now: searchNow, Limit: core.MaxSearchLimit})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		for _, limit := range []int{1, 2, 3, 5} {
			got, err := ix.Search(q, core.SearchOptions{Now: searchNow, Limit: limit})
			if err != nil {
				t.Fatalf("%q limit=%d: %v", q, limit, err)
			}
			if got.Total != full.Total || len(got.Groups) != len(full.Groups) {
				t.Fatalf("%q limit=%d: total/groups %d/%d != %d/%d", q, limit, got.Total, len(got.Groups), full.Total, len(full.Groups))
			}
			for gi := range full.Groups {
				fg, gg := full.Groups[gi], got.Groups[gi]
				wantN := min(len(fg.Results), limit)
				if len(gg.Results) != wantN || gg.Total != fg.Total || gg.Truncated != fg.Total-wantN {
					t.Fatalf("%q limit=%d group %s: got %d/%d/%d want %d/%d/%d", q, limit, gg.Domain, len(gg.Results), gg.Total, gg.Truncated, wantN, fg.Total, fg.Total-wantN)
				}
				var gotIDs, wantIDs []string
				for i := 0; i < wantN; i++ {
					gotIDs = append(gotIDs, gg.Results[i].ID)
					wantIDs = append(wantIDs, fg.Results[i].ID)
					if gg.Results[i].Rank != fg.Results[i].Rank {
						t.Errorf("%q limit=%d result[%d] %s rank=%d want %d", q, limit, i, gg.Results[i].ID, gg.Results[i].Rank, fg.Results[i].Rank)
					}
				}
				if !slices.Equal(gotIDs, wantIDs) {
					t.Errorf("%q limit=%d group %s IDs=%v want %v", q, limit, gg.Domain, gotIDs, wantIDs)
				}
			}
		}
	}
}

func BenchmarkSearchBuildAndQuery20k(b *testing.B) {
	snap := core.TaskSnapshot{ReadAt: searchNow, Issues: make([]core.TaskIssue, 20000)}
	for i := range snap.Issues {
		snap.Issues[i] = core.TaskIssue{
			ID:          fmt.Sprintf("ac-%05d", i),
			Title:       fmt.Sprintf("Task %d about Lease Renewal", i),
			Description: "some longer description text for the body of the task",
			Status:      "open",
			Priority:    i % 5,
			Labels:      []string{"core"},
			UpdatedAt:   searchNow.Add(-time.Duration(i) * time.Minute),
			CreatedAt:   searchNow.Add(-time.Duration(i) * time.Hour),
		}
	}
	v := taskview.Build(snap, searchNow)
	docs := v.SearchDocs()
	ix := core.NewSearchIndex(core.SearchFeed{Domain: core.DomainTasks, Docs: docs, ReadAt: searchNow})

	b.Run("derive", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = v.SearchDocs()
		}
	})
	b.Run("replace", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ix.Replace(core.SearchFeed{Domain: core.DomainTasks, Docs: docs, ReadAt: searchNow})
		}
	})
	b.Run("search-renewal-open", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			rep, err := ix.Search("renewal status:open", core.SearchOptions{Now: searchNow})
			if err != nil || rep.Total != 20000 {
				b.Fatalf("err=%v total=%d", err, rep.Total)
			}
		}
	})
	b.Run("search-miss-predicate", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			rep, err := ix.Search("who:ada heartbeat", core.SearchOptions{Now: searchNow})
			if err != nil || rep.Total != 0 {
				b.Fatalf("err=%v total=%d", err, rep.Total)
			}
		}
	})
}
