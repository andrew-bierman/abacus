package tui

import (
	"context"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// The scope switch of the Tasks tab: this workspace (one tracker, the default) or all workspaces (every
// tracker under the roots, read only). A switches; the list, the kanban and the counts then come from the
// merged snapshot, ids read workspace:id and the workspace: filter works. Writes are off in all workspaces:
// a change needs one tracker, so A first. Leases, Queues and Agents are not per tracker and do not change.

var keyScope = key.NewBinding(key.WithKeys("A"), key.WithHelp("A", "all workspaces"))
var keyScopeBack = key.NewBinding(key.WithKeys("A"), key.WithHelp("A", "this workspace"))

// scopeState is what the section keeps for the switch: the global wiring, and the single-workspace wiring it
// replaces while the global one is on, to put back.
type scopeState struct {
	projects core.ProjectSource
	where    func() (roots, extra []string, err error)
	rules    func() core.ScanRules // the exclude and include settings; nil when where is not the settings-based one
	global   bool
	gsrc     *core.GlobalSource
	disk     core.SnapshotStore // where each workspace's last snapshot is kept between launches; nil for none

	prov    core.TaskProvider
	src     core.TaskSource
	fps     core.TaskFingerprinter
	applier *core.Applier
	ins     core.InsightsProvider
	insWhy  string
}

// noWriteNotice is why a write key does nothing.
func (s *tasksSection) noWriteNotice() string {
	if s.sc.global {
		return "all workspaces is read only: press A for this workspace, then change the task"
	}
	return "writes are not available: no task provider can write"
}

// scopeBinding is the footer entry for the switch, nil when this session cannot offer it.
func (s *tasksSection) scopeBinding() []key.Binding {
	switch {
	case s.sc.global:
		return []key.Binding{keyScopeBack}
	case s.sc.projects != nil:
		return []key.Binding{keyScope}
	}
	return nil
}

// WithSnapshotStore keeps each workspace's last snapshot on disk, so all workspaces starts warm.
func WithSnapshotStore(st core.SnapshotStore) Option { return func(c *config) { c.snaps = st } }

// defaultWhere is where the roots come from in the cockpit: ABACUS_ROOTS, else the global setting, plus the
// trackers the user opened.
func defaultWhere(recents core.RecentTrackers) func() ([]string, []string, error) {
	return func() ([]string, []string, error) {
		cwd, _ := os.Getwd()
		eff, err := core.LoadEffective(core.ConfigStore{Path: configPath()}, cwd)
		if err != nil {
			return nil, nil, err
		}
		roots, err := core.ResolveRoots(nil, os.Getenv("ABACUS_ROOTS"), eff.Config)
		if err != nil {
			return nil, nil, err
		}
		var extra []string
		for _, t := range recents.List() {
			extra = append(extra, t.Dir)
		}
		return roots, extra, nil
	}
}

// defaultRules is the exclude and include settings, read again on every rescan.
func defaultRules() core.ScanRules {
	cwd, _ := os.Getwd()
	eff, err := core.LoadEffective(core.ConfigStore{Path: configPath()}, cwd)
	if err != nil {
		return core.ScanRules{}
	}
	return eff.Config.ScanRules()
}

// globalTasks is the Tasks summary of the whole, from the merged snapshot, so the strip and counts agree with
// the list.
type globalTasks struct{ src *core.GlobalSource }

func (g globalTasks) Tasks(ctx context.Context) (core.TasksReport, error) {
	snap, err := g.src.Snapshot(ctx)
	if err != nil {
		return core.TasksReport{}, err
	}
	v := taskview.Build(snap, nowFn())
	r := core.TasksReport{Header: core.Header{Domain: core.DomainTasks, Title: "Tasks", State: core.Connected, Summary: "all workspaces"}, Counts: v.Counts()}
	for _, row := range v.List(taskview.ListOptions{Sort: taskview.Sort{Key: taskview.SortUpdated, Desc: true}}).Rows {
		if len(r.Recent) == 8 {
			break
		}
		r.Recent = append(r.Recent, rowTask(row))
	}
	return r, nil
}

// toggleScope switches between this workspace and all workspaces.
func (s *tasksSection) toggleScope() tea.Cmd {
	sc := &s.sc
	if sc.global { // back to this workspace
		s.prov, s.src, s.live.fps, s.applier, s.ins, s.insWhy = sc.prov, sc.src, sc.fps, sc.applier, sc.ins, sc.insWhy
		sc.global, sc.gsrc = false, nil
		s.notice = "this workspace"
		s.resetForTracker()
		return tea.Batch(s.refresh(), s.tick())
	}
	if sc.projects == nil {
		s.notice = "all workspaces is not available here"
		return nil
	}
	g := &core.GlobalSource{Source: sc.projects, Where: sc.where, Rules: sc.rules, Disk: sc.disk}
	if _, _, err := sc.where(); err != nil { // say so now, in one line, instead of an empty list
		if strings.Contains(err.Error(), "roots are not set") {
			s.notice = "no folder of projects set: run  abacus config set roots ~/Code  and press A again"
		} else {
			s.notice = core.Sanitize(err.Error())
		}
		return nil
	}
	sc.prov, sc.src, sc.fps, sc.applier, sc.ins, sc.insWhy = s.prov, s.src, s.live.fps, s.applier, s.ins, s.insWhy
	sc.global, sc.gsrc = true, g
	s.prov, s.src, s.live.fps, s.applier, s.ins = globalTasks{g}, g, g, nil, nil
	s.insWhy = "Insights are for one workspace: press A to go back to it."
	s.notice = "all workspaces (read only)"
	s.resetForTracker()
	return tea.Batch(s.refresh(), s.tick())
}
