package agents

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The shapes were seen with Claude Code 2.1.358: one session at a permission prompt, running the
// command, at its end, and at a question.
func TestClaudeCodesOwnWordDecidesItsState(t *testing.T) {
	start := now.Add(-time.Hour)
	for name, tc := range map[string]struct {
		file   string
		state  core.AgentState
		waits  string
		source core.AgentEvidence
	}{
		"permission":     {`"status":"waiting","waitingFor":"permission prompt"`, core.AgentWaiting, "permission prompt", core.EvidenceHook},
		"question":       {`"status":"waiting","waitingFor":"input needed"`, core.AgentWaiting, "input needed", core.EvidenceHook},
		"unnamed wait":   {`"status":"waiting"`, core.AgentWaiting, "input needed", core.EvidenceHook},
		"working":        {`"status":"busy"`, core.AgentRunning, "", core.EvidenceHook},
		"a command runs": {`"status":"shell"`, core.AgentRunning, "", core.EvidenceHook},
		"turn ended":     {`"status":"idle"`, core.AgentIdle, "", core.EvidenceHook},
		"a later status": {`"status":"dreaming"`, core.AgentWaiting, "", core.EvidenceTranscript},
		"no status":      {`"kind":"interactive"`, core.AgentWaiting, "", core.EvidenceTranscript},
	} {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"home/u/.claude/projects/-work-orchard/a.jsonl": file(fixture(t, "claude-toolwait.jsonl"), time.Minute),
				"home/u/.claude/sessions/100.json":              file(fmt.Sprintf(`{"pid":100,"startedAt":%d,%s}`, start.UnixMilli(), tc.file), 0),
			}
			got, _, err := newLocal(fsys, []Proc{{PID: 100, PPID: 1, Name: "claude", Cwd: "/work/orchard", StartUnix: start.Unix()}}, nil, nil).Agents(context.Background())
			if a := byPID(got, 100); err != nil || a.State != tc.state || a.WaitingFor != tc.waits || a.Source != tc.source {
				t.Errorf("state %q, waits for %q, from %q, %v", a.State, a.WaitingFor, a.Source, err)
			}
		})
	}
}

// Two sessions in one folder are told apart by the id each process says it has, and a file that another
// process with the same pid left behind is not believed.
func TestClaudeStateFileNamesTheSession(t *testing.T) {
	const older, newer = "0a1b2c3d-1111-2222-3333-444455556666", "0a1b2c3d-1111-2222-3333-444455557777"
	body := func() string {
		return strings.ReplaceAll(fixture(t, "claude-done.jsonl"), "/work/cellar", "/work/orchard")
	}
	start := now.Add(-time.Hour)
	procs := []Proc{
		{PID: 100, PPID: 1, Name: "claude", Cwd: "/work/orchard", StartUnix: start.Unix()},
		{PID: 101, PPID: 1, Name: "claude", Cwd: "/work/orchard", StartUnix: start.Unix() + 60},
	}
	state := func(id string, at time.Time) *fstest.MapFile {
		return file(fmt.Sprintf(`{"sessionId":%q,"startedAt":%d,"status":"waiting","waitingFor":"permission prompt"}`, id, at.UnixMilli()), 0)
	}
	fsys := fstest.MapFS{
		"home/u/.claude/projects/-work-orchard/" + older + ".jsonl": file(body(), 2*time.Minute),
		"home/u/.claude/projects/-work-orchard/" + newer + ".jsonl": file(body(), time.Minute),
		"home/u/.claude/sessions/100.json":                          state(newer, start),
		"home/u/.claude/sessions/101.json":                          state(older, start.Add(-24*time.Hour)),
	}
	l := newLocal(fsys, procs, nil, nil)
	if got := l.claudeSessionID(agentProc{Proc: procs[0], Harness: core.HarnessClaude}); got != newer {
		t.Errorf("session = %q", got)
	}
	got, _, err := l.Agents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a := byPID(got, 100); a.WaitingFor == "" {
		t.Errorf("100: %+v", a)
	}
	if a := byPID(got, 101); a.WaitingFor != "" {
		t.Errorf("a file older than its process was believed: %+v", a)
	}
}
