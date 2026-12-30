package agents

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Gemini rewrites a message when its tool results arrive. Past the turn cap that used to index a trimmed slice
// and panic, which took the whole native feed with it.
func TestGeminiRewrittenMessagePastTheTurnCap(t *testing.T) {
	var lines [][]byte
	for i := range 250 {
		lines = append(lines, fmt.Appendf(nil, `{"type":"gemini","id":"m%d","tokens":{"input":10,"output":%d}}`, i, i))
	}
	lines = append(lines, []byte(`{"type":"gemini","id":"m249","tokens":{"input":10,"output":999}}`))
	s := parseGemini(nil, lines)
	if n := len(s.Turns); n == 0 || n >= 250 || s.Turns[n-1] != 1009 {
		t.Fatalf("%d turns, last %v", n, s.Turns[max(0, n-1):])
	}
}

// A newer process with no transcript yet must not take the session an older one resumed by id.
func TestAResumedSessionStaysWithTheProcessThatNamesIt(t *testing.T) {
	now := time.Now()
	const id, cwd = "11111111-1111-1111-1111-111111111111", "/w/p"
	fsys := fstest.MapFS{"home/u/.claude/projects/" + encodeClaudeDir(cwd) + "/" + id + ".jsonl": {ModTime: now,
		Data: []byte(`{"type":"user","sessionId":"` + id + `","cwd":"/w/p","message":{"content":"resumed work"}}` + "\n")}}
	l := newLocal(fsys, []Proc{
		{PID: 100, Name: "claude", Args: []string{"claude", "--resume", id}, Cwd: cwd, StartUnix: now.Unix() - 3600},
		{PID: 200, Name: "claude", Args: []string{"claude"}, Cwd: cwd, StartUnix: now.Unix() - 60},
	}, nil, nil)
	got, _, err := l.Agents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sessions := map[int]string{}
	for _, a := range got {
		sessions[a.PID] = a.SessionID
	}
	if sessions[100] != id || sessions[200] != "" {
		t.Fatalf("sessions by pid: %v", sessions)
	}
}

// openCounter counts how often each file is opened.
type openCounter struct {
	fstest.MapFS
	mu    *sync.Mutex
	opens map[string]int
}

func (o openCounter) Open(name string) (fs.File, error) {
	o.mu.Lock()
	o.opens[name]++
	o.mu.Unlock()
	return o.MapFS.Open(name)
}

// A Claude session file is read once per scan. It used to be read again as "recently finished", so busy folders
// used up the file limit and the sessions of other running agents were never looked at.
func TestAClaudeSessionFileIsReadOnceSoOthersAreNotStarved(t *testing.T) {
	fsys := fstest.MapFS{}
	var procs []Proc
	put := func(name, id, cwd string) {
		fsys[name] = &fstest.MapFile{ModTime: now.Add(-time.Minute),
			Data: []byte(`{"type":"user","sessionId":"` + id + `","cwd":"` + cwd + `","message":{"content":"work"}}` + "\n")}
	}
	for d := range 6 { // 6 folders of 8 recent files: 48 of the 64 files one scan may read
		cwd := fmt.Sprintf("/w/p%d", d)
		procs = append(procs, Proc{PID: 100 + d, Name: "claude", Args: []string{"claude"}, Cwd: cwd, StartUnix: now.Unix() - 3600})
		for i := range 8 {
			id := fmt.Sprintf("s%d-%d", d, i)
			put("home/u/.claude/projects/"+encodeClaudeDir(cwd)+"/"+id+".jsonl", id, cwd)
		}
	}
	put("home/u/.claude/projects/-w-ended/ended.jsonl", "ended", "/w/ended")
	fsys["home/u/.claude/projects/-w-ended/ended.jsonl"].ModTime = now.Add(-2 * time.Minute) // older than the others
	o := openCounter{fsys, &sync.Mutex{}, map[string]int{}}
	l := newLocal(fsys, procs, nil, nil)
	l.o.FS = o
	got, _, err := l.Agents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range got {
		found = found || a.SessionID == "ended"
	}
	if !found {
		t.Error("a session that just ended was starved by files read twice")
	}
	first := "home/u/.claude/projects/" + encodeClaudeDir("/w/p0") + "/s0-0.jsonl"
	if a, b := o.opens[first], o.opens["home/u/.claude/projects/-w-ended/ended.jsonl"]; a != b {
		t.Errorf("a file both passes want was opened %d times, one only the second wants %d", a, b)
	}
}

// A refresh that is cancelled while git runs says nothing about the folder: the next refresh asks again instead
// of showing unknown counts until the reuse window ends.
func TestACancelledGitCountIsNotRemembered(t *testing.T) {
	const cwd = "/w/p"
	fsys := fstest.MapFS{path.Join(strings.TrimPrefix(cwd, "/"), ".git/HEAD"): {Data: []byte("ref: refs/heads/main\n")}}
	l := newLocal(fsys, []Proc{{PID: 100, Name: "claude", Args: []string{"claude"}, Cwd: cwd, StartUnix: now.Unix() - 60}}, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	l.o.Dirty = func(c context.Context, _ string) (core.AgentGit, bool) {
		if calls.Add(1) == 1 {
			cancel() // the caller leaves while git is running
			return core.AgentGit{}, false
		}
		return core.AgentGit{Modified: 2}, true
	}
	_, _, _ = l.Agents(ctx)
	got, _, err := l.Agents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a := byPID(got, 100); calls.Load() != 2 || a.Git == nil || a.Git.Modified != 2 {
		t.Fatalf("after a cancelled count: %d git reads, %+v", calls.Load(), a.Git)
	}
}

// A table with only the actual cost still has a cost.
func TestHermesActualCostWithoutAnEstimateColumn(t *testing.T) {
	p := makeHermesDB(t, `CREATE TABLE sessions (id TEXT, cwd TEXT, started_at REAL, actual_cost_usd REAL)`,
		`INSERT INTO sessions VALUES ('a','/work/x',`+secs(time.Minute)+`,0.25)`)
	rows, err := readHermesDB(context.Background(), p, now.Add(-time.Hour), 5)
	if err != nil || len(rows) != 1 || rows[0].Cost == nil || *rows[0].Cost != 0.25 {
		t.Fatalf("%v %+v", err, rows)
	}
}

// A submodule (or --separate-git-dir checkout) has a ".git" file too, but it is the repository, not a linked worktree.
func TestSubmoduleIsNotReportedAsAWorktree(t *testing.T) {
	fsys := fstest.MapFS{
		"home/u/proj/sub/.git":              {Data: []byte("gitdir: ../.git/modules/sub\n")},
		"home/u/proj/.git/modules/sub/HEAD": {Data: []byte("ref: refs/heads/main\n")},
	}
	repo, branch, wt := gitInfo(fsys, "/home/u/proj/sub")
	if wt != "" || repo != "sub" || branch != "main" {
		t.Fatalf("repo %q branch %q worktree %q, want sub main and no worktree", repo, branch, wt)
	}
}

// When the newest record is longer than the tail window the cut leaves nothing: that is no complete line, not
// one empty line that reads as a session with nothing in it.
func TestTailLinesWithARecordLongerThanTheWindowHasNoLines(t *testing.T) {
	big := append([]byte(`{"type":"user","message":"`), make([]byte, tailBytes+1000)...)
	for i := 26; i < len(big); i++ {
		big[i] = 'x'
	}
	big = append(big, []byte("\"}\n")...)
	fsys := fstest.MapFS{"s.jsonl": {Data: append([]byte("{\"type\":\"user\"}\n"), big...)}}
	lines, _, err := tailLines(fsys, "s.jsonl", &budget{left: scanBudget})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 0 {
		t.Fatalf("got %d lines (first %q), want none", len(lines), lines[0])
	}
}

// esc in Claude Code ends the turn: the agent waits for a person's next prompt, it is neither working nor asking
// for a permission. The prompt before it stays the task.
func TestAnInterruptedClaudeTurnIsDone(t *testing.T) {
	const prompt = `{"type":"user","message":{"content":"tally the pears"}}`
	const tool = `{"type":"assistant","message":{"content":[{"type":"tool_use"}]}}`
	const stop = `{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`
	for name, recs := range map[string][]string{
		"while answering":        {prompt, stop},
		"during a tool":          {prompt, tool, `{"type":"user","message":{"content":[{"type":"tool_result"}]}}`, `{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`},
		"with the tool's result": {prompt, tool, `{"type":"user","message":{"content":[{"type":"tool_result"},{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`},
		"plain text":             {prompt, `{"type":"user","message":{"content":"[Request interrupted by user]"}}`},
	} {
		var lines [][]byte
		for _, r := range recs {
			lines = append(lines, []byte(r))
		}
		if s := parseClaude(lines); s.End != endDone || s.Task != "tally the pears" {
			t.Errorf("%s: end %d, task %q; want done (%d) and the prompt", name, s.End, s.Task, endDone)
		}
	}
	if s := parseClaude([][]byte{[]byte(prompt), []byte(stop), []byte(`{"type":"user","message":{"content":"now the plums"}}`)}); s.End != endPrompt || s.Task != "now the plums" {
		t.Errorf("a prompt after the interrupt: %+v", s)
	}
}
