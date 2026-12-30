package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"path"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Qwen Code (QwenLM/qwen-code, packages/core: config/storage.ts, utils/paths.ts and
// services/chatRecordingService.ts) writes one JSONL file per session to
// ~/.qwen/projects/<directory>/chats/<session id>.jsonl, where <directory> is the project root with every
// character that is not a letter or digit turned into "-" (the same rule as Claude Code's folders). Each line is
// a record, {uuid, sessionId, timestamp, type: "user" | "assistant" | "tool_result" | "system", subtype,
// cwd, gitBranch, message: {role, parts}, usageMetadata, model, contextWindowSize, isSidechain}; "system"
// records and records with a subtype are bookkeeping, not conversation. usageMetadata is the Gemini API's
// (promptTokenCount, candidatesTokenCount, cachedContentTokenCount, thoughtsTokenCount). The sidecar
// <id>.runtime.json is not read. A folder moved by QWEN_HOME or QWEN_RUNTIME_DIR is not looked at.

type qwenLine struct {
	Type        string `json:"type"`
	Subtype     string `json:"subtype"`
	SessionID   string `json:"sessionId"`
	Cwd         string `json:"cwd"`
	GitBranch   string `json:"gitBranch"`
	IsSidechain bool   `json:"isSidechain"`
	Model       string `json:"model"`
	Window      int64  `json:"contextWindowSize"`
	Message     *struct {
		Parts []struct {
			Text         string          `json:"text"`
			Thought      bool            `json:"thought"`
			FunctionCall json.RawMessage `json:"functionCall"`
		} `json:"parts"`
	} `json:"message"`
	Usage *struct {
		Prompt   int64 `json:"promptTokenCount"`
		Output   int64 `json:"candidatesTokenCount"`
		Cached   int64 `json:"cachedContentTokenCount"`
		Thoughts int64 `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

func parseQwen(lines [][]byte) session {
	var s session
	for _, raw := range lines {
		var l qwenLine
		if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &l) != nil || l.IsSidechain {
			continue
		}
		if l.SessionID != "" {
			s.ID = l.SessionID
		}
		if l.Cwd != "" {
			s.Cwd = l.Cwd
		}
		if l.GitBranch != "" {
			s.Branch = l.GitBranch
		}
		if l.Subtype != "" {
			continue
		}
		switch l.Type {
		case "user":
			var texts []string
			if l.Message != nil {
				for _, p := range l.Message.Parts {
					if p.Text != "" && !p.Thought {
						texts = append(texts, p.Text)
					}
				}
			}
			if text := strings.Join(texts, " "); !systemish(text) {
				s.End, s.Task = endPrompt, strings.TrimSpace(text)
			}
		case "tool_result":
			s.End = endToolResult
		case "assistant":
			if l.Model != "" {
				s.Model = l.Model
			}
			if w := l.Window; w > 0 && w <= core.MaxTokenCount {
				s.Window = &w
			}
			if u := l.Usage; u != nil && tok(u.Prompt)+tok(u.Output) > 0 {
				ctx := tok(u.Prompt)
				s.Context = &ctx
				s.push(max(0, tok(u.Prompt)-tok(u.Cached)) + tok(u.Output) + tok(u.Thoughts))
			}
			s.End = endDone
			if l.Message != nil && len(l.Message.Parts) > 0 && len(l.Message.Parts[len(l.Message.Parts)-1].FunctionCall) > 0 {
				s.End = endToolUse
			}
		}
	}
	return s
}

func readQwen(fsys fs.FS, f fileRef, b *budget) (session, bool) {
	lines, mod, err := tailLines(fsys, f.name, b)
	if err != nil || len(lines) == 0 {
		return session{}, false
	}
	s := parseQwen(lines)
	s.ModTime = mod
	if s.ID == "" {
		s.ID = strings.TrimSuffix(path.Base(f.name), ".jsonl")
	}
	return s, true
}

// qwenSessionsFor reads, for each directory a Qwen Code process runs in, the newest session files of that
// directory's project folder.
func (l *Local) qwenSessionsFor(ctx context.Context, sc *scan, aps []agentProc, gen uint64) map[string][]session {
	out := map[string][]session{}
	if l.o.FS == nil {
		return out
	}
	root := l.qwenProjects()
	if _, err := fs.Stat(l.o.FS, root); err != nil {
		return out
	}
	sc.dirs = append(sc.dirs, "Qwen Code")
	b, n := &budget{left: harnessScanBytes}, 0
	for _, p := range aps {
		if p.Harness != core.HarnessQwen || !path.IsAbs(p.Cwd) || out[p.Cwd] != nil {
			continue
		}
		out[p.Cwd] = []session{}
		for _, f := range newest(l.o.FS, path.Join(root, encodeClaudeDir(p.Cwd), "chats"), 4) {
			if n >= maxHarnessFiles || ctx.Err() != nil {
				break
			}
			n++
			sc.sessionFiles++
			if s, ok := l.readCachedSession(ctx, core.HarnessQwen, f, gen, func() (session, bool) {
				return readQwen(l.o.FS, f, b)
			}); ok {
				s.Cwd = p.Cwd
				out[p.Cwd] = append(out[p.Cwd], s)
			}
		}
	}
	return out
}
