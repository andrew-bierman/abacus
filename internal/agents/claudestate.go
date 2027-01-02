package agents

import (
	"encoding/json"
	"io/fs"
	"path"
	"strconv"

	"github.com/andrew-bierman/abacus/internal/core"
)

// claudeState is what Claude Code says about a session it runs, in ~/.claude/sessions/PID.json. Only
// these fields of the file are read.
type claudeState struct {
	SessionID  string `json:"sessionId"`
	Status     string `json:"status"`     // busy, shell (a command is running), idle, waiting
	WaitingFor string `json:"waitingFor"` // "permission prompt" or "input needed", while waiting
	StartedAt  int64  `json:"startedAt"`  // milliseconds
}

const maxClaudeState = 64 << 10

// claudeStateOf reads a process's own state file. Versions of Claude Code before it have none, and a file
// older than the process was left behind by another one that had the same pid.
func (l *Local) claudeStateOf(p agentProc) (claudeState, bool) {
	var s claudeState
	if l.o.FS == nil || p.Harness != core.HarnessClaude || p.PID <= 0 {
		return s, false
	}
	name := rel(path.Join(l.o.Home, ".claude", "sessions", strconv.Itoa(p.PID)+".json"))
	if fi, err := fs.Stat(l.o.FS, name); err != nil || !fi.Mode().IsRegular() || fi.Size() > maxClaudeState {
		return s, false
	}
	b, err := fs.ReadFile(l.o.FS, name)
	if err != nil || json.Unmarshal(b, &s) != nil || s.StartedAt/1000 < p.StartUnix-2 {
		return claudeState{}, false
	}
	return s, true
}

// apply puts Claude Code's own word above what its transcript suggests. A status it does not know
// changes nothing.
func (s claudeState) apply(a *core.Agent) {
	switch s.Status {
	case "busy", "shell":
		a.State = core.AgentRunning
	case "idle":
		a.State = core.AgentIdle
	case "waiting":
		a.State, a.WaitingFor = core.AgentWaiting, s.WaitingFor
		if a.WaitingFor == "" {
			a.WaitingFor = "input needed"
		}
	default:
		return
	}
	a.Source = core.EvidenceHook
}

// claudeSessionID is the session a Claude Code process says it is, or was told to resume.
func (l *Local) claudeSessionID(p agentProc) string {
	if s, ok := l.claudeStateOf(p); ok && sessionIDRE.MatchString(s.SessionID) {
		return s.SessionID
	}
	return resumeID(p.Args)
}
