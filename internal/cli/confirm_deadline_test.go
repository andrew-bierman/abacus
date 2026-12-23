package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// delayedReader holds the y/N confirm longer than the plan-time deadline, like a person taking
// their time at the prompt, then answers y.
type delayedReader struct {
	delay time.Duration
	r     io.Reader
}

func (d *delayedReader) Read(p []byte) (int, error) {
	time.Sleep(d.delay)
	return d.r.Read(p)
}

// deadlineAudit records the phase of every audited line.
type deadlineAudit struct {
	entries []core.AuditEntry
}

func (a *deadlineAudit) Record(e core.AuditEntry) error {
	a.entries = append(a.entries, e)
	return nil
}

// deadlineTaskMod is a Tasks writer/reader whose write honours the context before touching the
// tracker: a canceled context is an unknown outcome, as a real tool launch would be.
type deadlineTaskMod struct {
	*modtest.Fake
	ran [][]string
	cur core.Task
}

func (m *deadlineTaskMod) Tasks(context.Context) (core.TasksReport, error) {
	return core.TasksReport{Header: core.Header{Source: core.SourceLive}}, nil
}
func (m *deadlineTaskMod) BuildTaskArgv(ch core.TaskChange) ([]string, error) {
	return []string{"bd", string(ch.Op), ch.ID}, nil
}
func (m *deadlineTaskMod) RunTask(ctx context.Context, argv []string) (core.TaskResult, error) {
	if err := ctx.Err(); err != nil {
		return core.TaskResult{}, core.UnknownOutcome(err.Error())
	}
	m.ran = append(m.ran, argv)
	return core.TaskResult{ID: m.cur.ID, Title: m.cur.Title, Status: m.cur.Status}, nil
}
func (m *deadlineTaskMod) TrackerDir() string { return "" }
func (m *deadlineTaskMod) ReadTask(_ context.Context, id string) (core.Task, error) {
	c := m.cur
	c.ID = id
	return c, nil
}

// deadlineBoardMod is a Board writer whose write honours the context the same way.
type deadlineBoardMod struct {
	*modtest.Fake
	ran [][]string
}

func (m *deadlineBoardMod) Target() string       { return "the default board" }
func (m *deadlineBoardMod) TargetSource() string { return "board_url (config)" }
func (m *deadlineBoardMod) Describe(context.Context, core.BoardChange) []string {
	return []string{"existing channel dev"}
}
func (m *deadlineBoardMod) Board(context.Context) (core.BoardReport, error) {
	return core.BoardReport{Header: core.Header{Source: core.SourceLive}}, nil
}
func (m *deadlineBoardMod) BuildBoardArgv(ch core.BoardChange, key string) ([]string, error) {
	return []string{"board", string(ch.Op), ch.Channel + ch.ID, "--idempotency-key", key, "--", ch.Text}, nil
}
func (m *deadlineBoardMod) RunBoard(ctx context.Context, argv []string, ch core.BoardChange) (core.BoardResult, error) {
	if err := ctx.Err(); err != nil {
		return core.BoardResult{}, core.UnknownOutcome(err.Error())
	}
	m.ran = append(m.ran, argv)
	return core.BoardResult{ID: "9", Text: ch.Text}, nil
}

func runDelayedConfirm(t *testing.T, args []string, mods []core.Module, au *deadlineAudit) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(args, Deps{
		Out: &out, Err: &errOut,
		In:      &delayedReader{delay: 120 * time.Millisecond, r: strings.NewReader("y\n")},
		Audit:   au,
		Version: "t",
		Build:   func(Options) *core.Registry { return core.NewRegistry(mods...) },
	})
	return code, out.String(), errOut.String()
}

// A slow y/N confirm may outlive the plan-time cliTimeout. The confirmed apply must get a fresh
// deadline after the prompt so the write runs once and is audited ok, not canceled/unknown.
func TestSlowConfirmDoesNotExpireTheConfirmedApply(t *testing.T) {
	oldPlan, oldWrite := cliTimeout, writeTimeout
	cliTimeout = 40 * time.Millisecond
	writeTimeout = 2 * time.Second // short for the test, but a fresh deadline after the prompt
	t.Cleanup(func() { cliTimeout, writeTimeout = oldPlan, oldWrite })

	t.Run("tasks edit", func(t *testing.T) {
		m := &deadlineTaskMod{Fake: &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready, Version: "1"}},
			cur: core.Task{Title: "one", Status: "open", Priority: 2}}
		au := &deadlineAudit{}
		code, out, errOut := runDelayedConfirm(t, []string{"tasks", "priority", "t-1", "1"}, []core.Module{m}, au)
		if code != 0 {
			t.Fatalf("slow confirm failed: code=%d out=%q err=%q", code, out, errOut)
		}
		if len(m.ran) != 1 {
			t.Fatalf("write ran %d times, want 1: %v", len(m.ran), m.ran)
		}
		if len(au.entries) != 2 || au.entries[0].Phase != "attempt" || au.entries[1].Phase != "ok" {
			t.Fatalf("audit not ok: %+v", au.entries)
		}
		if strings.Contains(errOut, "unknown") || strings.Contains(errOut, "not applied") {
			t.Fatalf("slow confirm reported a failure: %q", errOut)
		}
	})

	t.Run("board post", func(t *testing.T) {
		m := &deadlineBoardMod{Fake: &modtest.Fake{IDStr: "board", Det: core.Detection{State: core.Ready, Version: "1"}}}
		au := &deadlineAudit{}
		code, out, errOut := runDelayedConfirm(t, []string{"board", "post", "dev", "hello"}, []core.Module{m}, au)
		if code != 0 {
			t.Fatalf("slow confirm failed: code=%d out=%q err=%q", code, out, errOut)
		}
		if len(m.ran) != 1 {
			t.Fatalf("write ran %d times, want 1: %v", len(m.ran), m.ran)
		}
		if len(au.entries) != 2 || au.entries[0].Phase != "attempt" || au.entries[1].Phase != "ok" {
			t.Fatalf("audit not ok: %+v", au.entries)
		}
		if strings.Contains(errOut, "unknown") || strings.Contains(errOut, "not applied") {
			t.Fatalf("slow confirm reported a failure: %q", errOut)
		}
	})
}
