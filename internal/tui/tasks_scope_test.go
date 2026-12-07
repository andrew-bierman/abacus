package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

func scopeSection(t *testing.T, where func() ([]string, []string, error)) *tasksSection {
	t.Helper()
	cfg := &config{where: where}
	s := newTasksSection(core.ResolveProviders(demoEntries()), cfg)
	s.SetTheme(asciiTheme())
	s.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	s.Update(tasksMsg{report: core.TasksReport{}})
	snap, err := s.src.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.Update(taskSnapshotMsg{snap: snap, gen: s.gen})
	return s
}

// A switches the Tasks tab to every workspace: ids are qualified, the workspace: filter works, writes are off
// with a notice that says why, and A again puts this workspace back, writes included.
func TestScopeSwitchAllWorkspaces(t *testing.T) {
	s := scopeSection(t, func() ([]string, []string, error) { return []string{"/demo/projects"}, nil, nil })
	if s.applier == nil {
		t.Fatal("the demo section can write: the test needs that to see it switched off")
	}
	local := s.src
	send(s, "A")
	if !s.sc.global || s.applier != nil {
		t.Fatalf("global %v applier %v", s.sc.global, s.applier)
	}
	snap, err := s.src.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s.Update(taskSnapshotMsg{snap: snap, gen: s.gen})
	s.Update(tasksMsg{report: core.TasksReport{}, gen: s.gen})
	view := s.View()
	for _, want := range []string{"fleet:ac-12", "docs-site:ac-01", "mobile-app:ma-07"} {
		if !strings.Contains(view, want) {
			t.Errorf("the list lacks %q:\n%s", want, view)
		}
	}
	send(s, "/")
	typeIn(s, "workspace:docs-site")
	send(s, "enter")
	if v := s.View(); strings.Contains(v, "fleet:ac-12") || !strings.Contains(v, "docs-site:ac-01") {
		t.Errorf("the workspace filter did not narrow the list:\n%s", v)
	}
	send(s, "esc")
	send(s, "n")
	if s.mode != modeList || !strings.Contains(s.notice, "read only") {
		t.Errorf("a write in all workspaces: mode %v notice %q", s.mode, s.notice)
	}
	send(s, "A")
	if s.sc.global || s.applier == nil || s.src != local {
		t.Errorf("A did not put this workspace back: global %v applier %v", s.sc.global, s.applier)
	}
}

// Without roots A changes nothing and says how to set them.
func TestScopeWithoutRoots(t *testing.T) {
	s := scopeSection(t, func() ([]string, []string, error) { return nil, nil, core.ErrNoRoots })
	send(s, "A")
	if s.sc.global || !strings.Contains(s.notice, "abacus config set roots") {
		t.Errorf("global %v notice %q", s.sc.global, s.notice)
	}
}
