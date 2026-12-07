package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// The global view on the command line: --all reads every tracker under the roots (--root DIR, ABACUS_ROOTS or the
// "roots" setting) instead of one. It only reads. See docs/design/2026-12-07-plan-global-view.md.

// bindAll registers --all and --root on a command that has a global form.
func (o *Options) bindAll(fs *flag.FlagSet) {
	fs.BoolVar(&o.All, "all", false, "read every workspace under the roots instead of one tracker (read only)")
	fs.Func("root", "a folder to scan for workspaces (repeatable; needs --all; wins over ABACUS_ROOTS and the roots setting)", func(v string) error {
		o.Roots = append(o.Roots, v)
		return nil
	})
}

// checkAll refuses the combinations that would widen or blur a read.
func (o *Options) checkAll(d Deps) (code int, ok bool) {
	switch {
	case len(o.Roots) > 0 && !o.All:
		fmt.Fprintln(d.Err, "--root needs --all (without it a single tracker is read)")
	case o.All && o.Tracker != "":
		fmt.Fprintln(d.Err, "--all and --tracker are opposites: --tracker reads one tracker, --all reads every workspace")
	default:
		return 0, true
	}
	return core.ExitUsage, false
}

// globalRead is everything the global view read: what was scanned, each project's outcome, and the merged
// snapshot the usual task views are built from.
type globalRead struct {
	Disc  core.ProjectDiscovery
	Reads []core.ProjectRead
	Snap  core.TaskSnapshot
}

// readGlobal scans the roots and reads every project (a few at a time). A project that cannot be read is
// reported, not fatal; the call fails only when there is nothing to scan or nothing was found.
func readGlobal(ctx context.Context, d Deps, o Options, entries []core.Entry) (globalRead, int, bool) {
	ps := core.ResolveProviders(entries).Projects
	if ps == nil {
		return globalRead{}, failf(d, core.CodeNotConnected, "workspaces: not connected. %s\n", core.HowToConnectFor(core.DomainTasks)), false
	}
	var roots, extra []string
	if !o.Demo {
		cwd, _ := os.Getwd()
		eff, err := core.LoadEffective(d.configStoreOrDefault(), cwd)
		if err != nil {
			return globalRead{}, failf(d, core.CodeFor(err), "workspaces: %v\n", err), false
		}
		if roots, err = core.ResolveRoots(o.Roots, d.getenv("ABACUS_ROOTS"), eff.Config); err != nil {
			fmt.Fprintf(d.Err, "workspaces: %v\n", err)
			return globalRead{}, core.ExitUsage, false
		}
		if len(o.Roots) == 0 { // an explicit --root means exactly those folders
			for _, t := range core.DefaultRecentTrackers().List() {
				extra = append(extra, t.Dir)
			}
		}
	}
	g := globalRead{Disc: ps.DiscoverProjects(roots, extra)}
	g.Reads = core.ReadProjects(ctx, g.Disc.Projects, ps.SourceFor)
	g.Snap = core.MergeProjects(g.Reads)
	if now := d.now(); g.Snap.ReadAt.IsZero() {
		g.Snap.ReadAt = now
	}
	return g, 0, true
}

func (d Deps) configStoreOrDefault() core.ConfigStore {
	st, _ := configStore(d)
	return st
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// workspacesReport is the per-project table and its totals.
func (g globalRead) report(now time.Time, demo bool) core.WorkspacesReport {
	r := core.WorkspacesReport{Roots: g.Disc.Roots, Truncated: g.Disc.Truncated, Notes: g.Disc.Notes, Workspaces: []core.ProjectInfo{}, Demo: demo}
	if r.Roots == nil {
		r.Roots = []string{}
	}
	r.Workspaces = g.infos(now)
	r.Totals = taskview.Build(g.Snap, now).Counts()
	return r
}

func (g globalRead) infos(now time.Time) []core.ProjectInfo {
	out := make([]core.ProjectInfo, 0, len(g.Reads))
	for _, pr := range g.Reads {
		in := core.ProjectInfo{Name: pr.Project.Name, Dir: pr.Project.Dir, Source: pr.Project.Source, State: "ready"}
		if pr.Err != nil {
			in.State, in.Error = "error", core.Sanitize(pr.Err.Error())
		} else {
			v := taskview.Build(pr.Snapshot, now)
			c := v.Counts()
			in.Tasks, in.Ready = c.Total, c.Ready
			in.Open = c.Open + c.InProgress
			in.Blocked = v.List(taskview.ListOptions{Preset: taskview.PresetBlocked}).Matched
		}
		out = append(out, in)
	}
	return out
}

// runWorkspaces is `abacus workspaces [--root DIR] [--json] [--demo]`: the trackers found under the roots with
// their counts and whether they could be read. It is the global view's table of contents.
func runWorkspaces(rest []string, d Deps) int {
	fs := newFlagSet("workspaces")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	var o Options
	o.bind(fs, false, true)
	fs.Func("root", "a folder to scan for workspaces (repeatable; wins over ABACUS_ROOTS and the roots setting)", func(v string) error {
		o.Roots = append(o.Roots, v)
		return nil
	})
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "workspaces: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	ctx, cancel := d.withTimeout(globalTimeout)
	defer cancel()
	o.All = true
	g, code, ok := readGlobal(ctx, d, o, d.detect(ctx, o))
	if !ok {
		return code
	}
	rep := g.report(d.now(), o.Demo)
	if *asJSON {
		jsonOut(d.Out, rep)
		return core.ExitOK
	}
	renderWorkspaces(d.Out, rep)
	return core.ExitOK
}

// globalTimeout bounds a whole global read: every project gets its own read deadline inside it.
const globalTimeout = 2 * time.Minute

func renderWorkspaces(w io.Writer, r core.WorkspacesReport) {
	fmt.Fprintf(w, "Workspaces  %d  (%d tasks, %d ready)\n", len(r.Workspaces), r.Totals.Total, r.Totals.Ready)
	for _, n := range r.Notes {
		fmt.Fprintf(w, "  note: %s\n", core.Sanitize(n))
	}
	if r.Truncated {
		fmt.Fprintln(w, "  note: a scan limit was reached; the list may be incomplete")
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WORKSPACE\tTASKS\tOPEN\tREADY\tBLOCKED\tSTATE")
	for _, p := range r.Workspaces {
		state := p.State
		if p.Error != "" {
			state = "error: " + p.Error
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n", p.Name, p.Tasks, p.Open, p.Ready, p.Blocked, state)
	}
	_ = tw.Flush()
}

// runTasksSummaryAll is `tasks summary --all`: the counts of every workspace added up, then each one's.
func runTasksSummaryAll(d Deps, o Options, asJSON bool) int {
	ctx, cancel := d.withTimeout(globalTimeout)
	defer cancel()
	g, code, ok := readGlobal(ctx, d, o, d.detect(ctx, o))
	if !ok {
		return code
	}
	now := d.now()
	wr := g.report(now, o.Demo)
	v := taskview.Build(g.Snap, now)
	rep := core.TasksReport{
		Header:     core.Header{Domain: core.DomainTasks, Title: "Tasks", State: core.Connected, Summary: fmt.Sprintf("%d workspaces, %d tasks, %d ready", len(wr.Workspaces), wr.Totals.Total, wr.Totals.Ready)},
		Counts:     wr.Totals,
		Workspaces: wr.Workspaces,
	}
	for _, r := range v.List(taskview.ListOptions{Sort: taskview.Sort{Key: taskview.SortUpdated, Desc: true}}).Rows {
		if len(rep.Recent) == 8 {
			break
		}
		rep.Recent = append(rep.Recent, core.Task{ID: r.ID, Title: r.Title, Status: r.Status, Priority: r.Priority, Type: r.Type, Assignee: r.Assignee, UpdatedAt: r.UpdatedAt})
	}
	if asJSON {
		jsonOut(d.Out, rep)
		return core.ExitOK
	}
	renderTasks(d.Out, rep)
	renderWorkspaces(d.Out, wr)
	return core.ExitOK
}
