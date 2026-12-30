package abtop

import (
	"bytes"
	"encoding/json"
	"fmt"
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

func TestNewSessionsReportNilSnapshotAndEmptyStates(t *testing.T) {
	t.Run("available state with nil snapshot falls back to unavailable", func(t *testing.T) {
		rep := NewSessionsReport(rex.TriageResult{State: rex.TriageAvailable, Snapshot: nil})
		if rep.Available {
			t.Fatal("nil snapshot should not produce an available report")
		}
		if rep.Note == "" {
			t.Fatal("expected fallback note when note is empty")
		}
		if rep.NeedsYou == nil || rep.Working == nil || rep.Quiet == nil || rep.Panes == nil {
			t.Fatal("expected non-nil slices for JSON safety")
		}
	})

	t.Run("available state with empty snapshot keeps non-nil JSON arrays", func(t *testing.T) {
		rep := NewSessionsReport(rex.TriageResult{
			State:    rex.TriageAvailable,
			Snapshot: &rex.TriageSnapshot{},
		})
		if !rep.Available {
			t.Fatal("expected available report")
		}
		raw, err := json.Marshal(rep)
		if err != nil {
			t.Fatal(err)
		}
		out := string(raw)
		for _, want := range []string{`"available":true`, `"needs_you":[]`, `"working":[]`, `"quiet":[]`, `"panes":[]`} {
			if !strings.Contains(out, want) {
				t.Errorf("JSON missing %s: %s", want, out)
			}
		}
		for _, omit := range []string{`"away_note"`, `"delta"`, `"health"`} {
			if strings.Contains(out, omit) {
				t.Errorf("JSON should omit empty %s: %s", omit, out)
			}
		}
	})
}

func TestNewSessionsReportDoesNotMutateInputSnapshot(t *testing.T) {
	origAway := &rex.TriageAwayNote{Text: "", AwayFor: "  15m  ", ElapsedS: -5, FinishedCount: 2, NeedsYouCount: -1}
	origDelta := &rex.TriageAwayDelta{Since: "  now  ", ElapsedS: -10, FinishedCount: -3}
	origHealth := &rex.TriageHealth{StarvedRepos: []string{"org/repo"}}
	input := &rex.TriageSnapshot{
		ObservedAt: -42,
		AwayNote:   origAway,
		Delta:      origDelta,
		Health:     origHealth,
		Panes: []rex.TriagePane{
			{SessionID: "s1", BlockID: "b1", Harness: "claude", Bucket: "running", State: "working"},
		},
	}

	rep := NewSessionsReport(rex.TriageResult{State: rex.TriageAvailable, Snapshot: input})
	if !rep.Available {
		t.Fatal("expected available report")
	}
	if rep.ObservedAt != 0 {
		t.Errorf("normalized ObservedAt = %d, want 0", rep.ObservedAt)
	}
	if rep.AwayNote == origAway || rep.Delta == origDelta || rep.Health == origHealth {
		t.Fatal("report aliased caller's AwayNote/Delta/Health pointers")
	}
	if input.ObservedAt != -42 {
		t.Errorf("caller ObservedAt mutated to %d", input.ObservedAt)
	}
	if origAway.ElapsedS != -5 || origAway.Text != "" || origAway.NeedsYouCount != -1 {
		t.Errorf("caller AwayNote mutated: %+v", origAway)
	}
	if origDelta.ElapsedS != -10 || origDelta.FinishedCount != -3 {
		t.Errorf("caller Delta mutated: %+v", origDelta)
	}
	if origHealth.BoardStarved {
		t.Errorf("caller Health.BoardStarved mutated to true")
	}
	if input.Panes[0].Harness != "claude" || input.Panes[0].Bucket != "running" {
		t.Errorf("caller Panes mutated: %+v", input.Panes[0])
	}
	if rep.Working[0].Harness != "claude-code" || rep.Working[0].Bucket != string(rex.BucketWorking) {
		t.Errorf("report pane not normalized: %+v", rep.Working[0])
	}
	if rep.Health == nil || !rep.Health.BoardStarved {
		t.Errorf("report health not normalized: %+v", rep.Health)
	}
}

func TestNewSessionsReportPartitionBucketsMatchesSnapshotBuckets(t *testing.T) {
	rawPanes := make([]rex.TriagePane, 0, 62)
	rawBuckets := []string{"needs_you", "running", "idle", "blocked", "work", "quiet"}
	for i := 0; i < 60; i++ {
		rawPanes = append(rawPanes, rex.TriagePane{
			SessionID:    fmt.Sprintf("s-%02d", i),
			BlockID:      fmt.Sprintf("b-%02d", i),
			Harness:      "claude",
			Bucket:       rawBuckets[i%len(rawBuckets)],
			UpdatedEpoch: int64(1798503000 + i),
		})
	}
	// Include invalid panes missing session_id or block_id that Normalize must drop.
	rawPanes = append(rawPanes,
		rex.TriagePane{SessionID: "", BlockID: "orphan"},
		rex.TriagePane{SessionID: "orphan", BlockID: ""},
	)

	snap := rex.TriageSnapshot{ObservedAt: 1798503300, Panes: rawPanes}
	rep := NewSessionsReport(rex.TriageResult{State: rex.TriageAvailable, Snapshot: &snap})

	ref := snap
	ref.Normalize()
	want := ref.Buckets()

	if len(rep.Panes) != 60 || rep.Counts.Total != 60 {
		t.Fatalf("len(Panes)=%d Counts=%+v, want 60", len(rep.Panes), rep.Counts)
	}
	if len(rep.NeedsYou) != len(want.NeedsYou) || len(rep.Working) != len(want.Working) || len(rep.Quiet) != len(want.Quiet) {
		t.Fatalf("buckets %d/%d/%d != want %d/%d/%d",
			len(rep.NeedsYou), len(rep.Working), len(rep.Quiet),
			len(want.NeedsYou), len(want.Working), len(want.Quiet))
	}
	for i := range want.NeedsYou {
		if rep.NeedsYou[i].SessionID != want.NeedsYou[i].SessionID || rep.NeedsYou[i].BlockID != want.NeedsYou[i].BlockID {
			t.Fatalf("NeedsYou[%d] = %+v, want %+v", i, rep.NeedsYou[i], want.NeedsYou[i])
		}
	}
	for i := range want.Working {
		if rep.Working[i].SessionID != want.Working[i].SessionID || rep.Working[i].BlockID != want.Working[i].BlockID {
			t.Fatalf("Working[%d] = %+v, want %+v", i, rep.Working[i], want.Working[i])
		}
	}
	for i := range want.Quiet {
		if rep.Quiet[i].SessionID != want.Quiet[i].SessionID || rep.Quiet[i].BlockID != want.Quiet[i].BlockID {
			t.Fatalf("Quiet[%d] = %+v, want %+v", i, rep.Quiet[i], want.Quiet[i])
		}
	}
}

func TestNewSessionsReportPartialBucketsMarshalAsJSONArrays(t *testing.T) {
	rep := NewSessionsReport(rex.TriageResult{
		State: rex.TriageAvailable,
		Snapshot: &rex.TriageSnapshot{
			ObservedAt: 1798503300,
			Panes: []rex.TriagePane{
				{SessionID: "s1", BlockID: "b1", Harness: "codex", Bucket: "working", State: "working"},
			},
		},
	})
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{`"needs_you":[]`, `"quiet":[]`, `"working":[{`} {
		if !strings.Contains(out, want) {
			t.Errorf("JSON missing %s: %s", want, out)
		}
	}
}
