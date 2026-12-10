package serve_test

import (
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A task of the All workspaces list is PROJECT:id; every call that takes an id reads and writes that project's tracker.
func qualifiedClient(t *testing.T) *client {
	t.Helper()
	f := newFixture(t)
	f.cfg.Demo = true
	f.cfg.BuildFor = func(string) *core.Registry { return f.cfg.Build() }
	c := startClient(t, f.cfg)
	c.init()
	return c
}

func TestQualifiedIDsReachTheirProject(t *testing.T) {
	c := qualifiedClient(t)
	var d struct {
		Row struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"row"`
	}
	c.call("tasks.show", map[string]any{"id": "docs-site:ac-02"}).into(t, &d)
	if d.Row.ID != "docs-site:ac-02" || d.Row.Title != "fix broken links in the guide" {
		t.Errorf("show of a qualified id: %+v", d)
	}
	var g struct {
		Focus string `json:"focus"`
		Nodes []struct {
			ID string `json:"id"`
		} `json:"nodes"`
	}
	c.call("tasks.graph", map[string]any{"id": "docs-site:ac-02"}).into(t, &g)
	if g.Focus != "docs-site:ac-02" || len(g.Nodes) != 2 { // ac-02 waits for ac-01: the project's own graph
		t.Errorf("graph of a qualified id: %+v", g)
	}
	var h struct {
		ID string `json:"id"`
	}
	c.call("tasks.history", map[string]any{"id": "docs-site:ac-02"}).into(t, &h)
	if h.ID != "docs-site:ac-02" {
		t.Errorf("history of a qualified id: %+v", h)
	}
}

func TestQualifiedWritesStayInOneProject(t *testing.T) {
	c := qualifiedClient(t)
	p := plan(t, c, "plan.task.comment", map[string]any{"id": "fleet:ac-12", "text": "hello"})
	if strings.Join(p.Context, "|") != "Project: fleet" || strings.Contains(strings.Join(p.Argv, " "), "fleet:") {
		t.Errorf("a write carries the project and the bare id: %+v", p)
	}
	for name, tc := range map[string]struct {
		method string
		params map[string]any
		want   string
	}{
		"batch across projects": {"plan.tasks.bulk", map[string]any{"ids": []string{"fleet:ac-12", "docs-site:ac-01"}, "op": "close"}, "one project"},
		"dependency across":     {"plan.task.dep-add", map[string]any{"id": "fleet:ac-30", "blocked_by": "docs-site:ac-01"}, "one project"},
		"no such project":       {"plan.task.comment", map[string]any{"id": "nope:ac-12", "text": "x"}, "no project"},
		"unreadable project":    {"tasks.show", map[string]any{"id": "legacy-api:ac-01"}, "not readable"},
	} {
		if m := c.call(tc.method, tc.params); m.Error == nil || !strings.Contains(m.Error.Message, tc.want) {
			t.Errorf("%s: want a refusal mentioning %q, got %+v", name, tc.want, m)
		}
	}
	// the same batch inside one project plans
	plan(t, c, "plan.tasks.bulk", map[string]any{"ids": []string{"fleet:ac-12", "fleet:ac-03"}, "op": "close"})
}

func TestNewTaskGoesToTheChosenProject(t *testing.T) {
	c := qualifiedClient(t)
	p := plan(t, c, "plan.task.create", map[string]any{"title": "new thing", "project": "docs-site"})
	if strings.Join(p.Context, "|") != "Project: docs-site" {
		t.Errorf("a new task in a chosen project names it: %+v", p)
	}
	for name, tc := range map[string]struct{ project, want string }{
		"no such project": {"nope", "no project"},
	} {
		if m := c.call("plan.task.create", map[string]any{"title": "x", "project": tc.project}); m.Error == nil || !strings.Contains(m.Error.Message, tc.want) {
			t.Errorf("%s: want a refusal mentioning %q, got %+v", name, tc.want, m)
		}
	}
}
