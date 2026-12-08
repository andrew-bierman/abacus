package taskview

import (
	"errors"
	"fmt"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// WorkspacesReport is the per-workspace table and its totals, from one scan and the reads of what it found.
// The merged snapshot is the one MergeProjects made of those reads.
func WorkspacesReport(disc core.ProjectDiscovery, reads []core.ProjectRead, merged core.TaskSnapshot, now time.Time, demo bool) core.WorkspacesReport {
	r := core.WorkspacesReport{Roots: disc.Roots, Truncated: disc.Truncated, Excluded: disc.Excluded, Notes: disc.Notes, Demo: demo}
	if r.Roots == nil {
		r.Roots = []string{}
	}
	r.Workspaces = make([]core.ProjectInfo, 0, len(reads))
	late := 0
	for _, pr := range reads {
		if errors.Is(pr.Err, core.ErrNotRead) {
			late++
		}
		in := core.ProjectInfo{Name: pr.Project.Name, Dir: pr.Project.Dir, Source: pr.Project.Source, State: "ready", LambeConfig: pr.Project.LambeConfig, LeaseConfig: pr.Project.LeaseConfig}
		if pr.Err != nil {
			in.State, in.Error = "error", core.Sanitize(pr.Err.Error())
			if d := core.DiagnoseTracker(pr.Project.Dir, pr.Err); d.Kind != "" {
				in.Problem, in.Suggest = d.Kind, d.Suggest
			}
		} else {
			v := Build(pr.Snapshot, now)
			c := v.Counts()
			in.Tasks, in.Ready = c.Total, c.Ready
			in.Open = c.Open + c.InProgress
			in.Blocked = v.List(ListOptions{Preset: PresetBlocked}).Matched
		}
		r.Workspaces = append(r.Workspaces, in)
	}
	if late > 0 { // what was read is kept: a rerun carries on from there
		r.Notes = append(append([]string(nil), r.Notes...), fmt.Sprintf("%d workspaces were not read before the time limit; run again to read the rest (what was read is kept)", late))
	}
	r.Totals = Build(merged, now).Counts()
	return r
}
