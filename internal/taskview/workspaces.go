package taskview

import (
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// WorkspacesReport is the per-workspace table and its totals, from one scan and the reads of what it found.
// The merged snapshot is the one MergeProjects made of those reads.
func WorkspacesReport(disc core.ProjectDiscovery, reads []core.ProjectRead, merged core.TaskSnapshot, now time.Time, demo bool) core.WorkspacesReport {
	r := core.WorkspacesReport{Roots: disc.Roots, Truncated: disc.Truncated, Notes: disc.Notes, Demo: demo}
	if r.Roots == nil {
		r.Roots = []string{}
	}
	r.Workspaces = make([]core.ProjectInfo, 0, len(reads))
	for _, pr := range reads {
		in := core.ProjectInfo{Name: pr.Project.Name, Dir: pr.Project.Dir, Source: pr.Project.Source, State: "ready", LambeConfig: pr.Project.LambeConfig, LeaseConfig: pr.Project.LeaseConfig}
		if pr.Err != nil {
			in.State, in.Error = "error", core.Sanitize(pr.Err.Error())
		} else {
			v := Build(pr.Snapshot, now)
			c := v.Counts()
			in.Tasks, in.Ready = c.Total, c.Ready
			in.Open = c.Open + c.InProgress
			in.Blocked = v.List(ListOptions{Preset: PresetBlocked}).Matched
		}
		r.Workspaces = append(r.Workspaces, in)
	}
	r.Totals = Build(merged, now).Counts()
	return r
}
