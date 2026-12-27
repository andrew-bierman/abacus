package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

func runeKey(r string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(r)} }

func demoLoaded(t *testing.T, handoff func([]string) tea.Cmd) tea.Model {
	t.Helper()
	var s tea.Model = newLambeSection(lambe.NewDemo(), handoff)
	msg := s.Init()()
	s, _ = s.Update(msg)
	return s
}

func TestHandoffKeyCallsRexOnceWithSelectedMachine(t *testing.T) {
	var calls [][]string
	s := demoLoaded(t, func(argv []string) tea.Cmd { calls = append(calls, argv); return nil })
	_ = s.View()
	if len(calls) != 0 {
		t.Fatalf("handoff ran without a keypress: %v", calls)
	}
	s, _ = s.Update(runeKey("o"))
	if len(calls) != 1 || strings.Join(calls[0], " ") != "rex -S operators-mac" {
		t.Fatalf("handoff calls = %v", calls)
	}
}

func TestHandoffOnRunWithoutMachineShowsNoticeAndDoesNotCallRunner(t *testing.T) {
	called := false
	var s tea.Model = newLambeSection(lambe.NewDemo(), func([]string) tea.Cmd { called = true; return nil })
	s, _ = s.Update(lambeViewMsg{view: lambe.View{Snapshot: lambe.Snapshot{Runs: []lambe.Run{{Issue: "X-1"}}}}})
	s, _ = s.Update(runeKey("o"))
	if called || !strings.Contains(s.View(), "no machine recorded") {
		t.Fatalf("called=%v view:\n%s", called, s.View())
	}
}

func TestUnavailableStateRendersNotACrash(t *testing.T) {
	var s tea.Model = newLambeSection(lambe.NewDemo(), nil)
	s, _ = s.Update(lambeViewMsg{err: errors.New("no live daemon found")})
	if v := s.View(); !strings.Contains(v, "state unavailable: no live daemon found") {
		t.Fatalf("view:\n%s", v)
	}
}

func TestNarrowWidthRendersWithoutPanic(t *testing.T) {
	s := demoLoaded(t, nil)
	s, _ = s.Update(tea.WindowSizeMsg{Width: 10, Height: 5})
	if s.View() == "" {
		t.Fatal("empty view")
	}
}

func TestHandoffUsesTheSelectedRunNotTheFirst(t *testing.T) {
	var calls [][]string
	var s tea.Model = newLambeSection(lambe.NewDemo(), func(argv []string) tea.Cmd { calls = append(calls, argv); return nil })
	runs := []lambe.Run{{Issue: "A-1", Machine: "mac-one"}, {Issue: "A-2", Machine: "mac-two"}}
	s, _ = s.Update(lambeViewMsg{view: lambe.View{Snapshot: lambe.Snapshot{Runs: runs}}})
	s, _ = s.Update(runeKey("j"))
	s, _ = s.Update(runeKey("o"))
	if len(calls) != 1 || strings.Join(calls[0], " ") != "rex -S mac-two" {
		t.Fatalf("handoff calls = %v, want one call for mac-two", calls)
	}
	// k moves back up and the cursor clamps at the first run.
	s, _ = s.Update(runeKey("k"))
	s, _ = s.Update(runeKey("k"))
	_, _ = s.Update(runeKey("o"))
	if len(calls) != 2 || calls[1][2] != "mac-one" {
		t.Fatalf("after k,k,o calls = %v, want second call for mac-one", calls)
	}
}

func viewOf(issues ...string) lambeViewMsg {
	runs := make([]lambe.Run, len(issues))
	for i, is := range issues {
		runs[i] = lambe.Run{Issue: is, Machine: "mac-" + is}
	}
	return lambeViewMsg{view: lambe.View{Snapshot: lambe.Snapshot{Runs: runs}}}
}

func recorder() (*[][]string, func([]string) tea.Cmd) {
	var calls [][]string
	return &calls, func(argv []string) tea.Cmd { calls = append(calls, argv); return nil }
}

func TestHandoffFollowsTheSelectedRunWhenARefreshShiftsRows(t *testing.T) {
	calls, h := recorder()
	var s tea.Model = newLambeSection(lambe.NewDemo(), h)
	s, _ = s.Update(viewOf("A", "B", "C"))
	s, _ = s.Update(runeKey("j"))     // select B
	s, _ = s.Update(viewOf("B", "C")) // A finished; B moved to index 0
	_, _ = s.Update(runeKey("o"))
	if len(*calls) != 1 || (*calls)[0][2] != "mac-B" {
		t.Fatalf("handoff calls = %v, want mac-B", *calls)
	}
}

func TestSelectionFallsBackToClampedIndexWhenTheRunDisappears(t *testing.T) {
	calls, h := recorder()
	var s tea.Model = newLambeSection(lambe.NewDemo(), h)
	s, _ = s.Update(viewOf("A", "B", "C"))
	s, _ = s.Update(runeKey("j"))
	s, _ = s.Update(runeKey("j"))     // select C (index 2)
	s, _ = s.Update(viewOf("A", "B")) // C is gone
	_, _ = s.Update(runeKey("o"))
	if len(*calls) != 1 || (*calls)[0][2] != "mac-B" {
		t.Fatalf("handoff calls = %v, want the clamped last run mac-B", *calls)
	}
}

func TestFailedHandoffShowsANoticeAndSuccessShowsNone(t *testing.T) {
	var s tea.Model = newLambeSection(lambe.NewDemo(), func([]string) tea.Cmd { return nil })
	s, _ = s.Update(viewOf("A"))
	s, _ = s.Update(handoffDoneMsg{err: errors.New("exec: \"rex\": not found\x1b[2J")})
	v := s.View()
	if !strings.Contains(v, "rex: exec") || strings.Contains(v, "\x1b") {
		t.Fatalf("want a sanitized rex error notice, got:\n%s", v)
	}
	s, _ = s.Update(runeKey("j")) // any key clears the notice
	s, _ = s.Update(handoffDoneMsg{})
	if strings.Contains(s.View(), "rex:") {
		t.Fatalf("a successful handoff must not show a notice:\n%s", s.View())
	}
}

func TestSelectionDistinguishesRunsSharingAnIssueBySession(t *testing.T) {
	calls, h := recorder()
	var s tea.Model = newLambeSection(lambe.NewDemo(), h)
	msg := func(order ...string) lambeViewMsg {
		runs := make([]lambe.Run, len(order))
		for i, sess := range order {
			runs[i] = lambe.Run{Issue: "A-1", Session: sess, Machine: "mac-" + sess}
		}
		return lambeViewMsg{view: lambe.View{Snapshot: lambe.Snapshot{Runs: runs}}}
	}
	s, _ = s.Update(msg("s1", "s2", "s3"))
	s, _ = s.Update(runeKey("j"))          // select the second attempt, session s2
	s, _ = s.Update(msg("s1", "s2", "s3")) // refresh: an issue-only key would snap back to s1
	_, _ = s.Update(runeKey("o"))
	if len(*calls) != 1 || (*calls)[0][2] != "mac-s2" {
		t.Fatalf("handoff calls = %v, want mac-s2", *calls)
	}
}

func TestTrackerSubsetViewIsLabelledAndShowsNoQueue(t *testing.T) {
	var s tea.Model = newLambeSection(lambe.NewDemo(), nil)
	s, _ = s.Update(lambeViewMsg{view: lambe.View{Source: lambe.SourceTracker,
		Snapshot: lambe.Snapshot{Runs: []lambe.Run{{Issue: "T-7", State: "running"}}}}})
	v := s.View()
	if !strings.Contains(v, "tracker subset") || !strings.Contains(v, "T-7") || strings.Contains(v, "Queue") {
		t.Fatalf("view:\n%s", v)
	}
}

// What could not be read is said, never shown as an empty queue or as the whole list.
func TestAnUnreadQueueOrDaemonIsSaid(t *testing.T) {
	var s tea.Model = newLambeSection(lambe.NewDemo(), nil)
	s, _ = s.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	s, _ = s.Update(lambeViewMsg{view: lambe.View{QueueErr: "HTTP 500", Skipped: 1, SkippedErr: "refused", Daemons: 1,
		Snapshot: lambe.Snapshot{Runs: []lambe.Run{{Issue: "T-7", State: "running"}}}}})
	v := s.View()
	for _, want := range []string{"T-7", "queue unavailable: HTTP 500", "1 of 2 run daemons could not be read: refused"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "Queue 0") {
		t.Errorf("an unread queue is shown as empty:\n%s", v)
	}
}

func TestLiveViewCarriesNoTrackerLabel(t *testing.T) {
	if v := demoLoaded(t, nil).View(); strings.Contains(v, "tracker subset") {
		t.Fatalf("live view mislabelled:\n%s", v)
	}
}

func TestFetchCarriesTheStartHintInTheViewMessage(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "queues.yaml")
	m := lambe.New(lambe.Options{Demo: true, ConfigPath: cfg})
	s := newLambeSection(m, nil)
	msg, ok := s.fetch()().(lambeViewMsg)
	if !ok {
		t.Fatalf("fetch returned %T, want lambeViewMsg", msg)
	}
	if want := m.StartHint(); msg.startHint != want || !strings.Contains(msg.startHint, cfg) {
		t.Fatalf("startHint = %q, want %q", msg.startHint, want)
	}
}

// blockingRunner parks inside Run until release is closed, standing in for a slow
// `lambe status -json` subprocess while the UI keeps drawing.
type blockingRunner struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockingRunner) Run(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	r.once.Do(func() { close(r.started) })
	select {
	case <-r.release:
	case <-ctx.Done():
		return nil, -1, ctx.Err()
	}
	return nil, 0, nil
}

func TestViewReturnsPromptlyFromTheViewMessageHintWhileARunnerBlocks(t *testing.T) {
	block := &blockingRunner{started: make(chan struct{}), release: make(chan struct{})}
	cfg := filepath.Join(t.TempDir(), "queues.yaml")
	m := lambe.New(lambe.Options{Bin: "/fake/lambe", StateDir: t.TempDir(), Runner: block})
	m.SetFound(core.Found{Bin: "/fake/lambe"})
	m.SetConfigPath(cfg) // the module's own hint names cfg; the view must not ask it

	const msgHint = "Start it yourself with: lambe run  (hint from lambeViewMsg)"
	var s tea.Model = newLambeSection(m, nil)
	s, _ = s.Update(lambeViewMsg{err: lambe.ErrNoDaemon, startHint: msgHint})

	// Start a real read so the module's runner is in flight (and, before the fix, m.mu held).
	readDone := make(chan error, 1)
	go func() {
		_, err := m.Read(context.Background())
		readDone <- err
	}()
	select {
	case <-block.started:
	case <-time.After(2 * time.Second):
		t.Fatal("the fake runner never started")
	}

	done := make(chan string, 1)
	go func() { done <- s.View() }()
	var v string
	select {
	case v = <-done:
	case <-time.After(500 * time.Millisecond):
		close(block.release)
		t.Fatal("View blocked while the module's runner was blocked")
	}
	close(block.release)
	<-readDone

	if !strings.Contains(v, msgHint) {
		t.Fatalf("View did not render the hint carried in lambeViewMsg:\n%s", v)
	}
	if strings.Contains(v, cfg) {
		t.Fatalf("View asked the module for StartHint instead of using lambeViewMsg:\n%s", v)
	}
}
