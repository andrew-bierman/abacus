package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

// What a key and a refresh cost on the event loop with 20,000 tasks, as allocations: the count does not
// depend on how busy the machine is. The draw is not part of these numbers.

const manyN = 20000

func allocsOf(m tea.Model, msg tea.Msg) float64 {
	return testing.AllocsPerRun(5, func() { m.Update(msg) })
}

func TestMovingTheSelectionCostsTheSameWithManyTasks(t *testing.T) {
	small, big := manyTasks(t, 100, 120, 36), manyTasks(t, manyN, 120, 36)
	for name, msg := range map[string]tea.Msg{
		"down":  runeKey("j"),
		"up":    tea.KeyMsg{Type: tea.KeyUp},
		"wheel": mouseEv(tea.MouseButtonWheelDown, 10, 10),
		"held":  runeKey("jjjj"),
	} {
		a, b := allocsOf(small, msg), allocsOf(big, msg)
		t.Logf("%s: %.0f allocations with 100 tasks, %.0f with %d", name, a, b, manyN)
		if b > a+5 {
			t.Errorf("%s: %.0f allocations with %d tasks, %.0f with 100", name, b, manyN, a)
		}
	}
}

// A resize drag and the summary's own refresh arrive many times a second or a minute and change no row: neither
// may list 20,000 tasks again.
func TestAResizeAndASummaryReadDoNotListTheTasksAgain(t *testing.T) {
	m := manyTasks(t, 200, 120, 36)
	s := tasksSec(m)
	first := &s.list.rep.Rows[0]
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	if &s.list.rep.Rows[0] != first {
		t.Error("a resize filtered and sorted a flat list again")
	}
	if items := s.wsItems(); items != nil {
		t.Errorf("%d tasks were listed for a workspace that is not there", len(items))
	}
}

func BenchmarkInput20k(b *testing.B) {
	m := manyTasks(b, manyN, 120, 36)
	s := tasksSec(m)
	snap := s.live.snap
	run := func(name string, m tea.Model, msgs ...tea.Msg) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				m.Update(msgs[i%len(msgs)])
			}
		})
	}
	run("down", m, runeKey("j"))
	run("resize", m, tea.WindowSizeMsg{Width: 121, Height: 36}, tea.WindowSizeMsg{Width: 120, Height: 36})
	run("summary", m, tasksMsg{report: core.TasksReport{Counts: core.TaskCounts{Total: manyN}}})
	run("snapshot", m, taskSnapshotMsg{snap: snap})
	run("unchanged", m, tasksPollMsg{})
	m = press(m, "/")
	run("filter-key", m, runeKey("t"), tea.KeyMsg{Type: tea.KeyBackspace})
	m = press(m, "esc")
	b.Run("search-open", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			press(press(m, "ctrl+k"), "esc")
		}
	})
	m = press(m, "ctrl+k")
	run("search-key", m, runeKey("t"), tea.KeyMsg{Type: tea.KeyBackspace})
	b.Run("search-unchanged-check", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			s.live.checkedFor = s.list.readAt
			s.live.checkedAt = s.list.readAt.Add(1 + s.live.checkedAt.Sub(s.list.readAt))
			m.Update(insightsMsg{})
		}
	})
}
