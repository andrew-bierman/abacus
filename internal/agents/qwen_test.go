package agents

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Everything here is invented, in the shape of Qwen Code's chat recording (see qwen.go).

func TestParseQwenRecords(t *testing.T) {
	s := parseQwen(lines(strings.Split(strings.TrimSpace(fixture(t, "qwen-session.jsonl")), "\n")...))
	if s.ID != "qs-0001" || s.Cwd != "/work/pear" || s.Branch != "feat/pears" || s.Task != "tally the pears" || s.Model != "qwen-demo-coder" || s.End != endDone {
		t.Fatalf("%+v", s)
	}
	if !slices.Equal(s.Turns, []int64{2050, 508}) { // uncached input + output + thoughts; the sidechain is not counted
		t.Fatalf("turns %v", s.Turns)
	}
	if s.Context == nil || *s.Context != 12500 || s.Window == nil || *s.Window != 131072 || s.Tokens != nil {
		t.Fatalf("context %v window %v tokens %v", s.Context, s.Window, s.Tokens)
	}
}

func TestParseQwenEndStatesAndBookkeeping(t *testing.T) {
	end := func(l ...string) endKind { return parseQwen(lines(l...)).End }
	user := `{"type":"user","message":{"role":"user","parts":[{"text":"go"}]}}`
	if end(user) != endPrompt {
		t.Error("prompt")
	}
	if end(user, `{"type":"assistant","message":{"role":"model","parts":[{"text":"x"},{"functionCall":{"name":"a"}}]}}`) != endToolUse {
		t.Error("a call is the last part")
	}
	if end(user, `{"type":"assistant","message":{"role":"model","parts":[{"functionCall":{"name":"a"}},{"text":"x"}]}}`) != endDone {
		t.Error("text after a call")
	}
	if end(user, `{"type":"tool_result"}`) != endToolResult {
		t.Error("tool result")
	}
	// records with a subtype or of type system, side chains and junk do not move the state or the task
	if s := parseQwen(lines(user, `{"type":"user","subtype":"slash_command","message":{"parts":[{"text":"/help"}]}}`, `{"type":"system"}`, `{"type":"assistant","isSidechain":true}`, `junk`)); s.End != endPrompt || s.Task != "go" {
		t.Errorf("%+v", s)
	}
	if s := parseQwen(lines(`{"type":"assistant","contextWindowSize":99999999999999,"model":"m"}`)); s.Window != nil {
		t.Errorf("an absurd window was kept: %v", *s.Window)
	}
}

func qwenFS(t *testing.T, age time.Duration) fstest.MapFS {
	return fstest.MapFS{
		"home/u/.qwen/projects/-work-pear/chats/qs-0001.jsonl":        file(fixture(t, "qwen-session.jsonl"), age),
		"home/u/.qwen/projects/-work-pear/chats/qs-0001.runtime.json": file(`{"status":"busy"}`, age),
		"work/pear/.git/HEAD": {Data: []byte("ref: refs/heads/feat/pears\n")},
	}
}

func TestQwenSessionsJoinTheProcess(t *testing.T) {
	proc := Proc{PID: 9, PPID: 1, Name: "qwen", Cwd: "/work/pear", StartUnix: now.Add(-time.Hour).Unix()}
	got, _, err := newLocal(qwenFS(t, 10*time.Second), []Proc{proc}, nil, nil).Agents(t.Context())
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	a := got[0]
	if a.Harness != core.HarnessQwen || a.SessionID != "qs-0001" || a.State != core.AgentIdle || a.Source != core.EvidenceTranscript {
		t.Fatalf("%+v", a)
	}
	if a.Tokens != nil || *a.ContextTokens != 12500 || *a.ContextWindow != 131072 {
		t.Fatalf("%+v", a)
	}
	// the folder is per directory: a process elsewhere gets nothing, and is not even corroborated
	proc.Cwd = "/work/pearl"
	if got, _, _ = newLocal(qwenFS(t, 10*time.Second), []Proc{proc}, nil, nil).Agents(t.Context()); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestQwenReadGuards(t *testing.T) {
	proc := []Proc{{PID: 9, PPID: 1, Name: "qwen", Cwd: "/work/pear", StartUnix: now.Add(-time.Hour).Unix()}}
	fsys := qwenFS(t, time.Minute)
	delete(fsys, "home/u/.qwen/projects/-work-pear/chats/qs-0001.jsonl")
	fsys["home/u/.qwen/projects/-work-pear/chats/pipe.jsonl"] = &fstest.MapFile{Data: []byte("x"), Mode: fs.ModeNamedPipe, ModTime: now}
	got, _, _ := newLocal(fsys, proc, nil, nil).Agents(t.Context())
	if len(got) != 1 || got[0].SessionID != "" || got[0].Source != core.EvidenceProcess {
		t.Fatalf("a non-regular file or a sidecar was read: %+v", got)
	}
}
