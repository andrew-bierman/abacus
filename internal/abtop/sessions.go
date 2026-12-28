// Package abtop holds the standalone monitor's session and quota views. It is UI-free: callers
// print the plain reports here, and a terminal front end can layer on top of the same structs.
package abtop

import (
	"github.com/andrew-bierman/abacus/internal/rex"
)

// SessionsReport is the Sessions/abtop view of Rex's optional rex-status triage: the three
// attention buckets, the away delta, and health. When rex-status is absent, Available is false,
// Note explains why, and every slice is empty (never null) so JSON clients can iterate safely.
type SessionsReport struct {
	Available  bool                 `json:"available"`
	Note       string               `json:"note,omitempty"`
	ObservedAt int64                `json:"observed_at,omitempty"`
	Counts     rex.TriageCounts     `json:"counts"`
	NeedsYou   []rex.TriagePane     `json:"needs_you"`
	Working    []rex.TriagePane     `json:"working"`
	Quiet      []rex.TriagePane     `json:"quiet"`
	Panes      []rex.TriagePane     `json:"panes"`
	AwayNote   *rex.TriageAwayNote  `json:"away_note,omitempty"`
	Delta      *rex.TriageAwayDelta `json:"delta,omitempty"`
	Health     *rex.TriageHealth    `json:"health,omitempty"`
}

// SessionPane is one line of a bucket in the Sessions view: a rex triage pane restricted to what
// the view prints. It keeps the triage JSON names for clients that used the earlier helper.
type SessionPane = rex.TriagePane

// NewSessionsReport turns a rex triage result into the Sessions view model. It never fails: an
// unavailable result becomes an unavailable report with empty buckets.
func NewSessionsReport(res rex.TriageResult) SessionsReport {
	rep := SessionsReport{
		Available: res.State == rex.TriageAvailable && res.Snapshot != nil,
		Note:      res.Note,
		Counts:    rex.TriageCounts{},
		NeedsYou:  []rex.TriagePane{},
		Working:   []rex.TriagePane{},
		Quiet:     []rex.TriagePane{},
		Panes:     []rex.TriagePane{},
	}
	if !rep.Available {
		if rep.Note == "" {
			rep.Note = "Rex triage is not available (optional)"
		}
		return rep
	}
	snap := *res.Snapshot
	snap.Normalize()
	b := snap.Buckets()
	rep.ObservedAt = snap.ObservedAt
	rep.Counts = snap.Counts
	rep.NeedsYou = b.NeedsYou
	rep.Working = b.Working
	rep.Quiet = b.Quiet
	rep.Panes = append([]rex.TriagePane{}, snap.Panes...)
	rep.AwayNote = snap.AwayNote
	rep.Delta = snap.Delta
	rep.Health = snap.Health
	return rep
}

// DemoSessionsReport is the fixture behind `abacus sessions --demo`: three buckets, a worktree
// pane, an away note with delta, and health warnings, all invented.
func DemoSessionsReport() SessionsReport {
	snap, _ := rex.ParseTriage([]byte(`{
	  "observed_at": 1798503300,
	  "away_note": {"text":"1 finished, 1 needs you","away_for":"15m","elapsed_s":900,"finished_count":1,"needs_you_count":1},
	  "delta": {
	    "since": "2026-12-29T00:00:00Z",
	    "elapsed_s": 900,
	    "finished_count": 1,
	    "needs_you_count": 1,
	    "finished": [{"session_id":"session:demo-work","block_id":"block:demo-3","harness":"codex","repo":"demo-repo","branch":"main","reason":"exited"}],
	    "needs_you": [{"session_id":"session:demo-ask","block_id":"block:demo-1","harness":"claude-code","repo":"demo-repo","branch":"feat/sessions","reason":"question"}]
	  },
	  "health": {"board_starved":true,"starved_repos":["andrew-bierman/shale"],"plugins_unhealthy":true,"failing_plugins":["rex-omni"]},
	  "panes": [
	    {"session_id":"session:demo-ask","block_id":"block:demo-1","title":"pick approach","harness":"claude","repo":"demo-repo","branch":"feat/sessions","bucket":"needs_you","reason":"question","ask":"Which approach?","choice":{"question":"Which approach?","options":[{"n":1,"label":"Small change","what":"the smallest useful change"},{"n":2,"label":"Full rewrite","what":"a wider change"}]},"is_worktree":true,"updated_epoch":1798503240,"state":"blocked"},
	    {"session_id":"session:demo-work","block_id":"block:demo-2","title":"run checks","harness":"codex","repo":"shale","branch":"main","bucket":"working","reason":"background","background_tasks":["go test ./internal/abtop/..."],"updated_epoch":1798503180,"state":"working"},
	    {"session_id":"session:demo-quiet","block_id":"block:demo-3","title":"shell","harness":"bash","bucket":"quiet","reason":"idle","updated_epoch":1798503120,"state":"idle"}
	  ]
	}`))
	return NewSessionsReport(rex.TriageResult{State: rex.TriageAvailable, Snapshot: &snap})
}
