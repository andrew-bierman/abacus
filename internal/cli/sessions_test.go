package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/rex"
)

type triageFake struct {
	*modtest.Fake
	res   rex.TriageResult
	calls int
}

func (f *triageFake) Triage(context.Context) rex.TriageResult {
	f.calls++
	return f.res
}

const sessionsFixture = `{
  "observed_at": "2026-12-29T00:15:00Z",
  "counts": {"needs_you": 1, "working": 1, "quiet": 1, "total": 3},
  "away_note": {"text":"1 finished, 1 needs you","away_for":"15m","elapsed_s":900,"finished_count":1,"needs_you_count":1},
  "delta": {"since":"2026-12-29T00:00:00Z","elapsed_s":900,"finished_count":1,"needs_you_count":1,
    "finished":[{"session_id":"s_work","block_id":"b2","harness":"codex","repo":"abacus","branch":"main","reason":"exited"}],
    "needs_you":[{"session_id":"s_ask","block_id":"b1","harness":"claude-code","repo":"abacus","branch":"feat/ask","reason":"question"}]},
  "health": {"board_starved":true,"starved_repos":["andrew-bierman/shale"],"plugins_unhealthy":true,"failing_plugins":["rex-omni"]},
  "panes": [
    {"session_id":"s_ask","block_id":"b1","title":"pick one","harness":"claude","repo":"abacus","branch":"feat/ask","bucket":"needs_you","reason":"question",
     "ask":"Which approach?","choice":{"question":"Which approach?","options":[{"n":1,"label":"A","what":"small"}]},
     "is_worktree":true,"updated_epoch":1798503240,"state":"blocked"},
    {"session_id":"s_work","block_id":"b2","title":"background","harness":"codex","repo":"abacus","branch":"main","bucket":"working","reason":"background",
     "background_tasks":["go test ./..."],"updated_epoch":1798503180,"state":"working"},
    {"session_id":"s_quiet","block_id":"b3","title":"shell","harness":"bash","bucket":"quiet","reason":"idle","updated_epoch":1798503120,"state":"idle"}
  ]
}`

func sessionResult(t *testing.T) rex.TriageResult {
	t.Helper()
	snap, ok := rex.ParseTriage([]byte(sessionsFixture))
	if !ok {
		t.Fatal("sessions fixture did not parse")
	}
	return rex.TriageResult{State: rex.TriageAvailable, Snapshot: &snap}
}

func TestSessionsJSONRendersThreeBucketsAndAwayDelta(t *testing.T) {
	rexMod := &triageFake{Fake: ready("rex"), res: sessionResult(t)}
	other := &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready}}
	code, out, errOut := run(t, []core.Module{other, rexMod}, "sessions", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("sessions --json: code=%d err=%q out=%.200s", code, errOut, out)
	}
	if other.DetectCalls != 0 {
		t.Errorf("sessions detected another tool %d times", other.DetectCalls)
	}
	if rexMod.calls != 1 {
		t.Errorf("Triage called %d times, want 1", rexMod.calls)
	}
	var got struct {
		SchemaVersion int    `json:"schema_version"`
		Available     bool   `json:"available"`
		Note          string `json:"note"`
		ObservedAt    int64  `json:"observed_at"`
		Counts        struct {
			NeedsYou int `json:"needs_you"`
			Working  int `json:"working"`
			Quiet    int `json:"quiet"`
			Total    int `json:"total"`
		} `json:"counts"`
		NeedsYou []rex.TriagePane     `json:"needs_you"`
		Working  []rex.TriagePane     `json:"working"`
		Quiet    []rex.TriagePane     `json:"quiet"`
		Panes    []rex.TriagePane     `json:"panes"`
		AwayNote *rex.TriageAwayNote  `json:"away_note"`
		Delta    *rex.TriageAwayDelta `json:"delta"`
		Health   *rex.TriageHealth    `json:"health"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if got.SchemaVersion != 1 || !got.Available || got.Note != "" || got.ObservedAt != 1798503300 {
		t.Errorf("header = %+v", got)
	}
	if got.Counts.NeedsYou != 1 || got.Counts.Working != 1 || got.Counts.Quiet != 1 || got.Counts.Total != 3 {
		t.Errorf("counts = %+v", got.Counts)
	}
	if len(got.NeedsYou) != 1 || len(got.Working) != 1 || len(got.Quiet) != 1 || len(got.Panes) != 3 {
		t.Errorf("buckets = %d/%d/%d panes=%d", len(got.NeedsYou), len(got.Working), len(got.Quiet), len(got.Panes))
	}
	if got.NeedsYou[0].SessionID != "s_ask" || !got.NeedsYou[0].IsWorktree || got.NeedsYou[0].Choice == nil {
		t.Errorf("needs_you pane = %+v", got.NeedsYou[0])
	}
	if got.AwayNote == nil || got.AwayNote.Text != "1 finished, 1 needs you" {
		t.Errorf("away_note = %+v", got.AwayNote)
	}
	if got.Delta == nil || len(got.Delta.Finished) != 1 || len(got.Delta.NeedsYou) != 1 {
		t.Errorf("delta = %+v", got.Delta)
	}
	if got.Health == nil || !got.Health.BoardStarved || got.Health.FailingPlugins[0] != "rex-omni" {
		t.Errorf("health = %+v", got.Health)
	}
}

func TestSessionsTextShowsBucketsAndFallback(t *testing.T) {
	rexMod := &triageFake{Fake: ready("rex"), res: sessionResult(t)}
	code, out, errOut := run(t, []core.Module{rexMod}, "sessions")
	if code != 0 || errOut != "" {
		t.Fatalf("sessions: code=%d err=%q", code, errOut)
	}
	for _, want := range []string{
		"Sessions  connected",
		"NEEDS YOU (1)",
		"WORKING (1)",
		"QUIET (1)",
		"While away (15m): 1 finished, 1 needs you",
		"claude-code  pick one  abacus@feat/ask (worktree)",
		"background: go test ./...",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("sessions text missing %q:\n%s", want, out)
		}
	}

	// No Rex module at all: graceful fallback, exit 0, no hard dependency.
	code, out, errOut = run(t, []core.Module{&modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready}}}, "sessions")
	if code != 0 || errOut != "" || !strings.Contains(out, "unavailable") || !strings.Contains(out, "not available") {
		t.Errorf("no rex: code=%d out=%q err=%q", code, out, errOut)
	}
}

type sessionsFallbackDoc struct {
	Available bool              `json:"available"`
	Note      string            `json:"note"`
	NeedsYou  []json.RawMessage `json:"needs_you"`
	Working   []json.RawMessage `json:"working"`
	Quiet     []json.RawMessage `json:"quiet"`
	Panes     []json.RawMessage `json:"panes"`
}

func TestSessionsFallbackJSONIsUnavailableWithEmptyArrays(t *testing.T) {
	// A Rex module whose action is missing says unavailable; sessions still exits 0.
	rexMod := &triageFake{
		Fake: ready("rex"),
		res:  rex.TriageResult{State: rex.TriageUnavailable, Note: "rex-status triage action is not installed (optional)"},
	}
	code, out, errOut := run(t, []core.Module{rexMod}, "sessions", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("fallback: code=%d err=%q out=%q", code, errOut, out)
	}
	var got sessionsFallbackDoc
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid fallback JSON: %v\n%s", err, out)
	}
	if got.Available || !strings.Contains(got.Note, "not installed") {
		t.Errorf("fallback header = %+v", got)
	}
	if len(got.NeedsYou) != 0 || len(got.Working) != 0 || len(got.Quiet) != 0 || len(got.Panes) != 0 {
		t.Errorf("fallback has panes: %+v", got)
	}
	for _, key := range []string{`"needs_you": []`, `"working": []`, `"quiet": []`, `"panes": []`} {
		if !strings.Contains(out, key) {
			t.Errorf("fallback JSON missing empty array %s:\n%s", key, out)
		}
	}
}

func TestSessionsDemoUsesFixtureWithoutDetecting(t *testing.T) {
	var o, e bytes.Buffer
	other := &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready}}
	var built cli.Options
	code := cli.Run([]string{"sessions", "--demo", "--json"}, cli.Deps{
		Out: &o, Err: &e, Version: "test",
		Build: func(op cli.Options) *core.Registry {
			built = op
			return core.NewRegistry(other)
		},
	})
	if code != 0 || e.Len() != 0 {
		t.Fatalf("demo sessions: code=%d err=%q", code, e.String())
	}
	if !built.Demo {
		t.Errorf("demo sessions built with Demo=false")
	}
	if other.DetectCalls != 0 {
		t.Errorf("demo sessions detected another tool %d times", other.DetectCalls)
	}
	var got struct {
		Demo      bool              `json:"demo"`
		Available bool              `json:"available"`
		NeedsYou  []json.RawMessage `json:"needs_you"`
		Working   []json.RawMessage `json:"working"`
		Quiet     []json.RawMessage `json:"quiet"`
	}
	if err := json.Unmarshal(o.Bytes(), &got); err != nil {
		t.Fatalf("invalid demo JSON: %v\n%s", err, o.String())
	}
	if !got.Demo || !got.Available || len(got.NeedsYou) == 0 || len(got.Working) == 0 || len(got.Quiet) == 0 {
		t.Errorf("demo report = %+v", got)
	}
}

func TestSessionsAbsentRexBinaryFallsBackGracefully(t *testing.T) {
	// The real rex module with no binary on PATH: Triage is unavailable, sessions still exits 0.
	rexMod := rex.New(rex.Options{
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
		Getenv:   func(string) string { return "" },
	})
	for _, args := range [][]string{{"sessions"}, {"sessions", "--json"}} {
		code, out, errOut := run(t, []core.Module{rexMod}, args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v: code=%d err=%q out=%q", args, code, errOut, out)
		}
		if !strings.Contains(out, "not installed") {
			t.Errorf("%v missing absent-binary note:\n%s", args, out)
		}
		if args[len(args)-1] == "--json" {
			var got sessionsFallbackDoc
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("invalid fallback JSON: %v\n%s", err, out)
			}
			if got.Available || !strings.Contains(got.Note, "not installed") {
				t.Errorf("fallback JSON header = %+v", got)
			}
		}
	}
}
