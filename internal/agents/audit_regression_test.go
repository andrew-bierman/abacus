package agents

import (
	"context"
	"fmt"
	"testing"
	"testing/fstest"
	"time"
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
