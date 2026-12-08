package tui

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The all-workspaces load of the Tasks tab with many workspaces (docs/scale.md), headless: every workspace is a
// fake tracker with a fingerprint and 25 tasks, so it measures abacus (scan, merge, the list built from the
// merged snapshot, the redraw), not the tracker tool.

type scaleSrc struct {
	name  string
	reads *atomic.Int32
}

func (s scaleSrc) Fingerprint(context.Context) (string, error) { return "fp-" + s.name, nil }
func (s scaleSrc) Snapshot(context.Context) (core.TaskSnapshot, error) {
	s.reads.Add(1)
	var is []core.TaskIssue
	for i := 1; i <= 25; i++ {
		is = append(is, core.TaskIssue{ID: fmt.Sprintf("t-%d", i), Title: fmt.Sprintf("task %d of %s", i, s.name), Status: "open", Priority: i % 5})
	}
	return core.TaskSnapshot{ReadAt: time.Now(), Issues: is}, nil
}

type scalePS struct {
	n     int
	reads atomic.Int32
}

func (p *scalePS) DiscoverProjects(_, _ []string) core.ProjectDiscovery {
	var ps []core.Project
	for i := 0; i < p.n; i++ {
		ps = append(ps, core.Project{Name: fmt.Sprintf("w%04d", i), Dir: fmt.Sprintf("/w/%04d", i), Source: "root"})
	}
	return core.ProjectDiscovery{Projects: ps}
}
func (p *scalePS) SourceFor(pr core.Project) core.TaskSource { return scaleSrc{pr.Name, &p.reads} }

// loadAll presses A and delivers the merged snapshot the way the section's own command would.
func loadAll(t testing.TB, n int) (*tasksSection, *scalePS, time.Duration, time.Duration) {
	cfg := &config{where: func() ([]string, []string, error) { return []string{"/r"}, nil, nil }}
	s := newTasksSection(core.ResolveProviders(demoEntries()), cfg)
	s.SetTheme(asciiTheme())
	s.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	ps := &scalePS{n: n}
	s.sc.projects = ps
	s.toggleScope()
	if !s.sc.global {
		t.Fatalf("not global: %s", s.notice)
	}
	t0 := time.Now()
	snap, err := s.src.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	read := time.Since(t0)
	t1 := time.Now()
	s.Update(taskSnapshotMsg{snap: snap, gen: s.gen})
	s.Update(tasksMsg{report: core.TasksReport{}, gen: s.gen})
	_ = s.View()
	return s, ps, read, time.Since(t1)
}

func TestScaleAllWorkspacesLoadsAndRefreshesWithoutRereading(t *testing.T) {
	const n = 200
	s, ps, read, draw := loadAll(t, n)
	if ps.reads.Load() != n {
		t.Fatalf("%d reads for %d workspaces", ps.reads.Load(), n)
	}
	if !strings.Contains(s.View(), "w0") {
		t.Errorf("the list shows no workspace row:\n%s", s.View())
	}
	// a second look, nothing moved: no workspace is read again and the whole's fingerprint is unchanged
	fp1, err := s.src.(core.TaskFingerprinter).Fingerprint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.src.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	fp2, _ := s.src.(core.TaskFingerprinter).Fingerprint(context.Background())
	if ps.reads.Load() != n || fp1 != fp2 {
		t.Errorf("a refresh with nothing changed read %d more (fingerprints %s %s)", ps.reads.Load()-n, fp1, fp2)
	}
	if read > 10*time.Second || draw > 5*time.Second {
		t.Errorf("%d workspaces: read %s, merged list and redraw %s", n, read, draw)
	}
}

func BenchmarkScaleTUIAllWorkspaces1000(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _, read, draw := loadAll(b, 1000)
		b.ReportMetric(read.Seconds(), "read-s")
		b.ReportMetric(draw.Seconds(), "draw-s")
	}
}
