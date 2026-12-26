package taskview

import (
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The rules observed in bd 1.3.4 (internal/bd's parity test runs them against the real tool): a waits-for
// gate holds while the target has an unclosed child, whatever the target's status.
func TestWaitsForFollowsTheSpawnersChildren(t *testing.T) {
	export := func(spawner, one, two, gate string) string {
		child := func(id, status string) string {
			if status == "" {
				return ""
			}
			return `{"id":"` + id + `","status":"` + status + `","dependencies":[{"depends_on_id":"s","type":"parent-child"}]}` + "\n"
		}
		return `{"id":"s","status":"` + spawner + `"}` + "\n" + child("c1", one) + child("c2", two) +
			`{"id":"w","status":"open","dependencies":[{"depends_on_id":"s","type":"waits-for","metadata":"{\"gate\": \"` + gate + `\"}"}]}` + "\n" +
			`{"id":"wk","status":"open","dependencies":[{"depends_on_id":"w","type":"parent-child"}]}` + "\n"
	}
	for _, tc := range []struct {
		name, spawner, one, two, gate string
		held                          bool
	}{
		{"no children", "open", "", "", "all-children", false},
		{"open children", "open", "open", "open", "all-children", true},
		{"one of two closed", "open", "closed", "open", "all-children", true},
		{"spawner closed, child open", "closed", "closed", "open", "all-children", true},
		{"every child closed, spawner open", "open", "closed", "closed", "all-children", false},
		{"pinned child", "open", "pinned", "", "all-children", false},
		{"any: none closed", "open", "open", "open", "any-children", true},
		{"any: one closed", "open", "closed", "open", "any-children", false},
	} {
		snap, err := Parse(strings.NewReader(export(tc.spawner, tc.one, tc.two, tc.gate)), time.Now(), "t")
		if err != nil {
			t.Fatal(err)
		}
		v := Build(snap, time.Now())
		for _, id := range []string{"w", "wk"} { // a child of the waiter inherits the hold
			if r := getRow(t, v, id); r.Ready == tc.held || r.Blocked != tc.held {
				t.Errorf("%s: %s ready=%v blocked=%v, held should be %v", tc.name, id, r.Ready, r.Blocked, tc.held)
			}
		}
		if d, _ := v.Detail("w"); tc.held && (len(d.BlockedBy) != 1 || d.BlockedBy[0].ID != "s") {
			t.Errorf("%s: the detail does not name the gate: %+v", tc.name, d.BlockedBy)
		}
	}
}

// The gate survives the merge of several workspaces.
func TestWaitsForGateSurvivesMergingWorkspaces(t *testing.T) {
	snap := core.MergeProjects([]core.ProjectRead{{Project: core.Project{Name: "p"}, Snapshot: core.TaskSnapshot{Issues: []core.TaskIssue{
		{ID: "w", Status: "open", Deps: []core.TaskDep{{DependsOn: "s", Type: "waits-for", Gate: core.GateAnyChildren}}},
	}}}})
	if d := snap.Issues[0].Deps[0]; d.Gate != core.GateAnyChildren || d.DependsOn != core.QualifiedID("p", "s") {
		t.Fatalf("merged dependency %+v", d)
	}
}
