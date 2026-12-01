package agents

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Everything here is invented, in the shape of Copilot CLI's persisted session events (see copilot.go).

func TestParseCopilotEvents(t *testing.T) {
	ls := strings.Split(strings.TrimSpace(fixture(t, "copilot-events.jsonl")), "\n")
	s := parseCopilot([]byte(ls[0]), lines(ls[1:]...))
	if s.ID != "demo-pear-0001" || s.Cwd != "/work/pear" || s.Branch != "feat/pears" || s.Task != "tally the pears" || s.Model != "copilot-demo-2" || s.End != endDone {
		t.Fatalf("%+v", s)
	}
	if s.Tokens != nil || s.Context != nil || s.Window != nil || len(s.Turns) != 0 {
		t.Fatalf("usage is ephemeral in Copilot's log, so it must stay unknown: %+v", s)
	}
}

func TestParseCopilotEndStates(t *testing.T) {
	end := func(l ...string) endKind { return parseCopilot(nil, lines(l...)).End }
	for want, ev := range map[endKind][]string{
		endPrompt:     {`{"type":"user.message","data":{"content":"go"}}`},
		endToolUse:    {`{"type":"user.message","data":{"content":"go"}}`, `{"type":"permission.requested","data":{}}`},
		endToolResult: {`{"type":"tool.execution_start","data":{}}`, `{"type":"tool.execution_complete","data":{}}`},
		endError:      {`{"type":"user.message","data":{"content":"go"}}`, `{"type":"session.error","data":{"errorType":"quota","message":"x"}}`},
		endDone:       {`{"type":"session.shutdown","data":{}}`},
		endNone:       {`{"type":"session.mcp_servers_loaded","data":{}}`, `junk`, `{"type":"user.message","data":"not an object"}`},
	} {
		if got := end(ev...); got != want {
			t.Errorf("%v: got %v want %v", ev, got, want)
		}
	}
	if s := parseCopilot(nil, lines(`{"type":"user.message","data":{"content":"<system-reminder>"}}`)); s.Task != "" {
		t.Error("a prompt a person did not type became the task")
	}
}

func copilotFS(t *testing.T, age time.Duration) fstest.MapFS {
	return fstest.MapFS{
		"home/u/.copilot/session-state/demo-pear-0001/events.jsonl":   file(fixture(t, "copilot-events.jsonl"), age),
		"home/u/.copilot/session-state/demo-pear-0001/workspace.yaml": file("cwd: /elsewhere\n", age),
		"work/pear/.git/HEAD": {Data: []byte("ref: refs/heads/feat/pears\n")},
	}
}

func TestCopilotSessionsJoinTheProcessByDirectory(t *testing.T) {
	proc := Proc{PID: 7, PPID: 1, Name: "copilot", Cwd: "/work/pear", StartUnix: now.Add(-time.Hour).Unix()}
	got, _, err := newLocal(copilotFS(t, 30*time.Second), []Proc{proc}, nil, nil).Agents(t.Context())
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %+v", err, got)
	}
	a := got[0]
	if a.Harness != core.HarnessCopilot || a.SessionID != "demo-pear-0001" || a.State != core.AgentIdle || a.Source != core.EvidenceTranscript || a.Task != "tally the pears" {
		t.Fatalf("%+v", a)
	}
	if a.Tokens != nil || a.ContextTokens != nil || a.ContextPct != nil || a.TurnTokens != nil {
		t.Fatalf("unknown must stay unknown: %+v", a)
	}
	// another directory's process does not get it
	proc.Cwd = "/work/other"
	got, _, _ = newLocal(copilotFS(t, 30*time.Second), []Proc{proc}, nil, nil).Agents(t.Context())
	for _, a := range got {
		if a.PID == 7 && a.SessionID != "" {
			t.Fatalf("matched by another directory: %+v", a)
		}
	}
	// no process: a session that ended a moment ago is shown as stopped, an old one is not
	got, _, _ = newLocal(copilotFS(t, 2*time.Minute), nil, nil, nil).Agents(t.Context())
	if len(got) != 1 || got[0].State != core.AgentStopped {
		t.Fatalf("%+v", got)
	}
	got, _, _ = newLocal(copilotFS(t, 3*time.Hour), nil, nil, nil).Agents(t.Context())
	if len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestCopilotReadGuards(t *testing.T) {
	run := func(fsys fstest.MapFS) int {
		got, _, _ := newLocal(fsys, nil, nil, nil).Agents(t.Context())
		return len(got)
	}
	// a log that is not a regular file, one with no directory, and a flat legacy file are not sessions
	fifo := fstest.MapFS{"home/u/.copilot/session-state/x/events.jsonl": {Data: []byte("x"), Mode: fs.ModeNamedPipe, ModTime: now}}
	nodir := fstest.MapFS{"home/u/.copilot/session-state/x/events.jsonl": file(`{"type":"user.message","data":{"content":"hi"}}`, time.Second)}
	flat := fstest.MapFS{"home/u/.copilot/session-state/x.jsonl": file(fixture(t, "copilot-events.jsonl"), time.Second)}
	for name, fsys := range map[string]fstest.MapFS{"fifo": fifo, "nodir": nodir, "flat": flat} {
		if n := run(fsys); n != 0 {
			t.Errorf("%s: %d agents", name, n)
		}
	}
	// the number of session folders looked into is bounded
	many := fstest.MapFS{}
	for i := 0; i < maxCopilotDirs+50; i++ {
		id := fmt.Sprintf("s%04d", i)
		many["home/u/.copilot/session-state/"+id+"/events.jsonl"] = file(strings.ReplaceAll(fixture(t, "copilot-events.jsonl"), "demo-pear-0001", id), time.Second)
	}
	if n := run(many); n != 24 {
		t.Errorf("%d sessions read from one scan", n)
	}
	// only the newest session folders are looked into: 200 newer empty ones push a real, older one out of view
	deep := fstest.MapFS{"home/u/.copilot/session-state/real/events.jsonl": file(fixture(t, "copilot-events.jsonl"), time.Second)}
	deep["home/u/.copilot/session-state/real"] = &fstest.MapFile{Mode: fs.ModeDir | 0o755, ModTime: now.Add(-time.Hour)}
	for i := 0; i < maxCopilotDirs; i++ {
		deep[fmt.Sprintf("home/u/.copilot/session-state/e%03d", i)] = &fstest.MapFile{Mode: fs.ModeDir | 0o755, ModTime: now.Add(-time.Minute)}
	}
	if n := run(deep); n != 0 {
		t.Errorf("a folder past the bound was read (%d)", n)
	}
}

// The newest folders are chosen by time, not by name, however many there are; and without a Copilot process or a
// session that ended a moment ago nothing is read at all.
func TestCopilotScanPicksNewestByTimeAndReadsNothingWithoutEvidence(t *testing.T) {
	old := now.Add(-48 * time.Hour)
	fsys := fstest.MapFS{}
	for i := 0; i < maxListed+100; i++ {
		fsys[fmt.Sprintf("home/u/.copilot/session-state/a%05d", i)] = &fstest.MapFile{Mode: fs.ModeDir | 0o755, ModTime: old}
	}
	fsys["home/u/.copilot/session-state/zzz-newest/events.jsonl"] = file(fixture(t, "copilot-events.jsonl"), 20*time.Second)
	fsys["home/u/.copilot/session-state/zzz-newest"] = &fstest.MapFile{Mode: fs.ModeDir | 0o755, ModTime: now.Add(-20 * time.Second)}
	l := newLocal(fsys, nil, nil, nil)
	got, _, _ := l.Agents(t.Context())
	if len(got) != 1 || got[0].SessionID != "demo-pear-0001" {
		t.Fatalf("a recent session past the first %d names was missed: %+v", maxListed, got)
	}
	// an old session and no process: not even opened
	old1 := fstest.MapFS{"home/u/.copilot/session-state/s/events.jsonl": file(fixture(t, "copilot-events.jsonl"), 3*time.Hour)}
	l = newLocal(old1, nil, nil, nil)
	if got, _, _ := l.Agents(t.Context()); len(got) != 0 || l.last.sessionFiles != 0 {
		t.Fatalf("read %d files with no process and no recent session: %+v", l.last.sessionFiles, got)
	}
	// with a Copilot process the newest files are read (it may be a session that has been quiet a while)
	l = newLocal(old1, []Proc{{PID: 3, PPID: 1, Name: "copilot", Cwd: "/work/pear", StartUnix: now.Add(-5 * time.Hour).Unix()}}, nil, nil)
	l.o.FS = fstest.MapFS{"home/u/.copilot/session-state/s/events.jsonl": old1["home/u/.copilot/session-state/s/events.jsonl"], "home/u/.copilot/session-state": &fstest.MapFile{Mode: fs.ModeDir | 0o755}}
	if got, _, _ := l.Agents(t.Context()); len(got) != 1 || got[0].SessionID != "demo-pear-0001" || got[0].Source != core.EvidenceTranscript {
		t.Fatalf("%+v", got)
	}
}
