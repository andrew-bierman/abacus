package serve_test

import (
	"slices"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// An empty description on an update clears it; left out or null, it is unchanged.
func TestPlanUpdateClearsADescription(t *testing.T) {
	c := startClient(t, newFixture(t).cfg)
	c.init()
	var p core.ServePlan
	c.call("plan.task.update", map[string]any{"id": "ac-12", "description": ""}).into(t, &p)
	if !slices.Contains(p.Argv, "--description=") {
		t.Fatalf("%q", p.Argv)
	}
	c.call("plan.task.update", map[string]any{"id": "ac-12", "description": nil}).wantErr(t, core.CodeUsage) // nothing to change
	var q core.ServePlan
	c.call("plan.task.update", map[string]any{"id": "ac-12", "title": "x"}).into(t, &q)
	if slices.Contains(q.Argv, "--description=") {
		t.Fatalf("%q", q.Argv)
	}
}
