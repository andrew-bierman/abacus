package rex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const triageKey = "--autostart=false do rex_status_triage --json"

func triageMod(f *fake) *Module {
	return New(Options{
		Runner:   f,
		LookPath: func(string) (string, error) { return "/usr/bin/rex", nil },
	})
}

func TestMaxAPIRevisionCoversRexStatusTriage(t *testing.T) {
	if MaxAPIRevision < 31 {
		t.Fatalf("MaxAPIRevision = %d, want >= 31 (Rex 1.0.1+ adds rex_status_triage)", MaxAPIRevision)
	}
	if MinAPIRevision > MaxAPIRevision {
		t.Fatalf("revision window %d..%d is empty", MinAPIRevision, MaxAPIRevision)
	}
}

func TestTriageArgvIsNarrowReadOnlyAllowlist(t *testing.T) {
	args := []string{"--autostart=false", "do", "rex_status_triage", "--json"}
	if !allowedArgv(args) {
		t.Fatalf("triage argv %q is not allowed", args)
	}
	if allowedWriteArgv(args) {
		t.Fatalf("triage argv %q must not be a write", args)
	}
	for _, bad := range [][]string{
		{"--autostart=false", "do", "rex_status_reply", "--json"},
		{"--autostart=false", "do", "rex_status_triage"},
		{"--autostart=false", "do", "rex_status_triage", "--json", "--args", "{}"},
		{"--autostart=true", "do", "rex_status_triage", "--json"},
		{"-S", "nucbox", "--autostart=false", "do", "rex_status_triage", "--json"},
		{"--autostart=false", "api", "call", "session.list", "{}"},
		{"--autostart=false", "do", "ls", "--json"},
		{"--autostart=false", "do", "-e", "return {}", "--json"},
	} {
		if allowedArgv(bad) {
			t.Errorf("unsafe argv %q was allowed", bad)
		}
	}
}

func TestTriageDecodesRealActionReport(t *testing.T) {
	f := &fake{resp: map[string]resp{triageKey: {out: fixture(t, "triage-action.json")}}}
	m := triageMod(f)
	res := m.Triage(context.Background())
	if res.State != TriageAvailable || res.Snapshot == nil {
		t.Fatalf("Triage = %+v, want available", res)
	}
	snap := res.Snapshot
	if snap.ObservedAt != 1798503300 {
		t.Errorf("observed_at = %d, want 1798503300", snap.ObservedAt)
	}
	if snap.Counts != (TriageCounts{NeedsYou: 2, Working: 1, Quiet: 2, Total: 5}) {
		t.Errorf("counts = %+v, want 2/1/2", snap.Counts)
	}
	b := snap.Buckets()
	if len(b.NeedsYou) != 2 || len(b.Working) != 1 || len(b.Quiet) != 2 {
		t.Fatalf("buckets lengths = %d/%d/%d, want 2/1/2", len(b.NeedsYou), len(b.Working), len(b.Quiet))
	}
	first := b.NeedsYou[0]
	if first.SessionID != "session:01a2bb3c-0000-7000-8000-000000000001" || first.BlockID != "block:b1" {
		t.Errorf("first needs_you pane = %s/%s", first.SessionID, first.BlockID)
	}
	if first.SessionLabel != "abacus main" || first.BlockLabel != "claude" || first.Kind != "permission" || first.AskReason != "permission" || first.PID != 4242 {
		t.Errorf("first pane labels/process = %+v", first)
	}
	if first.Harness != "claude-code" {
		t.Errorf("harness alias = %q, want claude-code", first.Harness)
	}
	if !first.IsWorktree || first.Branch != "feat/triage" || first.Repo != "abacus" {
		t.Errorf("pane repo/branch/worktree = %+v", first)
	}
	if first.Choice == nil || first.Choice.Question != "Allow Edit?" || len(first.Choice.Options) != 2 || first.Choice.Options[0].What != "allow the edit" {
		t.Errorf("choice = %+v", first.Choice)
	}
	if first.Ask != "Allow Edit?" || first.Reason != "permission" || first.State != "blocked" || !first.CanReply || !first.CanChoose {
		t.Errorf("first pane fields = %+v", first)
	}
	if want := "2026-12-29T00:05:00Z"; first.UpdatedAt != want || first.UpdatedEpoch != 1798502700 {
		t.Errorf("updated_at = %q epoch %d", first.UpdatedAt, first.UpdatedEpoch)
	}
	working := b.Working[0]
	if len(working.BackgroundTasks) != 2 || working.BackgroundTasks[0] != "pytest" {
		t.Errorf("background tasks = %v", working.BackgroundTasks)
	}
	if b.NeedsYou[1].ResetAt != "2026-12-29T03:00:00Z" || b.NeedsYou[1].Reason != "limit_hit" {
		t.Errorf("limit pane = %+v", b.NeedsYou[1])
	}
	if b.Quiet[0].Harness != "bash" {
		// bash is not a coding harness alias; the raw name is kept rather than dropped
		t.Errorf("quiet harness = %q, want bash", b.Quiet[0].Harness)
	}
	if b.Quiet[1].Harness != "agy" {
		t.Errorf("agy alias = %q", b.Quiet[1].Harness)
	}
	if snap.Health == nil || !snap.Health.BoardStarved || len(snap.Health.StarvedRepos) != 1 || !snap.Health.PluginsUnhealthy || snap.Health.FailingPlugins[0] != "rex-omni" {
		t.Errorf("health = %+v", snap.Health)
	}
	if snap.Delta == nil || snap.Delta.Since != "2026-12-29T00:00:00Z" || snap.Delta.ElapsedS != 900 ||
		len(snap.Delta.Finished) != 1 || snap.Delta.Finished[0].Reason != "exited" ||
		len(snap.Delta.NeedsYou) != 1 || snap.Delta.NeedsYou[0].Reason != "permission" {
		t.Errorf("delta = %+v", snap.Delta)
	}
	if snap.AwayNote != nil {
		t.Errorf("away_note = %+v, want nil", snap.AwayNote)
	}
	calls := f.called()
	if len(calls) != 1 || calls[0] != triageKey {
		t.Fatalf("calls = %v, want [%s]", calls, triageKey)
	}
}

func TestTriageDecodesPigeonISOAndAwayNote(t *testing.T) {
	out := fixture(t, "triage-pigeon.json")
	f := &fake{resp: map[string]resp{triageKey: {out: out}}}
	res := triageMod(f).Triage(context.Background())
	if res.State != TriageAvailable || res.Snapshot == nil {
		t.Fatalf("Triage = %+v", res)
	}
	snap := res.Snapshot
	if snap.ObservedAt != 1798503300 {
		t.Errorf("ISO observed_at = %d, want 1798503300", snap.ObservedAt)
	}
	if snap.AwayNote == nil || snap.AwayNote.Text != "1 finished, 1 needs you" || snap.AwayNote.AwayFor != "15m" ||
		snap.AwayNote.ElapsedS != 900 || snap.AwayNote.FinishedCount != 1 || snap.AwayNote.NeedsYouCount != 1 {
		t.Errorf("away_note = %+v", snap.AwayNote)
	}
	if snap.Delta == nil || snap.Delta.FinishedCount != 1 || snap.Delta.NeedsYouCount != 1 {
		t.Errorf("delta = %+v", snap.Delta)
	}
	if snap.Delta.Since != "2026-12-29T00:00:00Z" {
		t.Errorf("delta since = %q", snap.Delta.Since)
	}
	b := snap.Buckets()
	if len(b.NeedsYou) != 1 || len(b.Working) != 1 || len(b.Quiet) != 1 {
		t.Fatalf("buckets = %d/%d/%d", len(b.NeedsYou), len(b.Working), len(b.Quiet))
	}
	if b.NeedsYou[0].Choice == nil || len(b.NeedsYou[0].Choice.Options) != 2 || !b.NeedsYou[0].Choice.Options[1].Selected {
		t.Errorf("choice = %+v", b.NeedsYou[0].Choice)
	}
	if b.Quiet[0].Repo != "" || b.Quiet[0].Branch != "" {
		t.Errorf("quiet unknown repo = %+v", b.Quiet[0])
	}
}

func TestTriageNormalizesMissingCountsAndUnknownBuckets(t *testing.T) {
	raw := `{"observed_at":"not-a-time","panes":[
		{"session_id":"s1","block_id":"b1","harness":"claude","bucket":"needs-you","state":"blocked","repo_slug":"owner/shale"},
		{"session_id":"s1","block_id":"b2","harness":"codex","state":"working","background_tasks":["go test"]},
		{"session_id":"s1","block_id":"b3","harness":"future-harness","bucket":"weird","state":"idle"},
		{"session_id":"s1","block_id":"b4","harness":"pi","bucket":"quiet","ask":"\u001b[31mred\u001b[0m","updated_at":"2026-12-29T00:12:00Z"}
	]}`
	snap, ok := ParseTriage([]byte(raw))
	if !ok {
		t.Fatal("ParseTriage rejected a panes-only report")
	}
	if snap.Counts != (TriageCounts{NeedsYou: 1, Working: 1, Quiet: 2, Total: 4}) {
		t.Errorf("recomputed counts = %+v, want 1/1/2", snap.Counts)
	}
	byBlock := map[string]TriagePane{}
	for _, p := range snap.Panes {
		byBlock[p.BlockID] = p
	}
	if p := byBlock["b1"]; p.Bucket != "needs_you" || p.Repo != "shale" {
		t.Errorf("normalized b1 pane = %+v", p)
	}
	if p := byBlock["b2"]; p.Bucket != "working" {
		t.Errorf("state-derived bucket = %q", p.Bucket)
	}
	if p := byBlock["b3"]; p.Harness != "future-harness" || p.Bucket != "quiet" {
		t.Errorf("unknown harness/bucket = %+v", p)
	}
	if p := byBlock["b4"]; strings.Contains(p.Ask, "\x1b") || !strings.Contains(p.Ask, "red") {
		t.Errorf("sanitized ask = %q", p.Ask)
	} else if p.UpdatedEpoch != 1798503120 {
		t.Errorf("updated_epoch parsed from ISO = %d", p.UpdatedEpoch)
	}
}

func TestTriageResolvesWorktreeToRepo(t *testing.T) {
	if got := ResolveWorktree("/Code/rex-status.worktrees/feat-triage/work"); got != (WorktreeInfo{Repo: "rex-status", Branch: "feat-triage", IsWorktree: true}) {
		t.Errorf("path convention = %+v", got)
	}
	if got := ResolveWorktree("/Code/rex-status.worktrees/feat-triage"); got.Repo != "rex-status" || got.Branch != "feat-triage" || !got.IsWorktree {
		t.Errorf("worktree root = %+v", got)
	}
	if got := ResolveWorktree(""); got != (WorktreeInfo{}) {
		t.Errorf("empty = %+v", got)
	}

	root := t.TempDir()
	repo := filepath.Join(root, "abacus")
	if err := os.MkdirAll(filepath.Join(repo, ".git", "worktrees", "feat-ask"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtGitDir := filepath.Join(repo, ".git", "worktrees", "feat-ask")
	if err := os.WriteFile(filepath.Join(wtGitDir, "HEAD"), []byte("ref: refs/heads/feat/ask\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(repo, "worktrees", "feat-ask")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveWorktree(wt); got.Repo != "abacus" || got.Branch != "feat/ask" || !got.IsWorktree {
		t.Errorf("real git worktree = %+v, want repo abacus branch feat/ask is_worktree", got)
	}
	if got := ResolveWorktree(repo); got.Repo != "abacus" || got.Branch != "main" || got.IsWorktree {
		t.Errorf("plain repo = %+v, want repo abacus branch main not worktree", got)
	}
}

func TestTriagePaneResolvesRepoFromCwdOrPathRepo(t *testing.T) {
	raw := `{"observed_at":1,"panes":[
		{"session_id":"s1","block_id":"b1","harness":"claude","bucket":"needs_you","repo":"abacus.worktrees/feat-ask","branch":""},
		{"session_id":"s2","block_id":"b2","harness":"claude","bucket":"needs_you","repo":"shale","branch":"main"},
		{"session_id":"s3","block_id":"b3","harness":"claude","bucket":"needs_you","repo":"/Code/abacus.worktrees/feat-cwd/sub","branch":"","cwd":"/Code/abacus.worktrees/feat-cwd/sub"}
	]}`
	snap, ok := ParseTriage([]byte(raw))
	if !ok {
		t.Fatal("ParseTriage failed")
	}
	var wt *TriagePane
	for i := range snap.Panes {
		if snap.Panes[i].SessionID == "s1" {
			wt = &snap.Panes[i]
		}
	}
	if wt == nil {
		t.Fatal("s1 pane missing")
	}
	if wt.Repo != "abacus" || wt.Branch != "feat-ask" || !wt.IsWorktree {
		t.Errorf("resolved pane = %+v, want repo abacus branch feat-ask worktree", wt)
	}
	for _, p := range snap.Panes {
		if p.SessionID == "s2" && (p.Repo != "shale" || p.Branch != "main" || p.IsWorktree) {
			t.Errorf("plain pane changed = %+v", p)
		}
		if p.SessionID == "s3" && (p.Repo != "abacus" || p.Branch != "feat-cwd" || !p.IsWorktree || p.Cwd != "") {
			t.Errorf("cwd pane = %+v, want repo abacus branch feat-cwd worktree", p)
		}
	}
	out, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `"cwd"`) {
		t.Errorf("normalized JSON repeats cwd: %s", out)
	}
}

func TestTriageFallsBackWhenActionMissing(t *testing.T) {
	f := &fake{resp: map[string]resp{
		triageKey: {out: "Error: no action named \"rex_status_triage\". Run \"rex actions\" to list them.\n", exit: 1},
	}}
	res := triageMod(f).Triage(context.Background())
	if res.State != TriageUnavailable || res.Snapshot != nil {
		t.Fatalf("Triage = %+v, want unavailable with nil snapshot", res)
	}
	if !strings.Contains(res.Note, "not installed") {
		t.Errorf("note = %q, want not installed", res.Note)
	}
	if calls := f.called(); len(calls) != 1 || calls[0] != triageKey {
		t.Errorf("calls = %v", calls)
	}
}

func TestTriageReadsActionMissingFromStderr(t *testing.T) {
	// The real ExecRunner returns stdout separately; rex prints its no-action error on stderr.
	f := &fake{resp: map[string]resp{
		triageKey: {stderr: "Error: no action named \"rex_status_triage\". Run \"rex actions\" to list them.\n", exit: 1},
	}}
	res := triageMod(f).Triage(context.Background())
	if res.State != TriageUnavailable || !strings.Contains(res.Note, "not installed") {
		t.Fatalf("Triage = %+v, want unavailable action-not-installed", res)
	}
}

func TestTriageFallsBackWhenRexAbsent(t *testing.T) {
	f := &fake{}
	m := New(Options{LookPath: func(string) (string, error) { return "", exec.ErrNotFound }, Runner: f})
	res := m.Triage(context.Background())
	if res.State != TriageUnavailable || res.Snapshot != nil {
		t.Fatalf("Triage = %+v, want unavailable", res)
	}
	if res.Note == "" {
		t.Error("unavailable result has no explanatory note")
	}
	if calls := f.called(); len(calls) != 0 {
		t.Errorf("absent binary still ran %v", calls)
	}
}

func TestTriageFallsBackOnExitNoServerAndMalformedOutput(t *testing.T) {
	cases := []struct {
		name string
		resp resp
		note string
	}{
		{"no server", resp{exit: exitNoServer}, "server"},
		{"ambiguous server", resp{exit: exitAmbiguous}, "server"},
		{"old rex", resp{out: "unknown command do\n", exit: 1}, "Rex"},
		{"invalid json", resp{out: "not json\n"}, "unrecognized"},
		{"empty object", resp{out: "{}"}, "unrecognized"},
		{"panes not array", resp{out: `{"panes":"nope"}`}, "unrecognized"},
		{"other failure", resp{out: "boom\n", exit: 2}, "not available"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{resp: map[string]resp{triageKey: tc.resp}}
			res := triageMod(f).Triage(context.Background())
			if res.State != TriageUnavailable || res.Snapshot != nil {
				t.Fatalf("Triage = %+v, want unavailable", res)
			}
			if !strings.Contains(strings.ToLower(res.Note), strings.ToLower(tc.note)) {
				t.Errorf("note = %q, want it to mention %q", res.Note, tc.note)
			}
		})
	}
}

func TestTriageFallsBackWhenTimedOut(t *testing.T) {
	f := &fake{hang: true}
	m := New(Options{Runner: f, LookPath: func(string) (string, error) { return "/usr/bin/rex", nil }, TriageTimeout: 5 * time.Millisecond})
	start := time.Now()
	res := m.Triage(context.Background())
	if time.Since(start) > time.Second {
		t.Fatalf("Triage did not respect TriageTimeout (%v)", time.Since(start))
	}
	if res.State != TriageUnavailable || res.Snapshot != nil || !strings.Contains(strings.ToLower(res.Note), "timed out") {
		t.Fatalf("Triage = %+v, want timed out unavailable", res)
	}
}

func TestTriageToleratesUnknownFieldsAndBadTimestamp(t *testing.T) {
	raw := `{"observed_at":{"weird":true},"future_field":[1,2],"panes":[
		{"session_id":"s1","block_id":"b1","harness":"claude","bucket":"needs_you","extra":{"x":1}}
	]}`
	snap, ok := ParseTriage([]byte(raw))
	if !ok {
		t.Fatal("ParseTriage rejected unknown fields")
	}
	if snap.ObservedAt != 0 || len(snap.Panes) != 1 || snap.Counts.NeedsYou != 1 {
		t.Errorf("snapshot = %+v", snap)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"observed_at":0`) {
		t.Errorf("marshaled snapshot = %s", b)
	}
}

// guard against a test accidentally depending on a binary on the test machine
func TestTriageDoesNotConsultRealRex(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(Options{
		Bin: bin,
		LookPath: func(name string) (string, error) {
			t.Fatalf("Triage should use the explicit binary, looked up %q", name)
			return "", errors.New("unused")
		},
		Runner: &fake{resp: map[string]resp{triageKey: {out: fixture(t, "triage-pigeon.json")}}},
	})
	res := m.Triage(context.Background())
	if res.State != TriageAvailable {
		t.Fatalf("Triage = %+v", res)
	}
}
