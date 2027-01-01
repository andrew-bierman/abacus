package agents

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Limits on what a scan reads. Session files grow without bound, so only the tail of each (and
// the head of a Codex file, where its metadata line is) is ever read, and one scan stops at a
// total budget however many files there are.
const (
	tailBytes      = 512 << 10
	headBytes      = 128 << 10
	scanBudget     = 24 << 20 // all files of one scan together
	maxFilesParsed = 64
	maxListed      = 5000 // directory entries looked at in one scan
	// The harnesses added later each have their own file count and byte budget, so one harness with a lot of
	// history cannot use up what the others may read.
	maxHarnessFiles  = 24
	harnessScanBytes = 8 << 20
)

// endKind is what the last meaningful record of a session says happened last.
type endKind int

const (
	endNone       endKind = iota
	endPrompt             // a person's prompt: the model should be working on it
	endToolResult         // a tool answered: the model should be working on it
	endToolUse            // the model asked for a tool: running it, or waiting for a permission
	endDone               // the model finished its turn
	endError              // an API error ended the turn
)

// session is what a transcript's tail says. Zero Tokens means unknown (nil), never zero.
type session struct {
	ID, Cwd, Model, Task, Branch string
	Name                         string // the title the harness or the person gave the session
	Tokens                       *int64
	End                          endKind
	ModTime                      time.Time
	// Context is what the last model call read in, and Window the model's limit when the file says
	// it; Turns is one point per model response in the part of the file that was read (cache reads
	// left out); Quota is the account rate limit the file recorded last. All are nil/empty when the
	// harness does not write them.
	Context, Window *int64
	Turns           []int64
	Quota           *quotaRead
	Cost            *float64
}

// tok clamps a token figure from a file we do not control into 0..core.MaxTokenCount, so no sum of a few
// of them can overflow.
func tok(v int64) int64 { return max(0, min(v, core.MaxTokenCount)) }

// maxTurns bounds what one read keeps of the per-turn series (core keeps the newest 120 anyway).
const maxTurns = 200

// push appends one per-turn point, dropping the oldest past the bound.
func (s *session) push(v int64) {
	s.Turns = append(s.Turns, v)
	if len(s.Turns) > maxTurns {
		s.Turns = s.Turns[len(s.Turns)-maxTurns:]
	}
}

// reader is a file the scan can read the head and tail of.
type reader interface {
	io.ReaderAt
	io.Closer
}

func openAt(fsys fs.FS, name string) (reader, int64, time.Time, error) {
	f, fi, err := openRegular(fsys, name)
	if err != nil {
		return nil, 0, time.Time{}, err
	}
	ra, ok := f.(reader)
	if !ok {
		f.Close()
		return nil, 0, time.Time{}, fs.ErrInvalid
	}
	return ra, fi.Size(), fi.ModTime(), nil
}

type budget struct{ left int64 }

func (b *budget) take(n int64) bool {
	if n > b.left {
		return false
	}
	b.left -= n
	return true
}

// tailLines returns the complete lines in the last tailBytes of a file.
func tailLines(fsys fs.FS, name string, b *budget) ([][]byte, time.Time, error) {
	return tailLinesOf(fsys, name, tailBytes, b)
}

func tailLinesOf(fsys fs.FS, name string, window int64, b *budget) ([][]byte, time.Time, error) {
	ra, size, mod, err := openAt(fsys, name)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer ra.Close()
	n := min(size, window)
	if !b.take(n) {
		return nil, mod, fs.ErrInvalid
	}
	buf := make([]byte, n)
	got, err := ra.ReadAt(buf, size-n)
	if err != nil && err != io.EOF {
		return nil, mod, err
	}
	buf = buf[:got]
	if size > n { // the first line is cut
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
			if len(bytes.TrimSpace(buf)) == 0 { // the last record is longer than the window: no complete line
				return nil, mod, nil
			}
		} else {
			return nil, mod, nil
		}
	}
	return bytes.Split(buf, []byte("\n")), mod, nil
}

// headAndTailLines opens name once and returns its first line (when the file is larger than the
// tail window and line 0 fits in headBytes) plus the complete lines in the last tailBytes. When
// the whole file fits in tailBytes, line 0 is already the first entry of lines so head is nil and
// only one read is performed.
func headAndTailLines(fsys fs.FS, name string, b *budget) ([]byte, [][]byte, time.Time, error) {
	ra, size, mod, err := openAt(fsys, name)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	defer ra.Close()
	if size <= tailBytes {
		if !b.take(size) {
			return nil, nil, mod, fs.ErrInvalid
		}
		buf := make([]byte, size)
		got, err := ra.ReadAt(buf, 0)
		if err != nil && err != io.EOF {
			return nil, nil, mod, err
		}
		return nil, bytes.Split(buf[:got], []byte("\n")), mod, nil
	}
	var head []byte
	hn := min(size, headBytes)
	if b.take(hn) {
		hbuf := make([]byte, hn)
		got, _ := ra.ReadAt(hbuf, 0)
		hbuf = hbuf[:got]
		if i := bytes.IndexByte(hbuf, '\n'); i >= 0 {
			head = hbuf[:i]
		}
	}
	tn := int64(tailBytes)
	if !b.take(tn) {
		return nil, nil, mod, fs.ErrInvalid
	}
	buf := make([]byte, tn)
	got, err := ra.ReadAt(buf, size-tn)
	if err != nil && err != io.EOF {
		return nil, nil, mod, err
	}
	buf = buf[:got]
	if i := bytes.IndexByte(buf, '\n'); i >= 0 {
		buf = buf[i+1:]
		if len(bytes.TrimSpace(buf)) == 0 {
			return head, nil, mod, nil
		}
	} else {
		return head, nil, mod, nil
	}
	return head, bytes.Split(buf, []byte("\n")), mod, nil
}

// ---- Claude Code ----

type claudeLine struct {
	Type        string `json:"type"`
	Cwd         string `json:"cwd"`
	SessionID   string `json:"sessionId"`
	GitBranch   string `json:"gitBranch"`
	IsSidechain bool   `json:"isSidechain"`
	IsMeta      bool   `json:"isMeta"`
	IsAPIError  bool   `json:"isApiErrorMessage"`
	AITitle     string `json:"aiTitle"`
	CustomTitle string `json:"customTitle"`
	Message     struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *struct {
			Input       int64 `json:"input_tokens"`
			Output      int64 `json:"output_tokens"`
			CacheRead   int64 `json:"cache_read_input_tokens"`
			CacheCreate int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

type block struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// blocksOf reads message content that is a string or a list of blocks.
func blocksOf(raw json.RawMessage) []block {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []block{{Type: "text", Text: s}}
	}
	var bs []block
	_ = json.Unmarshal(raw, &bs)
	return bs
}

// systemish is a prompt a person did not type (a slash command echo, a caveat, a reminder).
func systemish(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" || strings.HasPrefix(s, "<") || strings.HasPrefix(s, "Caveat:") || strings.HasPrefix(s, interrupted)
}

// interrupted starts the record Claude Code writes when a person stops it ("... by user]", "... by user for tool use]").
const interrupted = "[Request interrupted"

func parseClaude(lines [][]byte) session {
	var s session
	custom := ""
	lastMsg := "" // Claude writes one line per content block of a response, each repeating its usage
	for _, raw := range lines {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var l claudeLine
		if json.Unmarshal(raw, &l) != nil {
			continue
		}
		if l.SessionID != "" {
			s.ID = l.SessionID
		}
		if l.Cwd != "" && !l.IsSidechain {
			s.Cwd = l.Cwd
		}
		if l.GitBranch != "" && !l.IsSidechain {
			s.Branch = l.GitBranch
		}
		switch l.Type { // a title the person gave outranks the generated one
		case "custom-title":
			custom = l.CustomTitle
		case "ai-title":
			s.Name = l.AITitle
		}
		if l.IsSidechain || (l.Type != "user" && l.Type != "assistant") {
			continue
		}
		bs := blocksOf(l.Message.Content)
		switch l.Type {
		case "user":
			if l.IsMeta {
				continue
			}
			tool, stopped := false, false
			var tb strings.Builder
			for _, b := range bs {
				switch b.Type {
				case "tool_result":
					tool = true
				case "text":
					stopped = stopped || strings.HasPrefix(b.Text, interrupted)
					tb.WriteString(b.Text)
					tb.WriteByte(' ')
				}
			}
			text := tb.String()
			switch {
			case stopped: // esc ended the turn, whatever else the record answers: the next prompt is a person's
				s.End = endDone
			case tool:
				s.End = endToolResult
			case !systemish(text):
				s.End, s.Task = endPrompt, strings.TrimSpace(text)
			}
		case "assistant":
			if m := l.Message.Model; m != "" && !strings.HasPrefix(m, "<") {
				s.Model = m
			}
			if u := l.Message.Usage; u != nil && tok(u.Input)+tok(u.Output)+tok(u.CacheRead)+tok(u.CacheCreate) > 0 {
				ctx := tok(u.Input) + tok(u.CacheRead) + tok(u.CacheCreate)
				s.Context = &ctx
				pt := tok(u.Input) + tok(u.Output) + tok(u.CacheCreate)
				if l.Message.ID != "" && l.Message.ID == lastMsg && len(s.Turns) > 0 {
					s.Turns[len(s.Turns)-1] = pt
				} else {
					s.push(pt)
				}
				lastMsg = l.Message.ID
			}
			switch {
			case l.IsAPIError:
				s.End = endError
			case len(bs) > 0 && bs[len(bs)-1].Type == "tool_use":
				s.End = endToolUse
			default:
				s.End = endDone
			}
		}
	}
	if custom != "" {
		s.Name = custom
	}
	return s
}

// ---- Codex ----

type codexLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Payload   struct {
		Type    string `json:"type"`
		ID      string `json:"id"`
		Cwd     string `json:"cwd"`
		Model   string `json:"model"`
		Message string `json:"message"`
		Role    string `json:"role"`
		Git     struct {
			Branch string `json:"branch"`
		} `json:"git"`
		Info struct {
			Total struct {
				Total *int64 `json:"total_tokens"`
			} `json:"total_token_usage"`
			Last struct {
				Input  int64 `json:"input_tokens"`
				Cached int64 `json:"cached_input_tokens"`
				Output int64 `json:"output_tokens"`
			} `json:"last_token_usage"`
			Window int64 `json:"model_context_window"`
		} `json:"info"`
		RateLimits *codexLimits `json:"rate_limits"`
	} `json:"payload"`
}

func parseCodex(head []byte, lines [][]byte) session {
	var s session
	var prevTotal *int64 // Codex repeats a token_count; only a changed total is a new response
	apply := func(raw []byte) {
		var l codexLine
		if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &l) != nil {
			return
		}
		p := l.Payload
		switch l.Type {
		case "session_meta":
			s.ID, s.Cwd, s.Branch = p.ID, p.Cwd, p.Git.Branch
		case "turn_context":
			if p.Cwd != "" {
				s.Cwd = p.Cwd
			}
			if p.Model != "" {
				s.Model = p.Model
			}
		case "event_msg":
			switch p.Type {
			case "user_message":
				s.End = endPrompt
				if !systemish(p.Message) {
					s.Task = p.Message
				}
			case "task_started":
				s.End = endPrompt
			case "task_complete", "turn_complete", "turn_aborted":
				s.End = endDone
			case "error":
				s.End = endError
			case "token_count":
				t := p.Info.Total.Total
				if t != nil {
					s.Tokens = t
				}
				if w := p.Info.Window; w > 0 && w <= core.MaxTokenCount {
					s.Window = &w
				}
				// Compaction writes a token_count whose last usage is zero: a marker, not a response.
				if u := p.Info.Last; tok(u.Input)+tok(u.Output) > 0 {
					ctx := tok(u.Input)
					s.Context = &ctx
					if t == nil || prevTotal == nil || *t != *prevTotal {
						s.push(max(0, tok(u.Input)-tok(u.Cached)) + tok(u.Output))
					}
				}
				if t != nil {
					prevTotal = t
				}
				if q, ok := p.RateLimits.read(l.Timestamp); ok {
					s.Quota = &q
				}
			}
		case "response_item":
			switch {
			case p.Type == "function_call" || p.Type == "custom_tool_call":
				s.End = endToolUse
			case strings.HasSuffix(p.Type, "_call_output"):
				s.End = endToolResult
			}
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

// ---- reading both ----

// encodeClaudeDir is how Claude Code names a project's folder: every character that is not a
// letter or digit becomes "-".
func encodeClaudeDir(cwd string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, cwd)
}

type fileRef struct {
	name      string
	mod       time.Time
	size      int64
	isRegular bool
}

// newest lists the .jsonl files directly in dir, newest first, at most n.
func newest(fsys fs.FS, dir string, n int) []fileRef { return newestMatching(fsys, dir, n, nil) }

// newestMatching is newest among the files whose name match accepts (nil accepts all): the filter comes before
// the cut, so files of another kind cannot push the wanted ones out of the window.
func newestMatching(fsys fs.FS, dir string, n int, match func(name string) bool) []fileRef {
	ents, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil
	}
	var out []fileRef
	for i, e := range ents {
		if i >= maxListed {
			break
		}
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") || (match != nil && !match(e.Name())) {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, fileRef{
				name:      path.Join(dir, e.Name()),
				mod:       fi.ModTime(),
				size:      fi.Size(),
				isRegular: e.Type().IsRegular() && fi.Mode().IsRegular(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.After(out[j].mod) })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func cloneSession(s session) session {
	cloneI64 := func(p *int64) *int64 {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	s.Tokens = cloneI64(s.Tokens)
	s.Context = cloneI64(s.Context)
	s.Window = cloneI64(s.Window)
	if s.Cost != nil {
		v := *s.Cost
		s.Cost = &v
	}
	s.Turns = slices.Clone(s.Turns)
	if s.Quota != nil {
		q := *s.Quota
		if q.Short != nil {
			w := *q.Short
			q.Short = &w
		}
		if q.Long != nil {
			w := *q.Long
			q.Long = &w
		}
		s.Quota = &q
	}
	return s
}

func readClaude(fsys fs.FS, f fileRef, b *budget) (session, bool) {
	lines, mod, err := tailLines(fsys, f.name, b)
	if err != nil || len(lines) == 0 {
		return session{}, false
	}
	s := parseClaude(lines)
	s.ModTime = mod
	if s.ID == "" { // the file name is the session id
		s.ID = strings.TrimSuffix(path.Base(f.name), ".jsonl")
	}
	return s, true
}

func readCodex(fsys fs.FS, f fileRef, b *budget) (session, bool) {
	head, lines, mod, err := headAndTailLines(fsys, f.name, b)
	if err != nil {
		return session{}, false
	}
	s := parseCodex(head, lines)
	s.ModTime = mod
	if s.Cwd == "" {
		return session{}, false
	}
	if s.ID == "" {
		s.ID = strings.TrimSuffix(path.Base(f.name), ".jsonl")
	}
	return s, true
}

// inferState is the state a session's last record and age suggest. It is a guess and is always
// labelled as one (Source is "transcript").
func inferState(s session, now time.Time) core.AgentState {
	age := now.Sub(s.ModTime)
	switch s.End {
	case endError:
		if age < 30*time.Minute {
			return core.AgentError
		}
		return core.AgentIdle
	case endPrompt, endToolResult:
		if age <= 3*time.Minute {
			return core.AgentRunning
		}
		return core.AgentUnknown
	case endToolUse:
		switch {
		case age <= 5*time.Second:
			return core.AgentRunning
		case age <= 30*time.Minute:
			return core.AgentWaiting
		}
		return core.AgentIdle
	case endDone:
		return core.AgentIdle
	}
	return core.AgentUnknown
}
