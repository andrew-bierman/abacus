package demo

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The demo providers plug into every capability they stand in for.
var (
	_ core.AgentFeed         = AgentsFeed{}
	_ core.ProjectSource     = Tasks{}
	_ core.TaskSource        = Tasks{}
	_ core.TaskHistorySource = Tasks{}
	_ core.BoardWriter       = Board{}
)

func TestDemoModulesNameThemselvesAndReportDemoData(t *testing.T) {
	for _, m := range []struct {
		mod      core.Module
		id, name string
	}{
		{NewTasks(), "bd", "Tasks (demo)"},
		{NewLeases(), "beads-lease", "Leases (demo)"},
		{NewBoard(), "board", "Board (demo)"},
		{NewAgents(), "agents", "Agents (demo)"},
	} {
		if m.mod.ID() != m.id || m.mod.Name() != m.name {
			t.Errorf("module %q/%q, want %q/%q", m.mod.ID(), m.mod.Name(), m.id, m.name)
		}
		if s := m.mod.Status(context.Background()); s.Summary != "demo data" {
			t.Errorf("%s: status %+v", m.id, s)
		}
		if d, ok := m.mod.(interface{ IsDemo() bool }); !ok || !d.IsDemo() {
			t.Errorf("%s must report itself as demo data", m.id)
		}
	}
}

func TestDemoProvidersServeExactlyTheFixtures(t *testing.T) {
	ctx := context.Background()
	if got, err := NewTasks().Tasks(ctx); err != nil || !reflect.DeepEqual(got, TasksReport()) {
		t.Errorf("tasks: %+v, %v", got, err)
	}
	if got, err := NewTasks().Insights(ctx); err != nil || !reflect.DeepEqual(got, InsightsReport()) {
		t.Errorf("insights: %+v, %v", got, err)
	}
	if got, err := NewLeases().Leases(ctx); err != nil || !reflect.DeepEqual(got, LeasesReport()) {
		t.Errorf("leases: %+v, %v", got, err)
	}
	if got, err := NewBoard().Board(ctx); err != nil || !reflect.DeepEqual(got, BoardReport()) {
		t.Errorf("board: %+v, %v", got, err)
	}
}

// The demo Agents feed shows every state once, both kinds of evidence and the live detail, and its
// times and stale flags are relative to the moment it is asked.
func TestDemoAgentsAtCoversEveryStateAndMarksStaleLimits(t *testing.T) {
	list, extra, err := AgentsAt(at)
	if err != nil || len(list) != len(core.AgentStates) {
		t.Fatalf("%d agents, %v", len(list), err)
	}
	states := map[core.AgentState]int{}
	evidence := map[core.AgentEvidence]int{}
	live := 0
	for _, a := range list {
		if !a.State.Valid() || a.Guess() != (a.Source != core.EvidenceMonitor) {
			t.Errorf("%s: state %q learned from %q evidence", a.SessionID, a.State, a.Source)
		}
		states[a.State]++
		evidence[a.Source]++
		if last := a.Last(); a.LastActivity != "" && (last.IsZero() || last.After(at) || at.Sub(last) > 15*time.Minute) {
			t.Errorf("%s: last activity %q is not within the quarter of an hour before %s", a.SessionID, a.LastActivity, at)
		}
		// the one agent with the full live detail is not the one in a linked worktree
		if len(a.Ports) > 0 && len(a.Children) > 0 && len(a.Subs) > 0 && a.Term != nil && a.Worktree == "" {
			live++
		}
	}
	for _, s := range core.AgentStates {
		if states[s] != 1 {
			t.Errorf("state %q appears %d times, want once", s, states[s])
		}
	}
	for _, e := range []core.AgentEvidence{core.EvidenceMonitor, core.EvidenceTranscript, core.EvidenceProcess} {
		if evidence[e] == 0 {
			t.Errorf("no agent shows %q evidence: %v", e, evidence)
		}
	}
	if live != 1 {
		t.Errorf("the full live detail is on %d agents, want one", live)
	}
	if extra.Host == nil || len(extra.Host.Load) != 3 || extra.TokenRate == nil || len(extra.OrphanPorts) == 0 {
		t.Fatalf("extras: %+v", extra)
	}
	stale := 0
	for _, l := range extra.RateLimits {
		if want := core.RateLimitStale(l.UpdatedAt, at); l.Stale != want {
			t.Errorf("%s: stale %v, want %v (updated %s)", l.Harness, l.Stale, want, l.UpdatedAt)
		}
		if r, err := time.Parse(time.RFC3339, l.FiveHourResets); err != nil || !r.After(at) {
			t.Errorf("%s: five-hour reset %q is not ahead of %s", l.Harness, l.FiveHourResets, at)
		}
		if l.Stale {
			stale++
			if l.LongWindowMinutes != 43200 || core.WindowLabel(l.LongWindowMinutes, "7d") != "30d" {
				t.Errorf("%s: the stale limit must be the 30-day window: %+v", l.Harness, l)
			}
		}
	}
	if len(extra.RateLimits) != 2 || stale != 1 {
		t.Errorf("%d of %d rate limits stale, want one of two", stale, len(extra.RateLimits))
	}
}

func TestDemoAgentsFeedServesTheFixtureAroundNow(t *testing.T) {
	before := time.Now()
	list, extra, err := NewAgents().Agents(context.Background())
	after := time.Now()
	if err != nil || len(list) != 6 || len(extra.RateLimits) != 2 {
		t.Fatalf("agents=%d limits=%d err=%v", len(list), len(extra.RateLimits), err)
	}
	want := []struct {
		harness string
		pid     int
		state   core.AgentState
		source  core.AgentEvidence
	}{
		{core.HarnessClaude, 41022, core.AgentRunning, core.EvidenceMonitor},
		{core.HarnessCodex, 41310, core.AgentWaiting, core.EvidenceMonitor},
		{core.HarnessClaude, 41555, core.AgentIdle, core.EvidenceTranscript},
		{core.HarnessOpenCode, 41701, core.AgentUnknown, core.EvidenceProcess},
		{core.HarnessClaude, 0, core.AgentError, core.EvidenceTranscript},
		{core.HarnessCodex, 0, core.AgentStopped, core.EvidenceTranscript},
	}
	for i, w := range want {
		a := list[i]
		if a.Harness != w.harness || a.PID != w.pid || a.State != w.state || a.Source != w.source {
			t.Errorf("agent %d = %s/%d/%s/%s, want %+v", i, a.Harness, a.PID, a.State, a.Source, w)
		}
		if a.LastActivity != "" {
			at, err := time.Parse(time.RFC3339, a.LastActivity)
			if err != nil || at.Before(before.Add(-15*time.Minute)) || at.After(after) {
				t.Errorf("agent %d last activity %q is not just before the read", i, a.LastActivity)
			}
		}
	}
	if extra.Host == nil || extra.TokenRate == nil || len(extra.OrphanPorts) != 1 {
		t.Errorf("extras = %+v", extra)
	}
}

// Demo mode never scans: whatever roots it is given, it lists its own invented projects.
func TestDemoProjectsAreFixturesWhateverRootsWereGiven(t *testing.T) {
	want := core.ProjectDiscovery{Roots: []string{demoRoot}, Projects: []core.Project{
		{Name: "fleet", Dir: demoRoot + "/fleet", Source: "root"},
		{Name: "docs-site", Dir: demoRoot + "/docs-site", Source: "root"},
		{Name: "mobile-app", Dir: demoRoot + "/mobile-app", Source: "root"},
		{Name: "legacy-api", Dir: demoRoot + "/legacy-api", Source: "root"},
	}}
	for _, roots := range [][2][]string{{nil, nil}, {{"/home/fixture-user/code", "/srv"}, {"/recent"}}} {
		if got := NewTasks().DiscoverProjects(roots[0], roots[1]); !reflect.DeepEqual(got, want) {
			t.Errorf("roots %v: %+v, want %+v", roots, got, want)
		}
	}
}

func TestDemoProjectSnapshotsAreRelativeToNowAndOneIsUnreadable(t *testing.T) {
	if got, err := ProjectSnapshot("fleet", at); err != nil || !reflect.DeepEqual(got, TaskSnapshot(at)) {
		t.Fatalf("fleet: %+v, %v", got, err)
	}
	for name, ids := range map[string][]string{
		"docs-site":  {"ac-01", "ac-02", "ac-03"},
		"mobile-app": {"ma-07", "ma-08", "ma-09"},
	} {
		snap, err := ProjectSnapshot(name, at)
		if err != nil || snap.Tracker != name || !snap.ReadAt.Equal(at) {
			t.Fatalf("%s: %+v, %v", name, snap, err)
		}
		var got []string
		for _, i := range snap.Issues {
			got = append(got, i.ID)
			if !i.CreatedAt.Before(i.UpdatedAt) || !i.UpdatedAt.Before(at) {
				t.Errorf("%s/%s: created %s, updated %s, now %s", name, i.ID, i.CreatedAt, i.UpdatedAt, at)
			}
			for _, d := range i.Deps {
				if d.Type != "blocks" || d.DependsOn == "" {
					t.Errorf("%s/%s: dependency %+v", name, i.ID, d)
				}
			}
		}
		if !reflect.DeepEqual(got, ids) {
			t.Errorf("%s: ids %v, want %v", name, got, ids)
		}
	}
	// Two projects reuse an id on purpose: the qualified ids exist because of it.
	fleet, _ := ProjectSnapshot("fleet", at)
	docs, _ := ProjectSnapshot("docs-site", at)
	if fleet.Issues[0].ID != "ac-01" || docs.Issues[0].ID != "ac-01" || fleet.Issues[0].Title == docs.Issues[0].Title {
		t.Errorf("fleet and docs-site must share id ac-01 with different titles: %q, %q", fleet.Issues[0].Title, docs.Issues[0].Title)
	}
	for _, name := range []string{"legacy-api", "not-a-demo-project"} {
		snap, err := ProjectSnapshot(name, at)
		if err == nil || len(snap.Issues) != 0 || snap.Tracker != "" {
			t.Errorf("%s must be a project that cannot be read: %+v, %v", name, snap, err)
		}
	}
}

func TestDemoSourceForReadsEachProjectFixture(t *testing.T) {
	tasks := NewTasks()
	for _, p := range tasks.DiscoverProjects(nil, nil).Projects {
		snap, err := tasks.SourceFor(p).Snapshot(context.Background())
		if p.Name == "legacy-api" {
			if err == nil || len(snap.Issues) != 0 {
				t.Errorf("%s must not be readable: %+v, %v", p.Name, snap, err)
			}
			continue
		}
		if err != nil || snap.Tracker != p.Name || len(snap.Issues) == 0 {
			t.Errorf("%s: %+v, %v", p.Name, snap, err)
		}
	}
}

// A demo Board write goes through the same gate as a real one, and then changes nothing.
func TestDemoBoardPlansThroughTheGateAndAppliesToNothing(t *testing.T) {
	ctx := context.Background()
	b := NewBoard()
	if b.Target() != "" || b.TargetSource() != "demo data" {
		t.Fatalf("target %q from %q", b.Target(), b.TargetSource())
	}
	post := core.BoardChange{Op: core.BoardPost, Channel: "dev/web", Text: "hello", Nonce: "n1"}
	reply := core.BoardChange{Op: core.BoardReply, ID: "17", Text: "hello", Nonce: "n1"}
	for _, tc := range []struct {
		ch   core.BoardChange
		argv []string
	}{
		{post, []string{"board", "post", "dev/web", "--idempotency-key", "", "--", "hello"}},
		{reply, []string{"board", "reply", "17", "--idempotency-key", "", "--", "hello"}},
	} {
		plan, err := core.PlanBoardChange(b, tc.ch)
		if err != nil {
			t.Fatalf("%s: %v", tc.ch.Op, err)
		}
		want := append([]string(nil), tc.argv...)
		want[4] = plan.Key
		if !reflect.DeepEqual(plan.Argv, want) {
			t.Errorf("%s: argv %v, want %v", tc.ch.Op, plan.Argv, want)
		}
		if !strings.Contains(strings.Join(plan.Lines, "\n"), "(demo data)") {
			t.Errorf("%s: the plan must say the board is demo data: %v", tc.ch.Op, plan.Lines)
		}
		res, err := b.RunBoard(ctx, plan.Argv, plan.Change)
		if err != nil || res != (core.BoardResult{ID: "demo-1", Text: "hello"}) {
			t.Errorf("%s: result %+v, %v", tc.ch.Op, res, err)
		}
		if lines := b.Describe(ctx, tc.ch); lines != nil {
			t.Errorf("%s: describe %v", tc.ch.Op, lines)
		}
	}
	for name, ch := range map[string]core.BoardChange{
		"empty text":     {Op: core.BoardPost, Channel: "dev", Text: "  \n"},
		"bad channel":    {Op: core.BoardPost, Channel: "-rf", Text: "x"},
		"reply no id":    {Op: core.BoardReply, Text: "x"},
		"unsupported op": {Op: "delete", Channel: "dev", Text: "x"},
	} {
		if _, err := core.PlanBoardChange(b, ch); err == nil {
			t.Errorf("%s: the demo writer must not plan it", name)
		}
	}
	if got, err := b.Board(ctx); err != nil || !reflect.DeepEqual(got, BoardReport()) {
		t.Errorf("an applied demo write must leave the board fixtures as they were: %+v, %v", got, err)
	}
}

// ReadTask gives a confirm screen the fixture task with its blocking dependencies only.
func TestDemoReadTaskReturnsBlockingDependenciesOnly(t *testing.T) {
	got, err := NewTasks().ReadTask(context.Background(), "ac-09")
	if err != nil || got.Title != "queue attention digest" {
		t.Fatalf("%+v, %v", got, err)
	}
	if !reflect.DeepEqual(got.DependsOn, []string{"ac-12"}) {
		t.Errorf("ac-09 depends on %v, want only its blocker ac-12 (its parent-child edge is not a blocker)", got.DependsOn)
	}
}

// The provider history is anchored to the fixture, while only its read time tracks the caller.
func TestDemoTasksHistoryAnchorsEventsAndMovesReadTime(t *testing.T) {
	ctx := context.Background()
	before := time.Now()
	got, err := NewTasks().History(ctx, "ac-12", 0)
	after := time.Now()
	if err != nil || got.ID != "ac-12" || got.Truncated {
		t.Fatalf("%+v, %v", got, err)
	}
	if got.ReadAt.Before(before) || got.ReadAt.After(after) {
		t.Errorf("read at %s, want between %s and %s", got.ReadAt, before, after)
	}
	var kinds []string
	for _, ev := range got.Events {
		kinds = append(kinds, ev.Kind)
		if ev.At.After(started) {
			t.Errorf("event %+v is after the fixture anchor %s", ev, started)
		}
	}
	if !reflect.DeepEqual(kinds, []string{"commented", "commented", "status_changed", "created"}) {
		t.Fatalf("event kinds %v", kinds)
	}
	if !strings.Contains(got.Events[0].Detail, "tick interval") || got.Events[0].Actor != "ada" {
		t.Errorf("newest event = %+v", got.Events[0])
	}
	if got.Events[3].Detail != "wire the lease heartbeat" || got.Events[3].Actor != "ada" {
		t.Errorf("oldest event = %+v", got.Events[3])
	}
	if again, err := NewTasks().History(ctx, "ac-12", 0); err != nil || !reflect.DeepEqual(again.Events, got.Events) {
		t.Errorf("two reads of the demo history differ: %+v, %v", again, err)
	}
	if lim, err := NewTasks().History(ctx, "ac-12", 2); err != nil || len(lim.Events) != 2 || !lim.Truncated {
		t.Errorf("limit: %+v, %v", lim, err)
	}
	if rep, err := NewTasks().History(ctx, "zz-1", 5); err == nil || rep.ID != "" || rep.Events != nil {
		t.Errorf("an id that is not a fixture task has no history: %+v, %v", rep, err)
	}
}

func TestDemoProvidersAreSafeToReadConcurrently(t *testing.T) {
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(4)
		go func() {
			defer wg.Done()
			list, extra, err := NewAgents().Agents(ctx)
			if err != nil || len(list) != 6 || len(extra.RateLimits) != 2 {
				t.Errorf("concurrent Agents: list=%d limits=%d err=%v", len(list), len(extra.RateLimits), err)
			}
		}()
		go func() {
			defer wg.Done()
			snap, err := NewTasks().Snapshot(ctx)
			if err != nil || len(snap.Issues) != 14 {
				t.Errorf("concurrent Snapshot: issues=%d err=%v", len(snap.Issues), err)
			}
		}()
		go func() {
			defer wg.Done()
			rep, err := NewTasks().History(ctx, "ac-12", 0)
			if err != nil || len(rep.Events) != 4 {
				t.Errorf("concurrent History: events=%d err=%v", len(rep.Events), err)
			}
		}()
		go func() {
			defer wg.Done()
			rep, err := NewBoard().Board(ctx)
			if err != nil || len(rep.Channels) == 0 {
				t.Errorf("concurrent Board: %+v err=%v", rep, err)
			}
		}()
	}
	wg.Wait()
}
