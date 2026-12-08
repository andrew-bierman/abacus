package tui

import (
	"bytes"
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

// The golden bytes are the Rex docs' own example shapes: msg is base64 of one line of text.
func TestEncodeStatusGolden(t *testing.T) {
	for _, c := range []struct {
		in   progStatus
		want string
	}{
		{progStatus{state: "idle"}, "\x1b]7501;state=idle:app=abacus\x1b\\"},
		{progStatus{state: "working", msg: "Refreshing"}, "\x1b]7501;state=working:app=abacus:msg=UmVmcmVzaGluZw==\x1b\\"},
		{progStatus{"blocked", "question", "2 need attention"}, "\x1b]7501;state=blocked:kind=question:app=abacus:msg=MiBuZWVkIGF0dGVudGlvbg==\x1b\\"},
		{progStatus{state: "clear"}, "\x1b]7501;state=clear\x1b\\"},
		{progStatus{state: "idle", msg: "a\x1b]b\nc"}, "\x1b]7501;state=idle:app=abacus:msg=YV1iYw==\x1b\\"}, // control characters dropped
	} {
		if got := encodeStatus(c.in); got != c.want {
			t.Errorf("encodeStatus(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStatusEnabled(t *testing.T) {
	rex := map[string]string{"REX_BLOCK": "block:1", "TERM_PROGRAM": "rex", "TERM": "xterm-256color"}
	with := func(k, v string) func(string) string {
		m := map[string]string{}
		for a, b := range rex {
			m[a] = b
		}
		m[k] = v
		return func(s string) string { return m[s] }
	}
	for _, c := range []struct {
		name string
		env  func(string) string
		tty  bool
		want bool
	}{
		{"in rex", with("X", ""), true, true},
		{"not a terminal", with("X", ""), false, false},
		{"not rex", with("REX_BLOCK", ""), true, false},
		{"other terminal", with("TERM_PROGRAM", "iTerm.app"), true, false},
		{"dumb", with("TERM", "dumb"), true, false},
		{"no TERM", with("TERM", ""), true, false},
		{"opted out", with("ABACUS_REX_STATUS", "0"), true, false},
	} {
		if got := statusEnabled(c.env, c.tty); got != c.want {
			t.Errorf("%s: statusEnabled = %v, want %v", c.name, got, c.want)
		}
	}
}

type fakeStatus struct{ st progStatus }

func (f *fakeStatus) Init() tea.Cmd                       { return nil }
func (f *fakeStatus) View() string                        { return "" }
func (f *fakeStatus) Update(tea.Msg) (tea.Model, tea.Cmd) { return f, nil }
func (f *fakeStatus) programStatus() progStatus           { return f.st }

func TestStatusModelReportsChangesAtMostOncePerSecond(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1000, 0)
	f := &fakeStatus{st: progStatus{state: "idle"}}
	s := &statusModel{Model: f, w: &buf, now: func() time.Time { return now }}
	s.Init()
	s.Update(nil)
	if got := buf.String(); got != encodeStatus(progStatus{state: "idle"}) {
		t.Fatalf("the first sync reports once, got %q", got)
	}
	buf.Reset()
	f.st = progStatus{state: "working", msg: "Refreshing"}
	now = now.Add(300 * time.Millisecond)
	if _, cmd := s.Update(nil); cmd == nil || buf.Len() != 0 {
		t.Fatalf("a change inside the gap is held and a flush is scheduled (cmd=%v, wrote %q)", cmd != nil, buf.String())
	}
	if _, cmd := s.Update(nil); cmd != nil && buf.Len() != 0 {
		t.Fatalf("a second held change must not schedule a second flush")
	}
	now = now.Add(800 * time.Millisecond)
	s.Update(statusFlushMsg{})
	if got := buf.String(); got != encodeStatus(f.st) {
		t.Fatalf("the flush writes the newest state, got %q", got)
	}
	buf.Reset()
	s.Update(nil) // unchanged: nothing
	if buf.Len() != 0 {
		t.Fatalf("an unchanged state writes nothing, got %q", buf.String())
	}
	s.clear()
	if buf.String() != "\x1b]7501;state=clear\x1b\\" {
		t.Fatalf("clear = %q", buf.String())
	}
}

func TestProgramStatusOfTheShell(t *testing.T) {
	lam := &lambeSection{}
	m := &Model{tabs: []tab{{sec: lam}}}
	if got := m.programStatus(); got.state != "idle" {
		t.Fatalf("quiet = %+v", got)
	}
	lam.busy = true
	if got := m.programStatus(); got.state != "working" {
		t.Fatalf("refreshing = %+v", got)
	}
	m.health.level = core.HealthBlocked
	if got := m.programStatus(); got.state != "blocked" || got.msg != "Diagnostics need attention" {
		t.Fatalf("red doctor = %+v", got)
	}
	m.health.level = core.HealthOK
	lam.view.Snapshot.NeedsHuman = []lambe.NeedsHuman{{Issue: "a"}, {Issue: "b"}}
	if got := m.programStatus(); got != (progStatus{"blocked", "question", "2 need attention"}) {
		t.Fatalf("attention = %+v", got)
	}
}

func TestProgramStatusOfTheMonitor(t *testing.T) {
	m := &monitorModel{}
	if got := m.programStatus(); got.state != "idle" {
		t.Fatalf("quiet = %+v", got)
	}
	m.busy = true
	if got := m.programStatus(); got.state != "working" {
		t.Fatalf("refreshing = %+v", got)
	}
	m.rep.Agents = []core.Agent{{ID: "a", State: core.AgentWaiting}, {ID: "b", State: core.AgentRunning}}
	if got := m.programStatus(); got != (progStatus{"blocked", "question", "1 waiting for you"}) {
		t.Fatalf("waiting = %+v", got)
	}
}

// The Queues tab may sit behind a guard; the status must still find it.
func TestProgramStatusFindsQueuesInARealDemoShell(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	v, err := lambe.NewDemo().Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var m tea.Model = sized(New(demoEntries(), WithTheme(asciiTheme())), 120, 40)
	m, _ = m.Update(lambeViewMsg{view: v})
	if got := m.(*Model).programStatus(); got.state != "blocked" || got.msg != "1 need attention" {
		t.Fatalf("demo queues need attention: %+v", got)
	}
}
