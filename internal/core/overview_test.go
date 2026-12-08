package core_test

import (
	"context"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/embedtools/embedtest"
)

type tasksMod struct {
	*modtest.Fake
	rep core.TasksReport
	err error
}

func (m tasksMod) Tasks(context.Context) (core.TasksReport, error) { return m.rep, m.err }

func TestOverviewLeadsWithReadyAndListsWhereEachToolCameFrom(t *testing.T) {
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, rep: core.TasksReport{Header: core.Header{Source: core.SourceLive}, Counts: core.TaskCounts{Total: 3, Open: 3}}}
	entries := []core.Entry{
		{Module: bd, Detection: core.Detection{State: core.Ready, Version: "1.3.4", Source: core.SourceBundled, Path: "/app/bundled/bd"}},
		{Module: &modtest.Fake{IDStr: "beads-lease"}, Detection: core.Detection{State: core.Ready, Version: "0.1.0", Source: core.SourcePATH, Path: "/opt/beads-lease"}},
		{Module: &modtest.Fake{IDStr: "lambe"}, Detection: core.Detection{State: core.Absent, Detail: "lambe was not found"}},
	}
	o := core.BuildOverview(context.Background(), entries)
	// abacus's own lambe is unavailable: that is abacus's problem, so it is not Ready.
	if o.Ready || o.Headline != "Needs attention: lambe is not available in this development build." {
		t.Fatalf("%+v", o)
	}
	var tools []string
	for _, tl := range o.Tools {
		tools = append(tools, tl.ID+"="+tl.Where)
	}
	if got := strings.Join(tools, " "); got != "bd=bundled beads-lease=PATH lambe=missing" {
		t.Fatalf("%s", got)
	}
	if o.Tools[0].Version != "1.3.4" || o.Tools[0].Path != "/app/bundled/bd" {
		t.Fatalf("%+v", o.Tools[0])
	}
}

func TestOverviewNeedsAttentionWhenTasksHasNoTracker(t *testing.T) {
	g := core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "No tracker here", Action: "create your fleet workspace (bd init)"}
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, err: &core.NeedsSetupError{Guide: g}}
	o := core.BuildOverview(context.Background(), []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready}}})
	if o.Ready || !o.Onboarding || !strings.HasPrefix(o.Headline, "Finish setup") || len(o.Attention) == 0 || !strings.Contains(o.Attention[0], "No tracker here") {
		t.Fatalf("%+v", o)
	}
	if lvl, n := o.Health(); lvl != core.HealthSetup || n != 0 {
		t.Fatalf("before onboarding health is setup with no count, got %s %d", lvl, n)
	}
}

func TestOverviewBrokenToolBeforeOnboardingIsStillAFault(t *testing.T) {
	g := core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "No tracker here", Action: "create your fleet workspace (bd init)"}
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, err: &core.NeedsSetupError{Guide: g}}
	broken := &modtest.Fake{IDStr: "lambe"}
	o := core.BuildOverview(context.Background(), []core.Entry{
		{Module: bd, Detection: core.Detection{State: core.Ready}},
		{Module: broken, Detection: core.Detection{State: core.Broken, Detail: "cannot run"}},
	})
	if o.Onboarding || !strings.HasPrefix(o.Headline, "Needs attention") {
		t.Fatalf("%+v", o)
	}
	if lvl, _ := o.Health(); lvl != core.HealthBlocked {
		t.Fatalf("health %s", lvl)
	}
}

func TestDoctorBeforeOnboardingReportsNotSetUpAsSkipNeverFail(t *testing.T) {
	g := core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "No tracker here", Action: "create your fleet workspace (bd init)"}
	for _, c := range []struct {
		name       string
		tracker    bool // a tracker exists: onboarding is over
		lambe      core.Check
		wantStatus core.CheckStatus
		wantExit   int
	}{
		{"missing config, first run", false, core.Check{Name: "config", Status: core.StatusFail, Detail: "no config at /x/config.yaml"}, core.StatusSkip, 0},
		{"invalid config file is a real fault", false, core.Check{Name: "config", Status: core.StatusFail, Detail: "yaml: line 3: bad syntax"}, core.StatusFail, 1},
		{"missing config after onboarding is a failure", true, core.Check{Name: "config", Status: core.StatusFail, Detail: "no config at /x/config.yaml"}, core.StatusFail, 1},
	} {
		var bd tasksMod
		if c.tracker {
			bd = tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, rep: core.TasksReport{Header: core.Header{Source: core.SourceLive}, Counts: core.TaskCounts{Total: 1}}}
		} else {
			bd = tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, err: &core.NeedsSetupError{Guide: g}}
		}
		lam := &modtest.Fake{IDStr: "lambe", Checks: []core.Check{c.lambe}}
		lease := &modtest.Fake{IDStr: "beads-lease", Checks: []core.Check{
			{Name: "actor", Status: core.StatusFail, Detail: "BEADS_ACTOR is not set", Fix: "export BEADS_ACTOR=<agent-machine>"},
		}}
		r := core.DoctorReport(context.Background(), "test", []core.Entry{
			{Module: bd, Detection: core.Detection{State: core.Ready}},
			{Module: lam, Detection: core.Detection{State: core.Ready}},
			{Module: lease, Detection: core.Detection{State: core.Ready}},
		})
		var gotLambe, gotLease core.Check
		for _, m := range r.Modules {
			switch m.ID {
			case "lambe":
				gotLambe = m.Checks[0]
			case "beads-lease":
				gotLease = m.Checks[0]
			}
		}
		if gotLambe.Status != c.wantStatus {
			t.Errorf("%s: lambe config is %s, want %s", c.name, gotLambe.Status, c.wantStatus)
		}
		if !c.tracker && (gotLease.Status != core.StatusSkip || gotLease.Fix != core.OnboardingHint) {
			t.Errorf("%s: actor is %+v", c.name, gotLease)
		}
		if c.tracker && gotLease.Status != core.StatusFail {
			t.Errorf("%s: actor must still fail after onboarding: %+v", c.name, gotLease)
		}
		if got := r.ExitCode(); got != c.wantExit {
			t.Errorf("%s: exit %d, want %d", c.name, got, c.wantExit)
		}
	}
}

func TestOverviewEmptyDomainsExplainThemselves(t *testing.T) {
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, rep: core.TasksReport{Header: core.Header{Source: core.SourceLive}}}
	o := core.BuildOverview(context.Background(), []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready}}})
	by := map[core.DomainID]core.DomainLine{}
	for _, d := range o.Domains {
		by[d.Domain] = d
	}
	if l := by[core.DomainBoard].Line; strings.Contains(l, "board-beads") || strings.Contains(l, "b9s") || strings.Contains(l, "npm") || !strings.Contains(l, "board") {
		t.Errorf("board: %q", l)
	}
	if !strings.Contains(by[core.DomainTasks].Line, "no tasks yet") {
		t.Errorf("tasks: %q", by[core.DomainTasks].Line)
	}
	if !o.Ready {
		t.Errorf("an empty tracker is ready: %+v", o)
	}
}

func TestOverviewSaysWhenABundledToolWasIgnoredAndWhatRanInstead(t *testing.T) {
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, rep: core.TasksReport{Header: core.Header{Source: core.SourceLive}, Counts: core.TaskCounts{Total: 1}}}
	e := core.Entry{Module: bd, Detection: core.Detection{State: core.Ready, Version: "1.3.0", Source: core.SourcePATH, Path: "/usr/local/bin/bd",
		Ignored: "world-writable (/app/bundled/bd)"}}
	o := core.BuildOverview(context.Background(), []core.Entry{e})
	want := "the copy next to abacus was not used (world-writable (/app/bundled/bd))"
	if o.Tools[0].Note != want {
		t.Fatalf("note %q, want %q", o.Tools[0].Note, want)
	}
}

func TestOverviewNotesAVersionThatDiffersFromTheBuiltInOneWithoutBlocking(t *testing.T) {
	t.Cleanup(core.SetEmbeddedForTest(embedtest.New("n", nil, embedtest.Tool{Name: "bd", Version: "1.3.4", Body: "x"}).FS))
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, rep: core.TasksReport{Header: core.Header{Source: core.SourceLive}, Counts: core.TaskCounts{Total: 1}}}
	for ver, want := range map[string]string{"1.3.5": "version 1.3.5 differs from the built-in 1.3.4 (informational)", "v1.3.4": ""} {
		o := core.BuildOverview(context.Background(), []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready, Version: ver, Source: core.SourceEmbedded}}})
		if o.Tools[0].Note != want || !o.Ready {
			t.Errorf("%s: note %q ready=%v", ver, o.Tools[0].Note, o.Ready)
		}
	}
}

func TestUntestedOverrideIsOneCalmNoteNeverAFailure(t *testing.T) {
	t.Cleanup(core.SetEmbeddedForTest(embedtest.New("n", nil, embedtest.Tool{Name: "bd", Version: "1.3.4", Body: "x"}).FS))
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, rep: core.TasksReport{Header: core.Header{Source: core.SourceLive}, Counts: core.TaskCounts{Total: 1}}}
	const note = "untested version: abacus may misread task data"
	for _, c := range []struct{ ver, src, want string }{
		{"1.4.0", string(core.SourceOverride), note}, // another minor
		{"2.0.1", string(core.SourcePATH), note},
		{"1.3.9", string(core.SourceOverride), ""}, // same major.minor: tested
		{"v1.3.4", string(core.SourceOverride), ""},
		{"1.4.0", string(core.SourceEmbedded), "version 1.4.0 differs from the built-in 1.3.4 (informational)"},
		{"dev", string(core.SourceOverride), ""}, // unreadable: nothing to say
	} {
		o := core.BuildOverview(context.Background(), []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready, Version: c.ver, Source: core.Source(c.src)}}})
		if has := strings.Contains(o.Tools[0].Note, note); has != (c.want == note) || (c.want != "" && c.want != note && o.Tools[0].Note != c.want) || !o.Ready {
			t.Errorf("%s via %s: note %q ready=%v attention=%q", c.ver, c.src, o.Tools[0].Note, o.Ready, o.Attention)
		}
	}
}

func TestOverviewHeadlineCountsOptionalThingsToSetUp(t *testing.T) {
	bd := tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, rep: core.TasksReport{Header: core.Header{Source: core.SourceLive}, Counts: core.TaskCounts{Total: 1}}}
	o := core.BuildOverview(context.Background(), []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready}}})
	// Board, Leases and Queues left unset are information on their own lines, never attention; only Agents
	// (no provider here) is left as an optional thing.
	if o.Headline != "Ready — 1 optional thing to set up" || len(o.Attention) != 1 || !strings.HasPrefix(o.Attention[0], "Agents") {
		t.Fatalf("%q %q", o.Headline, o.Attention)
	}
	if len(o.Domains) != 5 {
		t.Fatalf("the unset domains keep their own lines: %+v", o.Domains)
	}
}

func TestOverviewHealthLevels(t *testing.T) {
	for _, c := range []struct {
		name string
		o    core.Overview
		lvl  core.HealthLevel
		n    int
	}{
		{"clean", core.Overview{Ready: true}, core.HealthOK, 0},
		{"optional things left", core.Overview{Ready: true, Attention: []string{"a", "b"}}, core.HealthAttention, 2},
		{"before onboarding is neutral and uncounted", core.Overview{Onboarding: true, Attention: []string{"Tasks: no tracker"}}, core.HealthSetup, 0},
		{"required missing", core.Overview{Attention: []string{"Tasks: no tracker"}}, core.HealthBlocked, 1},
		{"first start still preparing is neither blocked nor counted", core.Overview{Attention: []string{"Tasks: not connected"}, Tools: []core.ToolLine{{ID: "bd", State: core.Preparing}}}, core.HealthPreparing, 0},
		{"not ready is never counted as zero", core.Overview{}, core.HealthBlocked, 1},
	} {
		if lvl, n := c.o.Health(); lvl != c.lvl || n != c.n {
			t.Errorf("%s: Health() = %s, %d; want %s, %d", c.name, lvl, n, c.lvl, c.n)
		}
	}
}
