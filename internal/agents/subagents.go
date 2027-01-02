package agents

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	subagentTailBytes = 128 << 10
	subagentBudget    = 8 << 20 // all background agents of one session together
	maxSubagents      = 32
	// subagentQuiet is how long a background agent may write nothing and still count as running: a long
	// test run writes nothing until it ends, and a session that was killed never writes its last record.
	subagentQuiet = 30 * time.Minute
)

// claudeSubagents are the background agents a Claude Code session is running now. Each has a transcript
// beside the session's own, and a small file with the name it was given; a finished one ends its turn.
func (l *Local) claudeSubagents(cwd, session string, now time.Time) []core.Subagent {
	if l.o.FS == nil || strings.ContainsAny(session, `/\`) {
		return nil
	}
	dir := path.Join(l.claudeProjects(), encodeClaudeDir(cwd), session, "subagents")
	b := &budget{left: subagentBudget}
	var out []core.Subagent
	for _, f := range newest(l.o.FS, dir, maxSubagents) {
		if now.Sub(f.mod) > subagentQuiet || !strings.HasSuffix(f.name, ".jsonl") {
			continue
		}
		lines, mod, err := tailLinesOf(l.o.FS, f.name, subagentTailBytes, b)
		if err != nil || subagentDone(lines) {
			continue
		}
		var meta struct {
			Description string `json:"description"`
			AgentType   string `json:"agentType"`
		}
		if raw, err := fs.ReadFile(l.o.FS, strings.TrimSuffix(f.name, ".jsonl")+".meta.json"); err == nil {
			_ = json.Unmarshal(raw, &meta)
		}
		name := meta.Description
		if name == "" {
			name = meta.AgentType
		}
		if name == "" {
			name = "background agent"
		}
		out = append(out, core.Subagent{Name: core.Sanitize(name), State: "working", Started: iso(l.firstRecord(f.name)), LastActivity: iso(mod)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Started < out[j].Started })
	return out
}

// subagentDone is whether the last message is the agent's closing answer. A tail with no message in it
// (one very long record) belongs to an agent still at work.
func subagentDone(lines [][]byte) bool {
	for i := len(lines) - 1; i >= 0; i-- {
		var l struct {
			Type       string `json:"type"`
			IsAPIError bool   `json:"isApiErrorMessage"`
			Message    struct {
				StopReason string `json:"stop_reason"`
			} `json:"message"`
		}
		if json.Unmarshal(lines[i], &l) != nil || (l.Type != "user" && l.Type != "assistant") {
			continue
		}
		return l.Type == "assistant" && (l.IsAPIError || l.Message.StopReason == "end_turn" || l.Message.StopReason == "stop_sequence")
	}
	return false
}

// firstRecord is when a transcript began; zero when its first line cannot be read.
func (l *Local) firstRecord(name string) time.Time {
	ra, size, _, err := openAt(l.o.FS, name)
	if err != nil {
		return time.Time{}
	}
	defer ra.Close()
	buf := make([]byte, min(size, headBytes))
	n, _ := ra.ReadAt(buf, 0)
	line, _, _ := bytes.Cut(buf[:n], []byte("\n"))
	var rec struct {
		Timestamp time.Time `json:"timestamp"`
	}
	_ = json.Unmarshal(line, &rec)
	return rec.Timestamp
}
