package taskview

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

// scaleSnapshot is n invented tasks shaped like a busy fleet (about two thirds closed, a quarter blocked by a
// neighbour), for the benchmarks and budgets of docs/scale.md.
func scaleSnapshot(n int) core.TaskSnapshot {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	is := make([]core.TaskIssue, n)
	for i := range is {
		st := "open"
		switch i % 8 {
		case 0, 1, 2, 3, 4:
			st = "closed"
		case 5:
			st = "in_progress"
		}
		is[i] = core.TaskIssue{ID: fmt.Sprintf("w%02d-%05d", i%90, i), Title: fmt.Sprintf("Task %d: wire the thing for workspace %d", i, i%90), Description: "A short description of the work.",
			Status: st, Priority: i % 5, Type: "task", Assignee: fmt.Sprintf("agent-%d", i%53), Labels: []string{"perf", fmt.Sprintf("l%d", i%7)},
			CreatedAt: now.Add(-time.Duration(i) * time.Hour), UpdatedAt: now.Add(-time.Duration(i) * time.Minute), Workspace: fmt.Sprintf("ws%02d", i%90)}
		if i%4 == 3 && i > 8 {
			is[i].Deps = []core.TaskDep{{DependsOn: is[i-4].ID, Type: "blocks"}}
			is[i].HasReportedDeps, is[i].ReportedDeps = true, 1
		}
	}
	return core.TaskSnapshot{Issues: is, ReadAt: now, Tracker: "all workspaces"}
}

func BenchmarkScale20kBuild(b *testing.B) {
	s := scaleSnapshot(20000)
	now := s.ReadAt
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		Build(s, now)
	}
}

func BenchmarkScale20kListJSON(b *testing.B) {
	s := scaleSnapshot(20000)
	v := Build(s, s.ReadAt)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r := v.List(ListOptions{Preset: PresetAll})
		if _, err := json.Marshal(r); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkScale20kFilter(b *testing.B) {
	s := scaleSnapshot(20000)
	v := Build(s, s.ReadAt)
	q, _ := query.Parse("perf agent-3")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v.List(ListOptions{Query: q, Preset: PresetAll})
	}
}

func BenchmarkScale20kState(b *testing.B) {
	s := scaleSnapshot(20000)
	v := Build(s, s.ReadAt)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v.State()
	}
}
