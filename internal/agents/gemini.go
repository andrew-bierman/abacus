package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Gemini CLI (google-gemini/gemini-cli, packages/core: chatRecordingService.ts, chatRecordingTypes.ts,
// config/storage.ts, config/projectRegistry.ts) writes one JSONL file per session to
// ~/.gemini/tmp/<project>/chats/session-<time>-<id>.jsonl. <project> is a short slug that
// ~/.gemini/projects.json ({"projects": {"/abs/dir": "slug"}}) assigns to the directory; older installs used
// the SHA-256 of the directory instead. The first line is a header (sessionId, startTime, kind ...), each
// later line is a message ({id, type: "user" | "gemini" | "info" | "error" | ..., content, model, tokens,
// toolCalls}); a message is written again when its tokens or tool results arrive (same id), and lines
// starting "$set", "$patch" and "$rewindTo" edit earlier ones; none of them is applied here (a rewind leaves
// the state of the last message until Gemini writes the next). Subagent sessions sit one folder deeper and
// are not read. The records carry no directory, so a session is the process's own when it was found
// through the process's directory.

type geminiLine struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Session string          `json:"sessionId"`
	Content json.RawMessage `json:"content"`
	Model   string          `json:"model"`
	Tokens  *struct {
		Input  int64 `json:"input"`
		Cached int64 `json:"cached"`
		Output int64 `json:"output"`
	} `json:"tokens"`
	ToolCalls []struct {
		Status string `json:"status"`
	} `json:"toolCalls"`
}

// geminiText is the text of a message's content: a string, one part, or a list of either.
func geminiText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var one struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &one) == nil && one.Text != "" {
		return one.Text
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	var parts []string
	for _, e := range list {
		if t := geminiText(e); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

func parseGemini(head []byte, lines [][]byte) session {
	var s session
	turn := map[string]int{} // message id -> index in turns: a message is rewritten when its usage arrives
	var turns []int64        // every turn: trimmed only at the end, so the indexes above stay good
	apply := func(raw []byte) {
		var l geminiLine
		if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &l) != nil {
			return
		}
		switch l.Type {
		case "":
			if l.Session != "" && s.ID == "" { // the header
				s.ID = l.Session
			}
		case "user":
			if text := geminiText(l.Content); !systemish(text) {
				s.End, s.Task = endPrompt, strings.TrimSpace(text)
			}
		case "error":
			s.End = endError
		case "gemini":
			if l.Model != "" {
				s.Model = l.Model
			}
			s.End = endDone
			answered := false // a call that ran (or failed): the model reads its result next
			for _, c := range l.ToolCalls {
				switch c.Status {
				case "validating", "scheduled", "executing", "awaiting_approval":
					s.End = endToolUse
				case "cancelled": // the person stopped it: with nothing else answered, the turn is over
				default:
					answered = true
				}
			}
			if s.End == endDone && answered {
				s.End = endToolResult
			}
			if u := l.Tokens; u != nil && tok(u.Input)+tok(u.Output) > 0 {
				ctx := tok(u.Input) // promptTokenCount, cached content included
				s.Context = &ctx
				pt := max(0, tok(u.Input)-tok(u.Cached)) + tok(u.Output)
				if i, ok := turn[l.ID]; ok && l.ID != "" {
					turns[i] = pt
				} else {
					turn[l.ID] = len(turns)
					turns = append(turns, pt)
				}
			}
		}
	}
	if len(head) > 0 {
		apply(head)
	}
	for _, raw := range lines {
		apply(raw)
	}
	for _, n := range turns {
		s.push(n)
	}
	return s
}

func readGemini(fsys fs.FS, f fileRef, b *budget) (session, bool) {
	head, lines, mod, err := headAndTailLines(fsys, f.name, b)
	if err != nil {
		return session{}, false
	}
	s := parseGemini(head, lines)
	s.ModTime = mod
	if s.ID == "" {
		s.ID = strings.TrimSuffix(path.Base(f.name), ".jsonl")
	}
	return s, true
}

// maxRegistry bounds the project registry, read whole (a larger one is refused, never cut).
const maxRegistry = 1 << 20

var geminiSlugRE = regexp.MustCompile(`^[a-z0-9-]{1,128}$`)

func parseGeminiRegistry(registry []byte) map[string]string {
	var reg struct {
		Projects map[string]string `json:"projects"`
	}
	if json.Unmarshal(registry, &reg) != nil {
		return nil
	}
	return reg.Projects
}

func geminiProjectDirsFromMap(projects map[string]string, cwd string) []string {
	var out []string
	if slug := projects[cwd]; geminiSlugRE.MatchString(slug) {
		out = append(out, slug)
	}
	sum := sha256.Sum256([]byte(cwd))
	return append(out, hex.EncodeToString(sum[:]))
}

// geminiProjectDirs are the project folders (under ~/.gemini/tmp) that may hold a directory's sessions: the
// registered slug, then the legacy SHA-256 folder. A slug that is not the plain shape Gemini itself enforces
// is ignored, so a registry cannot point a read elsewhere.
func geminiProjectDirs(registry []byte, cwd string) []string {
	return geminiProjectDirsFromMap(parseGeminiRegistry(registry), cwd)
}

// geminiSessionsFor reads, for each directory a Gemini CLI process runs in, the newest session files of that
// directory's project folder.
func (l *Local) geminiSessionsFor(ctx context.Context, sc *scan, aps []agentProc, gen uint64) map[string][]session {
	out := map[string][]session{}
	if l.o.FS == nil {
		return out
	}
	tmp := path.Join(l.geminiDir(), "tmp")
	if _, err := fs.Stat(l.o.FS, tmp); err != nil {
		return out
	}
	sc.dirs = append(sc.dirs, "Gemini CLI")
	b, n := &budget{left: harnessScanBytes}, 0
	registry, _ := readBounded(l.o.FS, path.Join(l.geminiDir(), "projects.json"), maxRegistry)
	projects := parseGeminiRegistry(registry)
	for _, p := range aps {
		if p.Harness != core.HarnessGemini || !path.IsAbs(p.Cwd) || out[p.Cwd] != nil {
			continue
		}
		out[p.Cwd] = []session{}
		for _, project := range geminiProjectDirsFromMap(projects, p.Cwd) {
			files := newestMatching(l.o.FS, path.Join(tmp, project, "chats"), 4, func(name string) bool { return strings.HasPrefix(name, "session-") })
			for _, f := range files {
				if n >= maxHarnessFiles || ctx.Err() != nil {
					break
				}
				n++
				sc.sessionFiles++
				if s, ok := l.readCachedSession(ctx, core.HarnessGemini, f, gen, func() (session, bool) {
					return readGemini(l.o.FS, f, b)
				}); ok {
					s.Cwd = p.Cwd
					out[p.Cwd] = append(out[p.Cwd], s)
				}
			}
			if len(out[p.Cwd]) > 0 {
				break
			}
		}
	}
	return out
}
