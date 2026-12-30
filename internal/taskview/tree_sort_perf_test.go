package taskview

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestCmpTextFoldMatchesLowerNaturalAndZeroAllocASCII(t *testing.T) {
	samples := []string{
		"",
		"Task 2",
		"task 10",
		"Task 02",
		"TASK 2",
		"alpha",
		"Alpha",
		"BETA-12",
		"beta-2",
		"café 2",
		"Café 10",
		"日本語 3",
		"日本語 12",
	}
	ref := func(a, b string) (int, bool) {
		switch {
		case a == "" && b == "":
			return 0, true
		case a == "":
			return 1, true
		case b == "":
			return -1, true
		}
		if c := natural(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c, false
		}
		return strings.Compare(a, b), false
	}
	for _, a := range samples {
		for _, b := range samples {
			gotC, gotM := cmpTextFold(a, b)
			wantC, wantM := ref(a, b)
			if gotC != wantC || gotM != wantM {
				t.Errorf("cmpTextFold(%q, %q) = (%d, %v), want (%d, %v)", a, b, gotC, gotM, wantC, wantM)
			}
		}
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_, _ = cmpTextFold("Task 2: wire the thing", "task 10: wire the thing")
	}); allocs != 0 {
		t.Errorf("cmpTextFold ASCII allocated %.0f times, want 0", allocs)
	}
}

func TestSortRowsTitleZeroAllocASCII(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	snap := core.TaskSnapshot{
		ReadAt: now,
		Issues: []core.TaskIssue{
			{ID: "t-10", Title: "Task 10", Status: "open", Priority: 2, Type: "task"},
			{ID: "t-2", Title: "task 2", Status: "open", Priority: 1, Type: "feature"},
			{ID: "t-3", Title: "Task 2", Status: "open", Priority: 1, Type: "bug"},
			{ID: "t-1", Title: "", Status: "open", Priority: 0, Type: "epic"},
		},
	}
	v := Build(snap, now)
	rows := make([]*row, len(v.rows))
	for i := range v.rows {
		rows[i] = &v.rows[i]
	}
	orig := slices.Clone(rows)
	if allocs := testing.AllocsPerRun(50, func() {
		copy(rows, orig)
		sortRows(rows, Sort{Key: SortTitle})
	}); allocs != 0 {
		t.Errorf("sortRows(SortTitle) on ASCII rows allocated %.0f times, want 0", allocs)
	}
	gotIDs := []string{rows[0].ID, rows[1].ID, rows[2].ID, rows[3].ID}
	wantIDs := []string{"t-3", "t-2", "t-10", "t-1"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Errorf("SortTitle order = %v, want %v", gotIDs, wantIDs)
	}
}

func TestForestCachedAndConcurrentSafe(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	snap := core.TaskSnapshot{
		ReadAt: now,
		Issues: []core.TaskIssue{
			{ID: "c1", Title: "cycle 1", Status: "open", Deps: []core.TaskDep{{DependsOn: "c2", Type: "parent-child"}}},
			{ID: "c2", Title: "cycle 2", Status: "open", Deps: []core.TaskDep{{DependsOn: "c1", Type: "parent-child"}}},
			{ID: "epic", Title: "epic", Status: "open"},
			{ID: "kid1", Title: "kid 1", Status: "open", Deps: []core.TaskDep{{DependsOn: "epic", Type: "parent-child"}}},
			{ID: "kid2", Title: "kid 2", Status: "open", Deps: []core.TaskDep{{DependsOn: "kid1", Type: "parent-child"}}},
			{ID: "orphan", Title: "orphan", Status: "open", Deps: []core.TaskDep{{DependsOn: "missing", Type: "parent-child"}}},
		},
	}
	v := Build(snap, now)
	wantFoldable := []string{"c1", "epic", "kid1"}
	wantCycles := []string{"c1"}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := v.Foldable(); !slices.Equal(got, wantFoldable) {
				t.Errorf("Foldable() = %v, want %v", got, wantFoldable)
			}
			rep := v.Tree(TreeOptions{
				ListOptions: ListOptions{Preset: PresetAll},
				Folded:      map[string]bool{"epic": true},
			})
			if rep.Orphans != 1 || !slices.Equal(rep.ParentCycles, wantCycles) || rep.Folded != 1 {
				t.Errorf("Tree() orphans=%d cycles=%v folded=%d", rep.Orphans, rep.ParentCycles, rep.Folded)
			}
			// Mutating ParentCycles on a returned report must not corrupt the cached forest.
			if len(rep.ParentCycles) > 0 {
				rep.ParentCycles[0] = "mutated"
			}
		}()
	}
	wg.Wait()

	rep := v.Tree(TreeOptions{ListOptions: ListOptions{Preset: PresetAll}})
	if !slices.Equal(rep.ParentCycles, wantCycles) {
		t.Errorf("cached ParentCycles mutated: got %v, want %v", rep.ParentCycles, wantCycles)
	}
}
