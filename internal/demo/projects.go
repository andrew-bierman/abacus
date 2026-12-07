package demo

import (
	"context"
	"errors"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The demo global view: invented projects under an invented root, never read from disk. Two of them reuse an
// id ("ac-01") on purpose, so the qualified ids show why they exist, and one cannot be read, so the
// per-project error shows too.

const demoRoot = "/demo/projects"

var demoProjects = []string{"fleet", "docs-site", "mobile-app", "legacy-api"}

// DiscoverProjects lists the demo projects whatever roots were given: demo mode never scans.
func (Tasks) DiscoverProjects(_, _ []string) core.ProjectDiscovery {
	d := core.ProjectDiscovery{Roots: []string{demoRoot}}
	for _, n := range demoProjects {
		d.Projects = append(d.Projects, core.Project{Name: n, Dir: demoRoot + "/" + n, Source: "root"})
	}
	return d
}

// SourceFor reads one demo project from its fixture.
func (Tasks) SourceFor(p core.Project) core.TaskSource { return projectFixture{p.Name} }

type projectFixture struct{ name string }

func (f projectFixture) Snapshot(context.Context) (core.TaskSnapshot, error) {
	return ProjectSnapshot(f.name, time.Now())
}

// ProjectSnapshot is the demo tracker of one demo project.
func ProjectSnapshot(name string, now time.Time) (core.TaskSnapshot, error) {
	ago := func(h float64) time.Time { return now.Add(-time.Duration(h * float64(time.Hour))) }
	t := func(id, title, status string, prio int, typ, who string, created float64, labels []string, deps ...core.TaskDep) core.TaskIssue {
		return core.TaskIssue{ID: id, Title: title, Status: status, Priority: prio, Type: typ, Assignee: who, Labels: labels,
			CreatedAt: ago(created), UpdatedAt: ago(created / 3), Deps: deps}
	}
	blocks := func(id string) core.TaskDep { return core.TaskDep{DependsOn: id, Type: "blocks"} }
	switch name {
	case "fleet":
		return TaskSnapshot(now), nil
	case "docs-site":
		return core.TaskSnapshot{ReadAt: now, Tracker: name, Issues: []core.TaskIssue{
			t("ac-01", "migrate the docs to the new theme", "in_progress", 1, "epic", "ada", 24*10, []string{"docs"}),
			t("ac-02", "fix broken links in the guide", "open", 2, "bug", "", 24*6, []string{"docs"}, blocks("ac-01")),
			t("ac-03", "add a search box", "open", 3, "feature", "mei", 24*3, []string{"docs", "ui"}),
		}}, nil
	case "mobile-app":
		return core.TaskSnapshot{ReadAt: now, Tracker: name, Issues: []core.TaskIssue{
			t("ma-07", "crash on resume from background", "open", 0, "bug", "mei", 24*2, []string{"ios"}),
			t("ma-08", "dark mode for the settings sheet", "open", 2, "feature", "", 24*5, []string{"ui"}),
			t("ma-09", "ship build 42", "blocked", 1, "task", "ada", 24, nil, blocks("ma-07")),
		}}, nil
	}
	return core.TaskSnapshot{}, errors.New("not readable: .beads is owned by another user")
}
