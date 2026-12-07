package tui

import (
	"encoding/base64"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/brand"
)

// Program status for the Rex tab header: OSC 7501, `ESC ] 7501 ; key=value:key=value ESC \`, as
// described by the Rex docs page "Program Status Protocol (OSC 7501)", revision 0.4. Terminals that
// do not know the sequence ignore it. Reporting is opt-out (ABACUS_REX_STATUS=0) and happens only
// inside Rex on a real terminal.

const (
	statusApp      = brand.Name
	statusMinGap   = time.Second // reports are at most this far apart
	statusMsgLimit = 2048        // the spec's limit for a decoded msg
)

// progStatus is one report: state is idle, working or blocked; kind goes with blocked.
type progStatus struct{ state, kind, msg string }

// statusSource is a model that can say what it is doing.
type statusSource interface{ programStatus() progStatus }

// encodeStatus builds one report. state "clear" has no app or msg: it removes the root record.
func encodeStatus(s progStatus) string {
	var b strings.Builder
	b.WriteString("\x1b]7501;state=" + s.state)
	if s.state != "clear" {
		if s.kind != "" {
			b.WriteString(":kind=" + s.kind)
		}
		b.WriteString(":app=" + statusApp)
		if msg := cleanMsg(s.msg); msg != "" {
			b.WriteString(":msg=" + base64.StdEncoding.EncodeToString([]byte(msg)))
		}
	}
	b.WriteString("\x1b\\")
	return b.String()
}

// cleanMsg is one line without control characters, at most statusMsgLimit bytes.
func cleanMsg(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if len(s) > statusMsgLimit {
		s = strings.ToValidUTF8(s[:statusMsgLimit], "")
	}
	return s
}

// statusEnabled: inside Rex (its terminals set REX_BLOCK and TERM_PROGRAM=rex), a real terminal, no opt-out.
func statusEnabled(getenv func(string) string, isTTY bool) bool {
	t := getenv("TERM")
	return isTTY && getenv("REX_BLOCK") != "" && getenv("TERM_PROGRAM") == "rex" &&
		t != "" && t != "dumb" && getenv("ABACUS_REX_STATUS") != "0"
}

// guardedOut is the program's output with a lock around every write, so a report can never land in
// the middle of a frame. Embedding the file keeps Bubble Tea's terminal detection and resize working.
type guardedOut struct {
	*os.File
	mu *sync.Mutex
}

func (g guardedOut) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.File.Write(p)
}

// statusFlushMsg wakes the reporter to send a report held back by the rate limit.
type statusFlushMsg struct{}

// statusModel wraps a model and reports what it says it is doing, on a change and at most once a second.
type statusModel struct {
	tea.Model
	w       io.Writer
	now     func() time.Time
	last    *progStatus
	lastAt  time.Time
	pending bool
}

func (s *statusModel) Init() tea.Cmd { return tea.Batch(s.Model.Init(), s.sync()) }

func (s *statusModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(statusFlushMsg); ok {
		s.pending = false
		return s, s.sync()
	}
	next, cmd := s.Model.Update(msg)
	s.Model = next
	return s, tea.Batch(cmd, s.sync())
}

func (s *statusModel) sync() tea.Cmd {
	want := s.Model.(statusSource).programStatus()
	if s.last != nil && *s.last == want {
		return nil
	}
	if wait := statusMinGap - s.now().Sub(s.lastAt); s.last != nil && wait > 0 {
		if s.pending {
			return nil
		}
		s.pending = true
		return tea.Tick(wait, func(time.Time) tea.Msg { return statusFlushMsg{} })
	}
	s.write(want)
	return nil
}

func (s *statusModel) write(p progStatus) {
	_, _ = s.w.Write([]byte(encodeStatus(p)))
	s.last, s.lastAt = &p, s.now()
}

// clear removes the report; it runs after the program ends (quit, ^C or SIGINT) and is safe to repeat.
func (s *statusModel) clear() { _, _ = s.w.Write([]byte(encodeStatus(progStatus{state: "clear"}))) }

// runWithStatus starts m like startProgram, reporting its status when running inside Rex.
func runWithStatus(m tea.Model, opts ...tea.ProgramOption) error {
	_, ok := m.(statusSource)
	if fi, err := os.Stdout.Stat(); !ok || err != nil || !statusEnabled(os.Getenv, fi.Mode()&os.ModeCharDevice != 0) {
		return startProgram(m, opts...)
	}
	sm := &statusModel{Model: m, w: &guardedOut{File: os.Stdout, mu: new(sync.Mutex)}, now: time.Now}
	defer sm.clear()
	return startProgram(sm, append(opts, tea.WithOutput(sm.w))...)
}
