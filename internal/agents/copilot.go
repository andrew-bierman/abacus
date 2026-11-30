package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// GitHub Copilot CLI keeps each session in ~/.copilot/session-state/<session id>/events.jsonl (layout in the
// Copilot SDK's session-persistence docs and the CLI changelog; the CLI itself is closed source). Every line is
// a session event, {type, data, id, parentId, timestamp}; the shapes below are those of the SDK's generated
// session-events schema and its streaming-events reference. Only persisted events are in the file: the SDK
// marks assistant.usage and session.idle ephemeral, so there is no per-call usage and no idle marker, and the
// token totals appear once, in session.shutdown, which this reader does not use. So tokens, context and
// turn_tokens stay unknown. The directory comes from session.start (context.cwd) and session.context_changed.
// workspace.yaml (its format is not published) is not read. A session folder moved by COPILOT_HOME is not looked at.

type copilotLine struct {
	Type string `json:"type"`
	Data struct {
		SessionID     string `json:"sessionId"`
		SelectedModel string `json:"selectedModel"`
		Content       string `json:"content"`
		Model         string `json:"model"`
		Cwd           string `json:"cwd"`
		Branch        string `json:"branch"`
		Context       *struct {
			Cwd    string `json:"cwd"`
			Branch string `json:"branch"`
		} `json:"context"`
		ToolRequests []json.RawMessage `json:"toolRequests"`
	} `json:"data"`
}

func parseCopilot(head []byte, lines [][]byte) session {
	var s session
	apply := func(raw []byte) {
		var l copilotLine
		if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &l) != nil {
			return
		}
		d := l.Data
		switch l.Type {
		case "session.start":
			if d.SessionID != "" {
				s.ID = d.SessionID
			}
			if d.SelectedModel != "" {
				s.Model = d.SelectedModel
			}
			if d.Context != nil {
				if d.Context.Cwd != "" {
					s.Cwd = d.Context.Cwd
				}
				if d.Context.Branch != "" {
					s.Branch = d.Context.Branch
				}
			}
		case "session.context_changed":
			if d.Cwd != "" {
				s.Cwd = d.Cwd
			}
			if d.Branch != "" {
				s.Branch = d.Branch
			}
		case "user.message":
			s.End = endPrompt
			if !systemish(d.Content) {
				s.Task = strings.TrimSpace(d.Content)
			}
		case "assistant.turn_start":
			s.End = endPrompt
		case "assistant.message":
			if d.Model != "" {
				s.Model = d.Model
			}
			s.End = endDone
			if len(d.ToolRequests) > 0 {
				s.End = endToolUse
			}
		case "tool.execution_start", "permission.requested":
			s.End = endToolUse
		case "tool.execution_complete", "permission.completed":
			s.End = endToolResult
		case "assistant.turn_end", "abort", "session.shutdown":
			s.End = endDone
		case "session.error":
			s.End = endError
		}
	}
	if len(head) > 0 {
		apply(head)
	}
	for _, raw := range lines {
		apply(raw)
	}
	return s
}

func readCopilot(fsys fs.FS, f fileRef, b *budget) (session, bool) {
	head := headLine(fsys, f.name, b)
	lines, mod, err := tailLines(fsys, f.name, b)
	if err != nil {
		return session{}, false
	}
	s := parseCopilot(head, lines)
	s.ModTime = mod
	if s.Cwd == "" {
		return session{}, false
	}
	if s.ID == "" {
		s.ID = path.Base(path.Dir(f.name))
	}
	return s, true
}

// maxCopilotDirs is how many session folders (the newest by folder time) are looked into per read.
const maxCopilotDirs = 200

// copilotSessionsFor reads the newest session logs (their folder's name is the session id) and files each
// under the directory it recorded. Like Claude Code's, sessions that ended a moment ago are listed without a process.
func (l *Local) copilotSessionsFor(ctx context.Context, sc *scan, b *budget) map[string][]session {
	out := map[string][]session{}
	if l.o.FS == nil {
		return out
	}
	root := l.copilotSessions()
	ents, err := fs.ReadDir(l.o.FS, root)
	if err != nil {
		return out
	}
	sc.dirs = append(sc.dirs, "Copilot CLI")
	var dirs []fileRef
	for i, e := range ents {
		if i >= maxListed {
			break
		}
		if fi, err := e.Info(); err == nil && e.IsDir() {
			dirs = append(dirs, fileRef{path.Join(root, e.Name()), fi.ModTime()})
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].mod.After(dirs[j].mod) })
	var files []fileRef
	for _, d := range dirs[:min(len(dirs), maxCopilotDirs)] {
		name := path.Join(d.name, "events.jsonl")
		if fi, err := fs.Stat(l.o.FS, name); err == nil && fi.Mode().IsRegular() {
			files = append(files, fileRef{name, fi.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for _, f := range files[:min(len(files), 24)] {
		if sc.sessionFiles >= maxFilesParsed || ctx.Err() != nil {
			break
		}
		sc.sessionFiles++
		if s, ok := readCopilot(l.o.FS, f, b); ok {
			out[s.Cwd] = append(out[s.Cwd], s)
		}
	}
	return out
}
