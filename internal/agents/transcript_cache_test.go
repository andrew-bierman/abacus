package agents

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestTranscriptCacheReusesUnchangedFilesAndInvalidatesOnChange(t *testing.T) {
	codexDir := "home/u/.codex/sessions/" + now.Local().Format("2006/01/02") + "/"
	claudePath := "home/u/.claude/projects/-work-orchard/a.jsonl"
	codexPath := codexDir + "rollout-x.jsonl"
	piPath := "home/u/.pi/agent/sessions/--work-orchard--/p1.jsonl"
	geminiPath := "home/u/.gemini/tmp/orchard/chats/session-2026-01-01-g1.jsonl"
	copilotPath := "home/u/.copilot/session-state/cp1/events.jsonl"
	qwenPath := "home/u/.qwen/projects/-work-pear/chats/q1.jsonl"

	fsys := fstest.MapFS{
		claudePath:  file(fixture(t, "claude-working.jsonl"), 10*time.Second),
		codexPath:   file(fixture(t, "codex-session.jsonl"), 20*time.Second),
		piPath:      file(`{"type":"session","id":"sess-pi-1","cwd":"/work/orchard"}`+"\n"+`{"type":"message","message":{"role":"user","content":"pi initial task"}}`+"\n", 15*time.Second),
		geminiPath:  file(fixture(t, "gemini-session.jsonl"), 12*time.Second),
		copilotPath: file(fixture(t, "copilot-events.jsonl"), 18*time.Second),
		qwenPath:    file(fixture(t, "qwen-session.jsonl"), 14*time.Second),
		"home/u/.gemini/projects.json": {
			Data:    []byte(`{"projects":{"/work/orchard":"orchard"}}`),
			ModTime: now.Add(-time.Hour),
		},
	}

	oc := openCounter{MapFS: fsys, mu: &sync.Mutex{}, opens: map[string]int{}}
	start := now.Add(-time.Hour).Unix()
	procs := []Proc{
		{PID: 100, PPID: 1, Name: "claude", Cwd: "/work/orchard", StartUnix: start},
		{PID: 101, PPID: 1, Name: "codex", Cwd: "/work/mill", StartUnix: start},
		{PID: 102, PPID: 1, Name: "pi", Cwd: "/work/orchard", StartUnix: start},
		{PID: 103, PPID: 1, Name: "gemini", Cwd: "/work/orchard", StartUnix: start},
		{PID: 104, PPID: 1, Name: "copilot", Cwd: "/work/pear", StartUnix: start},
		{PID: 105, PPID: 1, Name: "qwen", Cwd: "/work/pear", StartUnix: start},
	}
	l := newLocal(fsys, procs, nil, nil)
	l.o.FS = oc

	// First poll: each transcript file is opened once (including head+tail harnesses).
	first, firstExtra, err := l.Agents(context.Background())
	if err != nil {
		t.Fatalf("first Agents failed: %v", err)
	}
	for _, p := range []string{claudePath, codexPath, piPath, geminiPath, copilotPath, qwenPath} {
		if got := oc.opens[p]; got != 1 {
			t.Errorf("first scan opened %s %d times, want 1", p, got)
		}
	}
	if a := byPID(first, 102); a.Task != "pi initial task" {
		t.Fatalf("pi agent = %+v, want task 'pi initial task'", a)
	}
	if a := byPID(first, 101); a.Tokens == nil || *a.Tokens != 4321 {
		t.Fatalf("codex agent = %+v, want tokens 4321", a)
	}

	// Mutate caller-visible slices/pointers to verify cache entries are defensively cloned.
	if a := byPID(first, 101); a.Tokens != nil {
		*a.Tokens = 999999
	}
	if len(firstExtra.RateLimits) > 0 && firstExtra.RateLimits[0].FiveHourPct != nil {
		*firstExtra.RateLimits[0].FiveHourPct = -1
	}

	// Second poll with identical files: zero additional file opens for all 6 harnesses.
	second, _, err := l.Agents(context.Background())
	if err != nil {
		t.Fatalf("second Agents failed: %v", err)
	}
	for _, p := range []string{claudePath, codexPath, piPath, geminiPath, copilotPath, qwenPath} {
		if got := oc.opens[p]; got != 1 {
			t.Errorf("second scan opened unchanged %s %d times total, want 1 (cache hit)", p, got)
		}
	}
	if a := byPID(second, 101); a.Tokens == nil || *a.Tokens != 4321 {
		t.Fatalf("cached codex tokens mutated: %+v", a)
	}

	// Modify pi file (same ModTime, new Size) and Claude file (new ModTime): both must re-read.
	fsys[piPath] = &fstest.MapFile{
		Data:    []byte(`{"type":"session","id":"sess-pi-1","cwd":"/work/orchard"}` + "\n" + `{"type":"message","message":{"role":"user","content":"pi updated task with larger size"}}` + "\n"),
		ModTime: fsys[piPath].ModTime,
	}
	fsys[claudePath] = &fstest.MapFile{
		Data:    []byte(`{"type":"user","sessionId":"sess-claude-3","cwd":"/work/orchard","message":{"content":"claude updated prompt"}}` + "\n"),
		ModTime: now.Add(-1 * time.Second),
	}

	third, _, err := l.Agents(context.Background())
	if err != nil {
		t.Fatalf("third Agents failed: %v", err)
	}
	if got := oc.opens[piPath]; got != 2 {
		t.Errorf("size-changed pi file opens = %d, want 2", got)
	}
	if got := oc.opens[claudePath]; got != 2 {
		t.Errorf("mtime-changed claude file opens = %d, want 2", got)
	}
	if got := oc.opens[codexPath]; got != 1 {
		t.Errorf("unchanged codex file opens = %d, want 1", got)
	}
	if a := byPID(third, 102); a.Task != "pi updated task with larger size" {
		t.Fatalf("updated pi task = %q, want updated task", a.Task)
	}
	if a := byPID(third, 100); a.Task != "claude updated prompt" {
		t.Fatalf("updated claude task = %q, want updated prompt", a.Task)
	}
}

func TestTranscriptCachePrunesRemovedFilesAndSkipsZeroModTime(t *testing.T) {
	claudePath := "home/u/.claude/projects/-work-orchard/a.jsonl"
	zeroPath := "home/u/.claude/projects/-work-orchard/zero.jsonl"
	fsys := fstest.MapFS{
		claudePath: file(`{"type":"user","sessionId":"s1","cwd":"/work/orchard","message":{"content":"cached"}}`+"\n", time.Minute),
		zeroPath:   {Data: []byte(`{"type":"user","sessionId":"s0","cwd":"/work/orchard","message":{"content":"zero"}}` + "\n")},
	}
	oc := openCounter{MapFS: fsys, mu: &sync.Mutex{}, opens: map[string]int{}}
	procs := []Proc{{PID: 100, PPID: 1, Name: "claude", Cwd: "/work/orchard", StartUnix: now.Add(-time.Hour).Unix()}}
	l := newLocal(fsys, procs, nil, nil)
	l.o.FS = oc

	if _, _, err := l.Agents(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Agents(context.Background()); err != nil {
		t.Fatal(err)
	}
	if oc.opens[claudePath] != 1 {
		t.Errorf("non-zero mtime file opens = %d, want 1", oc.opens[claudePath])
	}
	if oc.opens[zeroPath] != 2 {
		t.Errorf("zero mtime synthetic file opens = %d, want 2 (must bypass cache)", oc.opens[zeroPath])
	}

	delete(fsys, claudePath)
	// Two scans without claudePath must prune its cache entry.
	_, _, _ = l.Agents(context.Background())
	_, _, _ = l.Agents(context.Background())
	l.transcriptMu.RLock()
	_, exists := l.transcripts[transcriptKey{harness: core.HarnessClaude, name: claudePath}]
	l.transcriptMu.RUnlock()
	if exists {
		t.Fatalf("removed file %s was not pruned from transcript cache", claudePath)
	}
}

func TestHeadAndTailLinesLargeFileReadsHeadAndTailInOneOpen(t *testing.T) {
	head := `{"type":"session_meta","payload":{"id":"sess-large","cwd":"/work/large","git":{"branch":"main"}}}` + "\n"
	middle := strings.Repeat(`{"type":"event_msg","payload":{"type":"note","message":"`+strings.Repeat("x", 900)+`"}}`+"\n", 800)
	tail := `{"type":"event_msg","payload":{"type":"user_message","message":"final large task"}}` + "\n"
	fsys := fstest.MapFS{"codex.jsonl": file(head+middle+tail, time.Second)}
	oc := openCounter{MapFS: fsys, mu: &sync.Mutex{}, opens: map[string]int{}}

	s, ok := readCodex(oc, fileRef{name: "codex.jsonl"}, &budget{left: scanBudget})
	if !ok {
		t.Fatal("readCodex returned ok=false on large file")
	}
	if oc.opens["codex.jsonl"] != 1 {
		t.Errorf("large codex file opened %d times, want 1", oc.opens["codex.jsonl"])
	}
	if s.ID != "sess-large" || s.Cwd != "/work/large" || s.Branch != "main" || s.Task != "final large task" {
		t.Fatalf("unexpected large codex session: %+v", s)
	}
}

func TestEncodeClaudeDirMatchesNonAlnumReplacement(t *testing.T) {
	cases := map[string]string{
		"/work/orchard":       "-work-orchard",
		"/home/u/a.b_c-1/x y": "-home-u-a-b-c-1-x-y",
		"Plain123":            "Plain123",
		"/café/naïve":         "-caf--na-ve",
	}
	for in, want := range cases {
		if got := encodeClaudeDir(in); got != want {
			t.Errorf("encodeClaudeDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLocalAgentsConcurrentCacheAccessIsRaceFree(t *testing.T) {
	fsys := fstest.MapFS{
		"home/u/.claude/projects/-work-orchard/a.jsonl": file(fixture(t, "claude-working.jsonl"), 10*time.Second),
	}
	procs := []Proc{{PID: 100, PPID: 1, Name: "claude", Cwd: "/work/orchard", StartUnix: now.Add(-time.Hour).Unix()}}
	l := newLocal(fsys, procs, nil, []Pane{{PID: 1, ID: "%1", Target: "main:0.0"}})

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				got, _, err := l.Agents(context.Background())
				if err != nil || len(got) != 1 || got[0].SessionID != "sess-claude-3" {
					t.Errorf("concurrent Agents() = (%+v, %v)", got, err)
				}
			}
		}()
	}
	wg.Wait()
}
