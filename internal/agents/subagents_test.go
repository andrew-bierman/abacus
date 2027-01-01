package agents

import (
	"context"
	"testing"
	"testing/fstest"
	"time"
)

func TestClaudeSessionListsItsRunningBackgroundAgentsAndItsTitle(t *testing.T) {
	const id = "0a1b2c3d-1111-2222-3333-444455556666"
	dir := "home/u/.claude/projects/-work-orchard/" + id
	first := `{"type":"user","timestamp":"2026-01-01T11:20:00Z","message":{"role":"user"}}` + "\n"
	busy := first + `{"type":"assistant","message":{"role":"assistant","stop_reason":"tool_use"}}` + "\n"
	done := first + `{"type":"assistant","message":{"role":"assistant","stop_reason":"end_turn"}}` + "\n"
	session := `{"type":"user","sessionId":"` + id + `","cwd":"/work/orchard","timestamp":"2026-01-01T11:00:00Z","message":{"role":"user","content":"ok do it"}}` + "\n" +
		`{"type":"ai-title","aiTitle":"Plan the orchard","sessionId":"` + id + `"}` + "\n"
	fsys := fstest.MapFS{
		dir + ".jsonl":                       file(session, time.Minute),
		dir + "/subagents/agent-a.jsonl":     file(busy, time.Minute),
		dir + "/subagents/agent-a.meta.json": file(`{"description":"Prune the pears","agentType":"general-purpose"}`, time.Hour),
		dir + "/subagents/agent-b.jsonl":     file(done, time.Minute),
		dir + "/subagents/agent-b.meta.json": file(`{"description":"Finished one"}`, time.Hour),
		dir + "/subagents/agent-c.jsonl":     file(busy, 2*time.Hour), // killed: it never wrote its end
	}
	l := newLocal(fsys, []Proc{{PID: 100, PPID: 1, Name: "claude", Args: []string{"claude", "--resume", id}, Cwd: "/work/orchard", StartUnix: now.Add(-time.Hour).Unix()}}, nil, nil)
	got, _, err := l.Agents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a := byPID(got, 100)
	if a.Name != "Plan the orchard" {
		t.Errorf("name = %q", a.Name)
	}
	if len(a.Background) != 1 || a.Background[0].Name != "Prune the pears" || a.Background[0].Started != "2026-01-01T11:20:00Z" {
		t.Errorf("background agents = %+v", a.Background)
	}
}

func TestASearchToolInsideClaudeIsNotASession(t *testing.T) {
	if got := harnessOf(Proc{Name: "claude", Args: []string{"ugrep", "-r", "pears", "."}}); got != "" {
		t.Errorf("a search is shown as %q", got)
	}
}
