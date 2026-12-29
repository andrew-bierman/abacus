package abtop

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/rex"
)

const sampleTriage = `{
  "observed_at": "2026-12-29T00:15:00Z",
  "counts": {"needs_you": 1, "working": 1, "quiet": 1, "total": 3},
  "away_note": {"text":"1 finished, 1 needs you","away_for":"15m","elapsed_s":900,"finished_count":1,"needs_you_count":1},
  "delta": {"since":"2026-12-29T00:00:00Z","elapsed_s":900,"finished_count":1,"needs_you_count":1,
    "finished":[{"session_id":"s_work","block_id":"b2","harness":"codex","repo":"abacus","branch":"main","reason":"exited"}],
    "needs_you":[{"session_id":"s_ask","block_id":"b1","harness":"claude-code","repo":"abacus","branch":"feat/ask","reason":"question"}]},
  "health": {"board_starved":true,"starved_repos":["andrew-bierman/shale"],"plugins_unhealthy":true,"failing_plugins":["rex-omni"]},
  "panes": [
    {"session_id":"s_ask","block_id":"b1","title":"pick one","harness":"claude","repo":"abacus","branch":"feat/ask","bucket":"needs_you","reason":"question",
     "ask":"Which approach?","choice":{"question":"Which approach?","options":[{"n":1,"label":"A","what":"small"},{"n":2,"label":"B","what":"big"}]},
     "is_worktree":true,"updated_epoch":1798503240,"state":"blocked"},
    {"session_id":"s_work","block_id":"b2","title":"background","harness":"codex","repo":"abacus","branch":"main","bucket":"working","reason":"background",
     "background_tasks":["go test ./..."],"updated_epoch":1798503180,"state":"working"},
    {"session_id":"s_quiet","block_id":"b3","title":"shell","harness":"bash","bucket":"quiet","reason":"idle","updated_epoch":1798503120,"state":"idle"}
  ]
}`

func TestNewSessionsReportBucketsAndAwayNote(t *testing.T) {
	snap, ok := rex.ParseTriage([]byte(sampleTriage))
	if !ok {
		t.Fatal("sample triage did not parse")
	}
	rep := NewSessionsReport(rex.TriageResult{State: rex.TriageAvailable, Snapshot: &snap})
	if !rep.Available || rep.Note != "" {
		t.Fatalf("report available=%v note=%q", rep.Available, rep.Note)
	}
	if len(rep.NeedsYou) != 1 || len(rep.Working) != 1 || len(rep.Quiet) != 1 {
		t.Fatalf("bucket lengths = %d/%d/%d", len(rep.NeedsYou), len(rep.Working), len(rep.Quiet))
	}
	if rep.Counts != (rex.TriageCounts{NeedsYou: 1, Working: 1, Quiet: 1, Total: 3}) {
		t.Errorf("counts = %+v", rep.Counts)
	}
	if rep.ObservedAt != 1798503300 {
		t.Errorf("observed_at = %d", rep.ObservedAt)
	}
	if rep.AwayNote == nil || rep.AwayNote.Text != "1 finished, 1 needs you" || rep.AwayNote.AwayFor != "15m" {
		t.Errorf("away note = %+v", rep.AwayNote)
	}
	if rep.Delta == nil || len(rep.Delta.Finished) != 1 || len(rep.Delta.NeedsYou) != 1 {
		t.Errorf("delta = %+v", rep.Delta)
	}
	if !rep.NeedsYou[0].IsWorktree || rep.NeedsYou[0].Repo != "abacus" || rep.NeedsYou[0].Branch != "feat/ask" {
		t.Errorf("worktree pane = %+v", rep.NeedsYou[0])
	}
	if rep.Health == nil || !rep.Health.BoardStarved || rep.Health.StarvedRepos[0] != "andrew-bierman/shale" {
		t.Errorf("health = %+v", rep.Health)
	}
	if len(rep.Panes) != 3 {
		t.Errorf("panes = %d", len(rep.Panes))
	}
}

func TestRenderSessionsTextShowsThreeBucketsAndAwayDelta(t *testing.T) {
	snap, _ := rex.ParseTriage([]byte(sampleTriage))
	rep := NewSessionsReport(rex.TriageResult{State: rex.TriageAvailable, Snapshot: &snap})
	var b bytes.Buffer
	RenderSessionsText(&b, rep)
	out := b.String()
	for _, want := range []string{
		"Sessions  connected",
		"1 needs you, 1 working, 1 quiet",
		"While away (15m): 1 finished, 1 needs you",
		"Away delta since 2026-12-29T00:00:00Z:",
		"finished  codex  abacus",
		"needs you  claude-code  abacus@feat/ask",
		"Health: board starved (andrew-bierman/shale)",
		"Health: plugins unhealthy (rex-omni)",
		"NEEDS YOU (1)",
		"WORKING (1)",
		"QUIET (1)",
		"claude-code  pick one  abacus@feat/ask (worktree)",
		"Which approach? [1:A, 2:B]",
		"background: go test ./...",
		"bash  shell",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q:\n%s", want, out)
		}
	}
}

func TestSessionsReportFallbackIsUnavailableAndJSONSafe(t *testing.T) {
	rep := NewSessionsReport(rex.TriageResult{State: rex.TriageUnavailable, Note: "rex-status triage action is not installed (optional)"})
	if rep.Available {
		t.Fatal("unavailable result became available")
	}
	if len(rep.NeedsYou) != 0 || len(rep.Working) != 0 || len(rep.Quiet) != 0 || len(rep.Panes) != 0 {
		t.Errorf("unavailable report has panes: %+v", rep)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{`"available":false`, `"note":"rex-status triage action is not installed (optional)"`, `"needs_you":[]`, `"working":[]`, `"quiet":[]`} {
		if !strings.Contains(out, want) {
			t.Errorf("JSON missing %s: %s", want, out)
		}
	}
	var b bytes.Buffer
	RenderSessionsText(&b, rep)
	if !strings.Contains(b.String(), "unavailable") || !strings.Contains(b.String(), "not installed") {
		t.Errorf("fallback text = %q", b.String())
	}
	// default note when none was supplied
	if r := NewSessionsReport(rex.TriageResult{State: rex.TriageUnavailable}); r.Note == "" {
		t.Error("unavailable report without a note has no fallback explanation")
	}
}

func TestDemoSessionsReportHasAllBuckets(t *testing.T) {
	rep := DemoSessionsReport()
	if !rep.Available || len(rep.NeedsYou) == 0 || len(rep.Working) == 0 || len(rep.Quiet) == 0 {
		t.Fatalf("demo report = %+v", rep)
	}
	if rep.AwayNote == nil || rep.AwayNote.Text == "" || rep.Delta == nil || rep.Health == nil {
		t.Errorf("demo report is missing away/health data: %+v", rep)
	}
	var b bytes.Buffer
	RenderSessionsText(&b, rep)
	if !strings.Contains(b.String(), "NEEDS YOU") || !strings.Contains(b.String(), "WORKING") || !strings.Contains(b.String(), "QUIET") {
		t.Errorf("demo text missing buckets:\n%s", b.String())
	}
}

func TestRenderSessionsTextEdgeCasesAndPaneDetails(t *testing.T) {
	rep := SessionsReport{
		Available: true,
		AwayNote:  &rex.TriageAwayNote{Text: "2 quiet"},
		Delta: &rex.TriageAwayDelta{
			Finished: []rex.TriageDeltaPane{{Harness: "codex", Branch: "feat/x", SessionID: "s1", BlockID: "b1", Reason: "done"}},
		},
		Health: &rex.TriageHealth{
			BoardStarved:     true,
			PluginsUnhealthy: true,
		},
		NeedsYou: []rex.TriagePane{
			{
				SessionID:    "s1",
				SessionLabel: "Work",
				BlockID:      "b1",
				BlockLabel:   "Main",
				ResetAt:      "14:00Z",
				Reason:       "rate_limit",
			},
			{
				SessionID: "s2",
				Harness:   "claude",
				Branch:    "feat/y",
				ResetAt:   "15:00Z",
			},
			{
				SessionID: "s3",
				Harness:   "codex",
				Choice:    &rex.TriageChoice{Question: "Continue?", Options: []rex.TriageChoiceOption{{N: 1, What: "yes"}}},
			},
			{
				SessionID: "s4",
				Harness:   "codex",
				Choice:    &rex.TriageChoice{Question: "Confirm?"},
			},
			{
				SessionID: "s5",
				Harness:   "codex",
				Choice:    &rex.TriageChoice{Options: []rex.TriageChoiceOption{{N: 1, Label: "Proceed"}}},
			},
			{
				SessionID: "s6",
				Harness:   "bash",
				State:     "idle",
			},
			{
				SessionID: "s7",
				Harness:   "bash",
			},
		},
	}

	var b bytes.Buffer
	RenderSessionsText(&b, rep)
	out := b.String()
	for _, want := range []string{
		"While away: 2 quiet",
		"Away delta since the last view:",
		"finished  codex  feat/x  s1 b1  (done)",
		"Health: board starved\n",
		"Health: plugins unhealthy\n",
		"unknown",
		"Work / Main [b1]",
		"rate_limit (resets 14:00Z)",
		"resets 15:00Z",
		"Continue? [1:yes]",
		"Confirm?",
		"[1:Proceed]",
		"WORKING (0)\n  -",
		"QUIET (0)\n  -",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output:\n%s", want, out)
		}
	}
}
