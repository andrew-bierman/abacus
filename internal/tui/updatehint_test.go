package tui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	tea "github.com/charmbracelet/bubbletea"
)

// run executes the Init command's batch for the update hint only: the answer message, or nil.
func hintMsgFrom(t *testing.T, m *Model) tea.Msg {
	t.Helper()
	if m.updateFn == nil {
		return nil
	}
	return updateHintMsg(m.updateFn(context.Background()))
}

func TestUpdateHintShowsOnTheFooterWhenItFits(t *testing.T) {
	var asked atomic.Int32
	hint := func(context.Context) string { asked.Add(1); return "Update available: v9.9.9. Run: abacus update" }
	m := New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()), WithUpdateHint(hint))
	var tm tea.Model = m
	tm = sized(tm, 140, 20)
	if foot := lines(tm)[len(lines(tm))-1]; strings.Contains(foot, "Update available") {
		t.Fatalf("no hint until the check answers: %q", foot)
	}
	msg := hintMsgFrom(t, m)
	tm, _ = tm.Update(msg)
	if foot := lines(tm)[len(lines(tm))-1]; !strings.Contains(foot, "q quit") || !strings.Contains(foot, "Update available: v9.9.9") {
		t.Errorf("wide footer keeps its keys and adds the hint: %q", foot)
	}
	tm = sized(tm, 60, 20)
	if foot := lines(tm)[len(lines(tm))-1]; strings.Contains(foot, "Update available") || !strings.Contains(foot, "q quit") {
		t.Errorf("a narrow footer keeps the keys and drops the hint: %q", foot)
	}
	if asked.Load() != 1 {
		t.Errorf("asked %d times", asked.Load())
	}
}

func TestUpdateHintIsNeverAskedInDemoOrWithoutAnOption(t *testing.T) {
	hint := func(context.Context) string { t.Error("a demo session must not look for updates"); return "x" }
	if m := New(demoEntries(), WithTheme(asciiTheme()), WithUpdateHint(hint)); m.updateFn != nil {
		t.Error("demo session got an update check")
	}
	if m := New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme())); m.updateFn != nil {
		t.Error("no option, no check")
	}
}
