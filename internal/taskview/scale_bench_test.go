package taskview

import (
	"bytes"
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

// scaleExport is n records in the tracker's export form (one JSON object per line), with the free text a real
// tracker carries: description, notes and a comment, one of them over several lines.
func scaleExport(n int) []byte {
	var b bytes.Buffer
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `{"id":"w%02d-%05d","title":"Task %d: wire the thing","description":"A description of the work.\nSecond line.","notes":"Notes on what was tried.\nMore notes.","status":"open","priority":%d,"issue_type":"task","owner":"agent-%d","created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-08T10:00:00Z","labels":["perf"],"comments":[{"author":"a","text":"A comment.","created_at":"2026-12-02T10:00:00Z"}]}`+"\n", i%90, i, i, i%5, i%53)
	}
	return b.Bytes()
}

func BenchmarkScale20kParse(b *testing.B) {
	raw := scaleExport(20000)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(bytes.NewReader(raw), time.Time{}, "w"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkScale20kSortTitle(b *testing.B) {
	s := scaleSnapshot(20000)
	v := Build(s, s.ReadAt)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v.List(ListOptions{Preset: PresetAll, Sort: Sort{Key: SortTitle}})
	}
}

func BenchmarkScale20kTree(b *testing.B) {
	s := scaleSnapshot(20000)
	for i := range s.Issues {
		if i%10 != 0 {
			s.Issues[i].Deps = append(s.Issues[i].Deps, core.TaskDep{DependsOn: s.Issues[i-i%10].ID, Type: "parent-child"})
		}
	}
	v := Build(s, s.ReadAt)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		v.Tree(TreeOptions{ListOptions: ListOptions{Preset: PresetAll}})
	}
}

// BenchmarkScale20kDiff compares two separate reads of a tracker in which one task changed: every refresh.
func BenchmarkScale20kDiff(b *testing.B) {
	raw := scaleExport(20000)
	read := func() core.TaskSnapshot {
		s, err := Parse(bytes.NewReader(raw), time.Time{}, "w")
		if err != nil {
			b.Fatal(err)
		}
		return s
	}
	old, cur := read(), read()
	cur.Issues[7].Title = "Renamed"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if d := Diff(old, cur); len(d.Changed) != 1 {
			b.Fatal(d)
		}
	}
}

// BenchmarkScale20kBuildWideEpic is one epic with 10,000 finished blockers and 10,000 open children: each child asks
// whether its parent is held.
func BenchmarkScale20kBuildWideEpic(b *testing.B) {
	s := wideEpic(10000)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		Build(s, s.ReadAt)
	}
}

func wideEpic(n int) core.TaskSnapshot {
	epic := core.TaskIssue{ID: "epic", Status: "open"}
	is := make([]core.TaskIssue, 0, 2*n+1)
	for i := range n {
		gate, kid := fmt.Sprintf("gate-%05d", i), fmt.Sprintf("kid-%05d", i)
		epic.Deps = append(epic.Deps, core.TaskDep{DependsOn: gate, Type: "blocks"})
		is = append(is, core.TaskIssue{ID: gate, Status: "closed"},
			core.TaskIssue{ID: kid, Status: "open", Deps: []core.TaskDep{{DependsOn: "epic", Type: "parent-child"}}})
	}
	return core.TaskSnapshot{Issues: append(is, epic), ReadAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
}
