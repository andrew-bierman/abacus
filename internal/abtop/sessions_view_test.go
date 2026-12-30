package abtop

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/andrew-bierman/abacus/internal/rex"
)

func TestRenderSessionsTextNilWriterDoesNotPanic(t *testing.T) {
	RenderSessionsText(nil, DemoSessionsReport())
	RenderSessionsText(nil, SessionsReport{Available: false, Note: "missing"})
}

func TestRenderSessionsTextUnavailableExactFormat(t *testing.T) {
	var b bytes.Buffer
	RenderSessionsText(&b, SessionsReport{Available: false, Note: "rex binary not found"})
	want := "Sessions  unavailable  (rex-status triage)\n  rex binary not found\n"
	if b.String() != want {
		t.Fatalf("got:\n%q\nwant:\n%q", b.String(), want)
	}

	b.Reset()
	RenderSessionsText(&b, SessionsReport{Available: false})
	wantEmpty := "Sessions  unavailable  (rex-status triage)\n  \n"
	if b.String() != wantEmpty {
		t.Fatalf("empty note got:\n%q\nwant:\n%q", b.String(), wantEmpty)
	}
}

func TestRenderSessionsTextAllEmptyBuckets(t *testing.T) {
	rep := NewSessionsReport(rex.TriageResult{
		State:    rex.TriageAvailable,
		Snapshot: &rex.TriageSnapshot{},
	})
	var b bytes.Buffer
	RenderSessionsText(&b, rep)
	want := strings.Join([]string{
		"Sessions  connected  (rex-status triage)",
		"  0 needs you, 0 working, 0 quiet",
		"",
		"NEEDS YOU (0)",
		"  -",
		"",
		"WORKING (0)",
		"  -",
		"",
		"QUIET (0)",
		"  -",
		"",
	}, "\n")
	if b.String() != want {
		t.Fatalf("empty buckets output mismatch:\ngot:\n%q\nwant:\n%q", b.String(), want)
	}
}

func TestRenderSessionsTextAwayNoteVariants(t *testing.T) {
	cases := []struct {
		name      string
		note      *rex.TriageAwayNote
		wantLine  string
		wantShown bool
	}{
		{
			name:      "with away_for",
			note:      &rex.TriageAwayNote{AwayFor: "42m", Text: "2 finished"},
			wantLine:  "  While away (42m): 2 finished\n",
			wantShown: true,
		},
		{
			name:      "without away_for",
			note:      &rex.TriageAwayNote{Text: "1 needs you"},
			wantLine:  "  While away: 1 needs you\n",
			wantShown: true,
		},
		{
			name:      "empty text omitted",
			note:      &rex.TriageAwayNote{AwayFor: "10m", Text: ""},
			wantLine:  "While away",
			wantShown: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			RenderSessionsText(&b, SessionsReport{Available: true, AwayNote: tc.note})
			got := b.String()
			if tc.wantShown && !strings.Contains(got, tc.wantLine) {
				t.Errorf("missing %q in:\n%s", tc.wantLine, got)
			}
			if !tc.wantShown && strings.Contains(got, tc.wantLine) {
				t.Errorf("unexpected %q in:\n%s", tc.wantLine, got)
			}
		})
	}
}

func TestRenderSessionsTextDeltaVariants(t *testing.T) {
	t.Run("default since label when omitted", func(t *testing.T) {
		rep := SessionsReport{
			Available: true,
			Delta: &rex.TriageAwayDelta{
				Finished: []rex.TriageDeltaPane{{SessionID: "s1", BlockID: "b1", Harness: "codex"}},
			},
		}
		var b bytes.Buffer
		RenderSessionsText(&b, rep)
		out := b.String()
		if !strings.Contains(out, "  Away delta since the last view:\n") {
			t.Errorf("missing default since line:\n%s", out)
		}
		if !strings.Contains(out, "    finished  codex  s1 b1\n") {
			t.Errorf("missing finished delta line:\n%s", out)
		}
		if strings.Contains(out, "    needs you") {
			t.Errorf("unexpected needs you delta line:\n%s", out)
		}
	})

	t.Run("empty delta omitted", func(t *testing.T) {
		rep := SessionsReport{
			Available: true,
			Delta:     &rex.TriageAwayDelta{Since: "2026-12-29T00:00:00Z"},
		}
		var b bytes.Buffer
		RenderSessionsText(&b, rep)
		if strings.Contains(b.String(), "Away delta") {
			t.Errorf("empty delta should not be printed:\n%s", b.String())
		}
	})
}

func TestRenderSessionsTextHealthMatrix(t *testing.T) {
	cases := []struct {
		name     string
		health   *rex.TriageHealth
		want     []string
		wantNone bool
	}{
		{
			name:   "board starved without repo list",
			health: &rex.TriageHealth{BoardStarved: true},
			want:   []string{"  Health: board starved\n"},
		},
		{
			name:   "board starved with multiple repos",
			health: &rex.TriageHealth{StarvedRepos: []string{"org/a", "org/b"}},
			want:   []string{"  Health: board starved (org/a, org/b)\n"},
		},
		{
			name:   "plugins unhealthy without list",
			health: &rex.TriageHealth{PluginsUnhealthy: true},
			want:   []string{"  Health: plugins unhealthy\n"},
		},
		{
			name:   "plugins unhealthy with list",
			health: &rex.TriageHealth{FailingPlugins: []string{"rex-omni", "rex-status"}},
			want:   []string{"  Health: plugins unhealthy (rex-omni, rex-status)\n"},
		},
		{
			name:     "healthy emits no health line",
			health:   &rex.TriageHealth{},
			wantNone: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			RenderSessionsText(&b, SessionsReport{Available: true, Health: tc.health})
			out := b.String()
			if tc.wantNone {
				if strings.Contains(out, "Health:") {
					t.Errorf("unexpected Health line:\n%s", out)
				}
				return
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in:\n%s", w, out)
				}
			}
		})
	}
}

func TestRenderSessionsTextSessionAndBlockLabels(t *testing.T) {
	rep := SessionsReport{
		Available: true,
		Quiet: []rex.TriagePane{
			{
				SessionID:    "sess-raw",
				SessionLabel: "Workspace A",
				BlockID:      "blk-1",
				BlockLabel:   "Tests",
				Harness:      "codex",
			},
			{
				SessionID: "sess-only",
				Harness:   "bash",
			},
		},
	}
	var b bytes.Buffer
	RenderSessionsText(&b, rep)
	out := b.String()
	if !strings.Contains(out, "    Workspace A / Tests [blk-1]\n") {
		t.Errorf("missing labeled session line:\n%s", out)
	}
	if !strings.Contains(out, "    sess-only\n") {
		t.Errorf("missing session-only fallback line:\n%s", out)
	}
	// Neither pane has detail fields, so no blank 4-space detail line may be emitted.
	if strings.Contains(out, "    \n") {
		t.Errorf("blank detail line emitted:\n%q", out)
	}
}

func TestPaneHeadlineAndRepoTagEdgeCases(t *testing.T) {
	tagCases := []struct {
		repo, branch, want string
	}{
		{"abacus", "main", "abacus"},
		{"abacus", "master", "abacus"},
		{"abacus", "develop", "abacus"},
		{"abacus", "feat/perf", "abacus@feat/perf"},
		{"abacus", "", "abacus"},
		{"", "main", "main"},
		{"", "feat/only", "feat/only"},
		{"", "", ""},
	}
	for _, tc := range tagCases {
		if got := repoTag(tc.repo, tc.branch); got != tc.want {
			t.Errorf("repoTag(%q, %q) = %q, want %q", tc.repo, tc.branch, got, tc.want)
		}
	}

	headlineCases := []struct {
		name string
		pane rex.TriagePane
		want string
	}{
		{
			name: "missing harness falls back to unknown",
			pane: rex.TriagePane{Title: "idle shell"},
			want: "unknown  idle shell",
		},
		{
			name: "repo with default branch and worktree",
			pane: rex.TriagePane{Harness: "codex", Title: "fix tests", Repo: "abacus", Branch: "main", IsWorktree: true},
			want: "codex  fix tests  abacus (worktree)",
		},
		{
			name: "worktree without repo or branch",
			pane: rex.TriagePane{Harness: "claude-code", IsWorktree: true},
			want: "claude-code   (worktree)",
		},
		{
			name: "branch only with feature branch",
			pane: rex.TriagePane{Harness: "opencode", Branch: "feat/cache"},
			want: "opencode  feat/cache",
		},
	}
	for _, tc := range headlineCases {
		if got := paneHeadline(tc.pane); got != tc.want {
			t.Errorf("%s: paneHeadline() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDeltaLineEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		pane rex.TriageDeltaPane
		want string
	}{
		{
			name: "all fields",
			pane: rex.TriageDeltaPane{Harness: "claude-code", Repo: "abacus", Branch: "feat/x", SessionID: "s1", BlockID: "b2", Reason: "question"},
			want: "claude-code  abacus@feat/x  s1 b2  (question)",
		},
		{
			name: "default branch omitted",
			pane: rex.TriageDeltaPane{Harness: "codex", Repo: "abacus", Branch: "main", SessionID: "s1"},
			want: "codex  abacus  s1",
		},
		{
			name: "block only without session",
			pane: rex.TriageDeltaPane{BlockID: "b9", Reason: "exited"},
			want: " b9  (exited)",
		},
		{
			name: "empty delta pane",
			pane: rex.TriageDeltaPane{},
			want: "",
		},
	}
	for _, tc := range cases {
		if got := deltaLine(tc.pane); got != tc.want {
			t.Errorf("%s: deltaLine() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPaneDetailPriorityOrder(t *testing.T) {
	cases := []struct {
		name string
		pane rex.TriagePane
		want string
	}{
		{
			name: "reset_at with reason wins over choice and background",
			pane: rex.TriagePane{
				ResetAt:         "14:00Z",
				Reason:          "rate_limit",
				Choice:          &rex.TriageChoice{Question: "ignored"},
				Bucket:          string(rex.BucketWorking),
				BackgroundTasks: []string{"go test"},
			},
			want: "rate_limit (resets 14:00Z)",
		},
		{
			name: "reset_at without reason",
			pane: rex.TriagePane{ResetAt: "14:00Z"},
			want: "resets 14:00Z",
		},
		{
			name: "choice with question and options using label and what fallback",
			pane: rex.TriagePane{
				Choice: &rex.TriageChoice{
					Question: "Continue?",
					Options: []rex.TriageChoiceOption{
						{N: 1, Label: "Yes", What: "proceed"},
						{N: 2, What: "abort safely"},
					},
				},
				Ask: "fallback ask",
			},
			want: "Continue? [1:Yes, 2:abort safely]",
		},
		{
			name: "choice with question only",
			pane: rex.TriagePane{Choice: &rex.TriageChoice{Question: "Pick one?"}},
			want: "Pick one?",
		},
		{
			name: "choice with options only",
			pane: rex.TriagePane{Choice: &rex.TriageChoice{Options: []rex.TriageChoiceOption{{N: 1, Label: "Retry"}}}},
			want: "[1:Retry]",
		},
		{
			name: "empty choice struct falls through to ask",
			pane: rex.TriagePane{Choice: &rex.TriageChoice{}, Ask: "Need confirmation"},
			want: "Need confirmation",
		},
		{
			name: "background tasks shown only in working bucket",
			pane: rex.TriagePane{
				Bucket:          string(rex.BucketWorking),
				BackgroundTasks: []string{"go test ./...", "golangci-lint run"},
				Ask:             "ignored ask",
			},
			want: "background: go test ./..., golangci-lint run",
		},
		{
			name: "background tasks ignored in quiet bucket",
			pane: rex.TriagePane{
				Bucket:          string(rex.BucketQuiet),
				BackgroundTasks: []string{"stale task"},
				Reason:          "idle",
			},
			want: "idle",
		},
		{
			name: "ask beats reason and state",
			pane: rex.TriagePane{Ask: "Approve plan?", Reason: "question", State: "blocked"},
			want: "Approve plan?",
		},
		{
			name: "reason beats state",
			pane: rex.TriagePane{Reason: "waiting", State: "idle"},
			want: "waiting",
		},
		{
			name: "state fallback",
			pane: rex.TriagePane{State: "idle"},
			want: "idle",
		},
		{
			name: "completely empty",
			pane: rex.TriagePane{},
			want: "",
		},
	}
	for _, tc := range cases {
		if got := paneDetail(tc.pane); got != tc.want {
			t.Errorf("%s: paneDetail() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

type writeCounter struct {
	buf    bytes.Buffer
	writes int
}

func (w *writeCounter) Write(p []byte) (int, error) {
	w.writes++
	return w.buf.Write(p)
}

func TestRenderSessionsTextSingleWriteAndConcurrentSafety(t *testing.T) {
	rep := DemoSessionsReport()
	var wc writeCounter
	RenderSessionsText(&wc, rep)
	if wc.writes != 1 {
		t.Fatalf("RenderSessionsText made %d Write calls, want 1", wc.writes)
	}
	want := wc.buf.String()

	const goroutines = 12
	var wg sync.WaitGroup
	errs := make(chan string, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var b bytes.Buffer
			for i := 0; i < 50; i++ {
				b.Reset()
				RenderSessionsText(&b, rep)
				if b.String() != want {
					errs <- "concurrent output diverged from canonical rendering"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}

func TestRenderSessionsTextLargeReportExceedsPoolCap(t *testing.T) {
	panes := make([]rex.TriagePane, 400)
	for i := range panes {
		panes[i] = rex.TriagePane{
			SessionID:       fmt.Sprintf("session:large-%04d", i),
			BlockID:         fmt.Sprintf("block:large-%04d", i),
			Title:           strings.Repeat("long-title-", 12),
			Harness:         "codex",
			Repo:            "abacus",
			Branch:          fmt.Sprintf("feat/branch-%04d", i),
			Bucket:          string(rex.BucketWorking),
			BackgroundTasks: []string{"go test ./internal/tui/...", "go test ./internal/abtop/..."},
			IsWorktree:      true,
		}
	}
	rep := SessionsReport{
		Available: true,
		Working:   panes,
		Panes:     panes,
		Counts:    rex.TriageCounts{Working: len(panes), Total: len(panes)},
	}
	var wc writeCounter
	RenderSessionsText(&wc, rep)
	if wc.writes != 1 {
		t.Fatalf("writes = %d, want 1", wc.writes)
	}
	if wc.buf.Len() <= maxPooledRenderBuf {
		t.Fatalf("expected large report > %d bytes, got %d", maxPooledRenderBuf, wc.buf.Len())
	}
	out := wc.buf.String()
	if !strings.Contains(out, "WORKING (400)") || !strings.Contains(out, "session:large-0399") {
		t.Fatal("large report output truncated")
	}
}

func BenchmarkRenderSessionsTextDemo(b *testing.B) {
	rep := DemoSessionsReport()
	RenderSessionsText(io.Discard, rep) // warm pool
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		RenderSessionsText(io.Discard, rep)
	}
}

func BenchmarkRenderSessionsTextLarge(b *testing.B) {
	panes := make([]rex.TriagePane, 120)
	buckets := []string{string(rex.BucketNeedsYou), string(rex.BucketWorking), string(rex.BucketQuiet)}
	for i := range panes {
		panes[i] = rex.TriagePane{
			SessionID:       fmt.Sprintf("s-%03d", i),
			BlockID:         fmt.Sprintf("b-%03d", i),
			Title:           fmt.Sprintf("task %d", i),
			Harness:         "claude-code",
			Repo:            "abacus",
			Branch:          fmt.Sprintf("feat/p-%d", i%10),
			Bucket:          buckets[i%3],
			BackgroundTasks: []string{"go test ./..."},
			Reason:          "working",
			UpdatedEpoch:    int64(1798503000 + i),
		}
	}
	rep := NewSessionsReport(rex.TriageResult{
		State:    rex.TriageAvailable,
		Snapshot: &rex.TriageSnapshot{ObservedAt: 1798503300, Panes: panes},
	})
	RenderSessionsText(io.Discard, rep) // warm pool
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		RenderSessionsText(io.Discard, rep)
	}
}

func BenchmarkNewSessionsReport(b *testing.B) {
	panes := make([]rex.TriagePane, 60)
	buckets := []string{"needs_you", "working", "quiet"}
	for i := range panes {
		panes[i] = rex.TriagePane{
			SessionID:    fmt.Sprintf("s-%03d", i),
			BlockID:      fmt.Sprintf("b-%03d", i),
			Title:        fmt.Sprintf("pane %d", i),
			Harness:      "claude",
			Repo:         "abacus",
			Branch:       "main",
			Bucket:       buckets[i%3],
			UpdatedEpoch: int64(1798503000 + i),
		}
	}
	res := rex.TriageResult{
		State:    rex.TriageAvailable,
		Snapshot: &rex.TriageSnapshot{ObservedAt: 1798503300, Panes: panes},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = NewSessionsReport(res)
	}
}
