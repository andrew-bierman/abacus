package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Everything here is invented, in the shape of Gemini CLI's own chat recording (see gemini.go).

func TestParseGeminiRewrittenMessagesAreOneTurn(t *testing.T) {
	ls := strings.Split(strings.TrimSpace(fixture(t, "gemini-session.jsonl")), "\n")
	s := parseGemini([]byte(ls[0]), lines(ls[1:]...))
	if s.ID != "7c1e2d3a-0000-4000-8000-00000000a1b2" || s.Task != "count the pears in the cellar" || s.Model != "gemini-demo-pro" {
		t.Fatalf("%+v", s)
	}
	if !slices.Equal(s.Turns, []int64{1040, 560}) { // m2 written twice is one point; cached input left out
		t.Fatalf("turns %v", s.Turns)
	}
	if s.Context == nil || *s.Context != 9500 || s.End != endDone {
		t.Fatalf("context %v end %v", s.Context, s.End)
	}
	if s.Tokens != nil || s.Window != nil || s.Cost != nil {
		t.Fatalf("a session total, a window and a cost are not in the file: %+v", s)
	}
}

func TestParseGeminiEndStates(t *testing.T) {
	end := func(l ...string) endKind { return parseGemini(nil, lines(l...)).End }
	user := `{"id":"u","type":"user","content":"go"}`
	if end(user) != endPrompt {
		t.Error("a prompt")
	}
	if end(user, `{"id":"a","type":"gemini","content":"","toolCalls":[{"status":"awaiting_approval"}]}`) != endToolUse {
		t.Error("a call waiting for approval")
	}
	if end(user, `{"id":"a","type":"gemini","content":"","toolCalls":[{"status":"success"},{"status":"executing"}]}`) != endToolUse {
		t.Error("one call still running")
	}
	if end(user, `{"id":"a","type":"gemini","content":"","toolCalls":[{"status":"success"},{"status":"error"}]}`) != endToolResult {
		t.Error("all calls answered")
	}
	if end(user, `{"type":"error","content":"quota"}`) != endError {
		t.Error("an error")
	}
	if end(user, `{"type":"info","content":"x"}`, `{"$rewindTo":"u"}`, `not json`) != endPrompt {
		t.Error("info, edit records and junk are not messages")
	}
	if s := parseGemini(nil, lines(`{"id":"u","type":"user","content":"<system-reminder>"}`)); s.Task != "" || s.End != endNone {
		t.Errorf("a prompt a person did not type: %+v", s)
	}
}

func geminiFS(t *testing.T, slugDir string, registry string, age time.Duration) fstest.MapFS {
	fsys := fstest.MapFS{
		"home/u/.gemini/tmp/" + slugDir + "/chats/session-2026-01-01T11-00-7c1e2d3a.jsonl": file(fixture(t, "gemini-session.jsonl"), age),
		"work/pear/.git/HEAD": {Data: []byte("ref: refs/heads/main\n")},
	}
	if registry != "" {
		fsys["home/u/.gemini/projects.json"] = file(registry, time.Hour)
	}
	return fsys
}

func TestGeminiSessionsFoundBySlugOrLegacyHash(t *testing.T) {
	sum := sha256.Sum256([]byte("/work/pear"))
	for name, fsys := range map[string]fstest.MapFS{
		"slug":   geminiFS(t, "pear", `{"projects":{"/work/pear":"pear"}}`, 20*time.Second),
		"legacy": geminiFS(t, hex.EncodeToString(sum[:]), "", 20*time.Second),
	} {
		got, _, err := newLocal(fsys, []Proc{{PID: 5, PPID: 1, Name: "gemini", Cwd: "/work/pear", StartUnix: now.Add(-time.Hour).Unix()}}, nil, nil).Agents(t.Context())
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v %+v", name, err, got)
		}
		a := got[0]
		if a.Harness != core.HarnessGemini || a.State != core.AgentIdle || a.Source != core.EvidenceTranscript || a.Task != "count the pears in the cellar" {
			t.Errorf("%s: %+v", name, a)
		}
		if a.Tokens != nil || a.ContextWindow != nil || a.ContextPct != nil || *a.ContextTokens != 9500 {
			t.Errorf("%s: unknown must stay unknown: %+v", name, a)
		}
	}
}

func TestGeminiReadGuards(t *testing.T) {
	proc := []Proc{{PID: 5, PPID: 1, Name: "gemini", Cwd: "/work/pear", StartUnix: now.Add(-time.Hour).Unix()}}
	run := func(fsys fstest.MapFS) core.Agent {
		got, _, _ := newLocal(fsys, proc, nil, nil).Agents(t.Context())
		if len(got) != 1 {
			t.Fatalf("%+v", got)
		}
		return got[0]
	}
	reg := `{"projects":{"/work/pear":"pear"}}`
	// another project's slug, or a slug that is not Gemini's plain shape, is never read
	for _, bad := range []string{`{"projects":{"/work/pear":"../other"}}`, `{"projects":{"/work/pear":"Pear/x"}}`, `{"projects":{"/work/orchard":"pear"}}`, `not json`} {
		fsys := geminiFS(t, "pear", bad, time.Minute)
		fsys["home/u/.gemini/tmp/other/chats/session-x.jsonl"] = file(fixture(t, "gemini-session.jsonl"), time.Second)
		fsys["home/u/.gemini/other/chats/session-x.jsonl"] = file(fixture(t, "gemini-session.jsonl"), time.Second) // where "../other" lands
		if a := run(fsys); a.SessionID != "" {
			t.Errorf("%s: read %+v", bad, a)
		}
	}
	// a subagent's file (one folder deeper), a file not named session-*, and a non-regular file are skipped
	fsys := geminiFS(t, "pear", reg, time.Minute)
	delete(fsys, "home/u/.gemini/tmp/pear/chats/session-2026-01-01T11-00-7c1e2d3a.jsonl")
	fsys["home/u/.gemini/tmp/pear/chats/parent-1/sub.jsonl"] = file(fixture(t, "gemini-session.jsonl"), time.Second)
	fsys["home/u/.gemini/tmp/pear/chats/notes.jsonl"] = file(fixture(t, "gemini-session.jsonl"), time.Second)
	fsys["home/u/.gemini/tmp/pear/chats/session-fifo.jsonl"] = &fstest.MapFile{Data: []byte("x"), Mode: fs.ModeNamedPipe, ModTime: now}
	if a := run(fsys); a.SessionID != "" {
		t.Errorf("read what it must skip: %+v", a)
	}
	// an oversized registry is nothing
	big := geminiFS(t, "pear", reg+strings.Repeat(" ", maxRegistry), time.Minute)
	if a := run(big); a.SessionID != "" {
		t.Errorf("oversized registry read: %+v", a)
	}
	// no tmp folder: process only, no note
	if a := run(fstest.MapFS{}); a.Source != core.EvidenceProcess || a.State != core.AgentUnknown {
		t.Errorf("%+v", a)
	}
}

func TestGeminiNewestIsChosenAmongSessionFilesOnly(t *testing.T) {
	fsys := geminiFS(t, "pear", `{"projects":{"/work/pear":"pear"}}`, time.Hour)
	for i := 0; i < 20; i++ { // newer files that are not sessions must not push the real one out of the window
		fsys["home/u/.gemini/tmp/pear/chats/other-"+strconv.Itoa(100+i)+".jsonl"] = file("{}", time.Second)
	}
	got, _, _ := newLocal(fsys, []Proc{{PID: 5, PPID: 1, Name: "gemini", Cwd: "/work/pear", StartUnix: now.Add(-2 * time.Hour).Unix()}}, nil, nil).Agents(t.Context())
	if len(got) != 1 || got[0].SessionID == "" {
		t.Fatalf("%+v", got)
	}
}

func TestGeminiCancelledToolsEndTheTurn(t *testing.T) {
	user := `{"id":"u","type":"user","content":"go"}`
	call := func(statuses ...string) string {
		cs := make([]string, len(statuses))
		for i, s := range statuses {
			cs[i] = `{"status":"` + s + `"}`
		}
		return `{"id":"a","type":"gemini","content":"","toolCalls":[` + strings.Join(cs, ",") + `]}`
	}
	end := func(l ...string) endKind { return parseGemini(nil, lines(l...)).End }
	if end(user, call("cancelled")) != endDone || end(user, call("cancelled", "cancelled")) != endDone {
		t.Error("a turn whose calls were all cancelled is over, not running")
	}
	if end(user, call("cancelled", "success")) != endToolResult || end(user, call("cancelled", "executing")) != endToolUse {
		t.Error("mixed outcomes")
	}
}
