package tui

import (
	"context"
	"fmt"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

// What a frame costs. Bubble Tea calls View after every message, ticks included, so this is paid while
// the cockpit is idle too. The demo benchmarks are the everyday frame; the large ones are where a view
// that draws every row and then cuts to the window shows up.

// perfModel is the cockpit on demo data, every tab loaded, at 140x40.
func perfModel(tb testing.TB, th Theme) *Model {
	tb.Helper()
	ag := demo.NewAgents()
	en := append(demoEntries(), core.Entry{Module: ag, Detection: ag.Detect(context.Background())})
	m := New(en, WithTheme(th), WithFullView(noFullView), WithAudit(&memAudit{}))
	v, err := lambe.NewDemo().Read(context.Background())
	if err != nil {
		tb.Fatal(err)
	}
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: 140, Height: 40},
		lambeViewMsg{view: v},
		boardMsg{report: demo.BoardReport()},
		leasesMsg{read: leasesRead{report: demo.LeasesReport()}},
		tasksMsg{report: demo.TasksReport()},
		taskSnapshotMsg{snap: demo.TaskSnapshot(goldenNow)},
		insightsMsg{report: demo.InsightsReport()},
		agentsMsg{report: fixtureAgents()},
	} {
		m.Update(msg)
	}
	return m
}

func perfTab(tb testing.TB, m *Model, name string) section {
	tb.Helper()
	for i, t := range m.tabs {
		if t.name == name {
			m.goTo(i)
			return inner(t.sec)
		}
	}
	tb.Fatalf("no tab %q", name)
	return nil
}

func perfTasksView(tb testing.TB, m *Model, v taskViewID) *tasksSection {
	tb.Helper()
	s := perfTab(tb, m, "Tasks").(*tasksSection)
	s.showView(v)
	return s
}

// bigSnapshot is n invented tasks: mixed statuses, priorities and people, each tenth one waiting on the one before.
func bigSnapshot(n int) core.TaskSnapshot {
	status := []string{"open", "open", "in_progress", "blocked", "closed", "deferred"}
	is := make([]core.TaskIssue, n)
	for i := range is {
		is[i] = core.TaskIssue{ID: fmt.Sprintf("t-%d", i), Title: fmt.Sprintf("invented task number %d with a title of ordinary length", i), Status: status[i%len(status)],
			Priority: i % 5, Type: core.TaskTypes[i%len(core.TaskTypes)], Assignee: fmt.Sprintf("agent-%d", i%7), CreatedAt: goldenNow.Add(-time.Duration(i) * time.Minute)}
		if i%10 == 1 {
			is[i].Deps = []core.TaskDep{{DependsOn: fmt.Sprintf("t-%d", i-1), Type: "blocks"}}
		}
	}
	return core.TaskSnapshot{ReadAt: goldenNow, Issues: is}
}

// bigInsights is the longest report the graph engine gives: five of each ranking and 100 cycles.
func bigInsights() core.InsightsReport {
	r := core.InsightsReport{Header: core.Header{Domain: core.DomainTasks, State: core.Connected}, TotalActionable: 100}
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("t-%d", i)
		r.TopPicks = append(r.TopPicks, core.Pick{ID: id, Title: "pick", Unblocks: i % 9, Reasons: []string{"it unblocks other work"}})
		r.Bottlenecks = append(r.Bottlenecks, core.Ranked{ID: id, Value: float64(5 - i)})
		r.Influencers = append(r.Influencers, core.Ranked{ID: id, Value: 1 / float64(i+1)})
	}
	for i := 0; i < 100; i++ {
		r.Cycles = append(r.Cycles, []string{fmt.Sprintf("t-%d", 2*i), fmt.Sprintf("t-%d", 2*i+1)})
	}
	return r
}

func bigBoard(n int) core.BoardReport {
	r := core.BoardReport{Header: core.Header{Domain: core.DomainBoard, State: core.Connected, Source: core.SourceLive}}
	for i := 0; i < 40; i++ {
		r.Channels = append(r.Channels, core.BoardChannel{Path: fmt.Sprintf("invented/channel-%d", i), Threads: i})
	}
	for i := 0; i < n; i++ {
		msg := core.BoardMessage{ID: fmt.Sprint(1000 + i), Channel: fmt.Sprintf("channel-%d", i%40), Author: fmt.Sprintf("agent-%d", i%7),
			At: goldenNow.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339), Text: fmt.Sprintf("invented message %d\nwith a second line", i)}
		r.Threads = append(r.Threads, core.BoardThread{Root: msg, Replies: i % 4})
		r.Tasks = append(r.Tasks, core.BoardTask{ID: fmt.Sprint(9000000 + i), Channel: msg.Channel, Text: msg.Text, State: "open", Claimant: msg.Author})
	}
	return r
}

func bigAgents(n int) core.AgentsReport {
	r := fixtureAgents()
	r.Agents = nil
	states := core.AgentStates
	for i := 0; i < n; i++ {
		pct := float64(i % 100)
		r.Agents = append(r.Agents, core.Agent{ID: fmt.Sprintf("a-%d", i), Harness: []string{core.HarnessClaude, core.HarnessCodex}[i%2], PID: i + 1, Repo: fmt.Sprintf("repo-%d", i%50), Branch: "main",
			State: states[i%len(states)], Source: core.EvidenceHook, Task: fmt.Sprintf("invented job %d", i), LastActivity: goldenNow.Add(-time.Duration(i*7919%n) * time.Minute).Format(time.RFC3339),
			ContextPct: &pct, TurnTokens: []int64{1, 5, 3, int64(i)}})
	}
	return r
}

func bigLeases(n int) core.LeasesReport {
	r := demo.LeasesReport()
	base := r.Leases
	r.Leases = nil
	for i := 0; i < n; i++ {
		l := base[i%len(base)]
		l.Resource, l.Holder = fmt.Sprintf("invented-lease-%d", i), fmt.Sprintf("agent-%d", i%7)
		r.Leases = append(r.Leases, l)
	}
	return r
}

func bigRuns(tb testing.TB, n int) lambe.View {
	v, err := lambe.NewDemo().Read(context.Background())
	if err != nil {
		tb.Fatal(err)
	}
	base := v.Snapshot.Runs
	v.Snapshot.Runs = nil
	for i := 0; i < n; i++ {
		r := base[i%len(base)]
		r.Issue = fmt.Sprintf("run-%d", i)
		v.Snapshot.Runs = append(v.Snapshot.Runs, r)
	}
	return v
}

// perfCases are the frames measured, each a cockpit ready to draw.
var perfCases = []struct {
	name  string
	build func(testing.TB, Theme) *Model
}{
	{"demo/tasks", func(tb testing.TB, th Theme) *Model { m := perfModel(tb, th); perfTab(tb, m, "Tasks"); return m }},
	{"demo/kanban", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		perfTasksView(tb, m, viewKanban)
		return m
	}},
	{"demo/graph", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		perfTasksView(tb, m, viewGraph)
		return m
	}},
	{"demo/insights", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		perfTasksView(tb, m, viewInsights)
		return m
	}},
	{"demo/board", func(tb testing.TB, th Theme) *Model { m := perfModel(tb, th); perfTab(tb, m, "Board"); return m }},
	{"demo/agents", func(tb testing.TB, th Theme) *Model { m := perfModel(tb, th); perfTab(tb, m, "Agents"); return m }},
	{"demo/leases", func(tb testing.TB, th Theme) *Model { m := perfModel(tb, th); perfTab(tb, m, "Leases"); return m }},
	{"demo/queues", func(tb testing.TB, th Theme) *Model { m := perfModel(tb, th); perfTab(tb, m, "Queues"); return m }},
	{"demo/search", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.openSearch()
		press(m, "e")
		return m
	}},
	{"kanban20k", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(taskSnapshotMsg{snap: bigSnapshot(20000)})
		perfTasksView(tb, m, viewKanban)
		return m
	}},
	{"graph20k", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(taskSnapshotMsg{snap: bigSnapshot(20000)})
		perfTasksView(tb, m, viewGraph)
		return m
	}},
	{"graphWhole20k", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(taskSnapshotMsg{snap: bigSnapshot(20000)})
		perfTasksView(tb, m, viewGraph)
		press(m, "g")
		return m
	}},
	{"insightsMax", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(taskSnapshotMsg{snap: bigSnapshot(20000)})
		m.Update(insightsMsg{report: bigInsights()})
		perfTasksView(tb, m, viewInsights)
		return m
	}},
	{"board5k", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(boardMsg{report: bigBoard(5000)})
		perfTab(tb, m, "Board")
		return m
	}},
	{"agents3k", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(agentsMsg{report: bigAgents(3000)})
		perfTab(tb, m, "Agents")
		return m
	}},
	{"agents3kByRecent", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(agentsMsg{report: bigAgents(3000)})
		perfTab(tb, m, "Agents").(*agentsSection).sortKey = 1
		return m
	}},
	{"leases3k", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(leasesMsg{read: leasesRead{report: bigLeases(3000)}})
		perfTab(tb, m, "Leases")
		return m
	}},
	{"queues3k", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(lambeViewMsg{view: bigRuns(tb, 3000)})
		perfTab(tb, m, "Queues")
		return m
	}},
	{"search20k", func(tb testing.TB, th Theme) *Model {
		m := perfModel(tb, th)
		m.Update(taskSnapshotMsg{snap: bigSnapshot(20000)})
		m.Update(boardMsg{report: bigBoard(5000)})
		m.openSearch()
		press(m, "i")
		return m
	}},
}

func perfCase(tb testing.TB, name string, th Theme) *Model {
	tb.Helper()
	for _, c := range perfCases {
		if c.name == name {
			return c.build(tb, th)
		}
	}
	tb.Fatalf("no case %q", name)
	return nil
}

// BenchmarkFrame is Model.View, the whole screen, in color.
func BenchmarkFrame(b *testing.B) {
	for _, c := range perfCases {
		b.Run(c.name, func(b *testing.B) {
			m := c.build(b, colorTheme())
			_ = m.View()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = m.View()
			}
		})
	}
}

// A frame of a long list draws the rows on screen, not every row. The budgets are allocation counts, so a
// busy machine cannot fail them, and each is well over what the frame takes and well under what drawing
// every row took (in the comments).
func TestLargeFramesDrawOnlyTheWindow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget float64
	}{
		{"kanban20k", 20_000},     // 3,400; every card: 449,000
		{"board5k", 30_000},       // 3,300; every row: 630,000
		{"agents3k", 60_000},      // 19,000; every row: 351,000
		{"leases3k", 25_000},      // windowed via lazyRows; every row: >150,000
		{"queues3k", 25_000},      // windowed via lazyRows; every row: >250,000
		{"graphWhole20k", 10_000}, // 2,500; every task shown: 17,700
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := perfCase(t, tc.name, colorTheme())
			_ = m.View()
			if got := testing.AllocsPerRun(3, func() { _ = m.View() }); got > tc.budget {
				t.Errorf("a frame took %.0f allocations (budget %.0f): rows that are off screen are being drawn", got, tc.budget)
			}
		})
	}
}

// Moving the cursor one row in a large list does not copy every row id into a fresh slice.
func TestLargeListCursorMoveAvoidsFullIDSlice(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget float64
	}{
		{"board5k", 1_000},
		{"agents3k", 1_000},
		{"leases3k", 1_000},
		{"queues3k", 1_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := perfCase(t, tc.name, colorTheme())
			_ = m.View()
			if got := testing.AllocsPerRun(5, func() {
				press(m, "j")
				press(m, "k")
			}); got > tc.budget {
				t.Errorf("cursor move took %.0f allocations (budget %.0f)", got, tc.budget)
			}
		})
	}
}

// Hints that do not fit cost nothing: the footer used to be drawn again for each one it dropped.
func TestShortHelpDoesNotRedrawForDroppedHints(t *testing.T) {
	m := perfCase(t, "demo/tasks", colorTheme())
	bs := m.ShortHelp()
	cost := func(w int) float64 { return testing.AllocsPerRun(20, func() { shortHelp(m.help, bs, w) }) }
	if whole, narrow := cost(1000), cost(40); narrow > whole {
		t.Errorf("the footer took %.0f allocations at 40 columns and %.0f with room for every hint", narrow, whole)
	}
}
