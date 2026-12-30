package cli

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"github.com/andrew-bierman/abacus/internal/brand"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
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
	return readGlobalWith(ctx, d, o, entries, nil)
}

func readGlobalWith(ctx context.Context, d Deps, o Options, entries []core.Entry, afterValidate func()) (globalRead, int, bool) {
	ps := core.ResolveProviders(entries).Projects
	if ps == nil {
		return globalRead{}, failf(d, core.CodeNotConnected, "workspaces: not connected. %s\n", core.HowToConnectFor(core.DomainTasks)), false
	}
	roots, extra, rules, code, ok := scanRoots(d, o)
	if !ok {
		return globalRead{}, code, false
	}
	if afterValidate != nil {
		afterValidate()
	}
	g := globalRead{Disc: rules.Apply(ps.DiscoverProjects(roots, append(extra, rules.IncludedDirs()...)))}
	var store core.SnapshotStore
	if !o.Demo { // demo is never kept on disk
		store = core.DefaultSnapshotStore(d.Version, d.getenv)
	}
	g.Reads = core.ReadProjectsCached(ctx, g.Disc.Projects, ps.SourceFor, store, progressTo(d.Err))
	if ds, ok := store.(core.DiskSnapshotStore); ok && ctx.Err() == nil && !g.Disc.Truncated && len(o.Roots) == 0 { // an explicit --root saw only those folders: the rest are not gone
		ds.Prune(projectDirs(g.Disc.Projects)) // a complete read: forget workspaces that are gone
	}
	g.Snap = core.MergeProjects(g.Reads)
	if now := d.now(); g.Snap.ReadAt.IsZero() {
		g.Snap.ReadAt = now
	}
	return g, 0, true
}

func projectDirs(ps []core.Project) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Dir
	}
	return out
}

// progressTo draws "reading workspaces 12/1000" on one line of w, only when w is a terminal and the read is
// long enough to matter (more than a handful of workspaces); nothing is written to a pipe or a file.
func progressTo(w io.Writer) core.ReadProgress {
	f, ok := w.(*os.File)
	if !ok {
		return nil
	}
	if fi, err := f.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	return func(done, total int) {
		if total < 20 {
			return
		}
		if done == total {
			fmt.Fprint(w, "\r\033[K")
			return
		}
		if done%10 == 0 {
			fmt.Fprintf(w, "\rreading workspaces %d/%d", done, total)
		}
	}
}

// scanRoots is what the global view scans: the folders from --root, ABACUS_ROOTS or the roots setting,
// plus (unless --root was given) the trackers opened recently, and the exclude and include settings.
func scanRoots(d Deps, o Options) (roots, extra []string, rules core.ScanRules, code int, ok bool) {
	if !o.Demo {
		cwd, _ := os.Getwd()
		eff, err := core.LoadEffective(d.configStoreOrDefault(), cwd)
		if err != nil {
			return nil, nil, rules, failf(d, core.CodeFor(err), "workspaces: %v\n", err), false
		}
		rules = eff.Config.ScanRules()
		if roots, err = core.ResolveRoots(o.Roots, d.getenv("ABACUS_ROOTS"), eff.Config); err != nil {
			fmt.Fprintf(d.Err, "workspaces: %v\n", err)
			return nil, nil, rules, core.ExitUsage, false
		}
		if len(o.Roots) == 0 { // an explicit --root means exactly those folders
			for _, t := range core.DefaultRecentTrackers().List() {
				extra = append(extra, t.Dir)
			}
		}
	}
	return roots, extra, rules, 0, true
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

func (g globalRead) report(now time.Time, demo bool) core.WorkspacesReport {
	return taskview.WorkspacesReport(g.Disc, g.Reads, g.Snap, now, demo)
}

// runWorkspaces is `abacus workspaces [--root DIR] [--json] [--demo]`: the trackers found under the roots with
// their counts and whether they could be read. It is the global view's table of contents.
func runWorkspaces(rest []string, d Deps) int {
	fs := newFlagSet("workspaces")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	unreadable := fs.Bool("unreadable", false, "list only the workspaces that could not be read, with the reason and one suggested command")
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
	entries := d.detect(ctx, o)
	var queuesDone chan []core.GlobalQueue
	var afterValidate func()
	if src, ok := core.ResolveProviders(entries).Queues.(core.GlobalQueueSource); ok {
		afterValidate = func() {
			queuesDone = make(chan []core.GlobalQueue, 1)
			go func() {
				var qs []core.GlobalQueue
				if core.Recovered(func() {
					if got, err := src.GlobalQueues(ctx); err == nil {
						qs = got
					}
				}) != nil {
					qs = nil
				}
				queuesDone <- qs
			}()
		}
	}
	g, code, ok := readGlobalWith(ctx, d, o, entries, afterValidate)
	if !ok {
		return code
	}
	rep := g.report(d.now(), o.Demo)
	if queuesDone != nil {
		if qs := <-queuesDone; len(qs) > 0 {
			core.MatchQueues(rep.Workspaces, qs)
		}
	}
	if *unreadable {
		rep.Workspaces = slices.DeleteFunc(rep.Workspaces, func(p core.ProjectInfo) bool { return p.State != "error" })
	}
	if *asJSON {
		jsonOut(d.Out, rep)
		return core.ExitOK
	}
	if *unreadable {
		renderUnreadable(d.Out, rep)
		return core.ExitOK
	}
	renderWorkspaces(d.Out, rep)
	return core.ExitOK
}

// renderUnreadable lists each workspace that could not be read with the reason and one command that may help, and, under
// their own heading, the ones that are only not set up on this machine (nothing is wrong with those).
// Nothing here is run by abacus: the commands are for the person to run, or to leave the workspace out.
func renderUnreadable(w io.Writer, r core.WorkspacesReport) {
	if len(r.Workspaces) == 0 {
		fmt.Fprintln(w, "Every workspace could be read.")
		return
	}
	var failed, notSetUp []core.ProjectInfo
	for _, p := range r.Workspaces {
		if p.Problem == core.ProblemNoDatabase || p.Problem == core.ProblemWorktree {
			notSetUp = append(notSetUp, p)
		} else {
			failed = append(failed, p)
		}
	}
	list := func(head string, ps []core.ProjectInfo) {
		if len(ps) == 0 {
			return
		}
		fmt.Fprintf(w, "%s  %d\n", head, len(ps))
		for _, p := range ps {
			fmt.Fprintf(w, "\n  %s  %s\n    %s\n", p.Name, p.Dir, core.Sanitize(p.Error))
			if p.Suggest != "" {
				fmt.Fprintf(w, "    try: %s\n", p.Suggest)
			}
		}
	}
	list("Workspaces that could not be read", failed)
	if len(failed) > 0 && len(notSetUp) > 0 {
		fmt.Fprintln(w)
	}
	list("Workspaces not set up on this machine (nothing is wrong)", notSetUp)
	fmt.Fprintf(w, "\nTo stop listing one: %s<folder>  (settings only; the workspace itself is not touched)\n", "abacus config add exclude ")
}

// globalTimeout bounds a whole global read: every project gets its own read deadline inside it.
const globalTimeout = 2 * time.Minute

func renderWorkspaces(w io.Writer, r core.WorkspacesReport) {
	if r.Demo || isDemoWriter(w) {
		fmt.Fprintf(w, "Workspaces  %d  (demo data; %d tasks, %d ready)\n", len(r.Workspaces), r.Totals.Total, r.Totals.Ready)
	} else {
		fmt.Fprintf(w, "Workspaces  %d  (%d tasks, %d ready)\n", len(r.Workspaces), r.Totals.Total, r.Totals.Ready)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(w, "  note: %s\n", core.Sanitize(n))
	}
	if r.Truncated {
		fmt.Fprintln(w, "  note: a scan limit was reached; the list may be incomplete")
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WORKSPACE\tTASKS\tOPEN\tREADY\tBLOCKED\tSTATE\tALSO")
	for _, p := range r.Workspaces {
		state := p.State
		if p.Error != "" {
			state = "error: " + p.Error
		}
		var also []string
		if len(p.Queues) > 0 {
			also = append(also, fmt.Sprintf("queues (%d running)", len(p.Queues)))
		} else if p.LambeConfig != "" {
			also = append(also, "queues")
		}
		if p.LeaseConfig != "" {
			also = append(also, "leases")
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\t%s\n", p.Name, p.Tasks, p.Open, p.Ready, p.Blocked, state, strings.Join(also, ", "))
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

// taskProjects lists the trackers a Tasks write may be routed to, most recently used first.
func taskProjects(d Deps, o Options) ([]core.Project, int, bool) {
	roots, extra, rules, code, ok := scanRoots(d, o)
	if !ok {
		return nil, code, false
	}
	ps := rules.Apply(core.DiscoverProjects(roots, append(extra, rules.IncludedDirs()...))).Projects
	recent := map[string]int{}
	for i, t := range core.DefaultRecentTrackers().List() { // List is newest first
		if real, err := filepath.EvalSymlinks(t.Dir); err == nil {
			recent[real] = i + 1
		}
	}
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := recent[ps[i].Dir], recent[ps[j].Dir]
		return a != 0 && (b == 0 || a < b)
	})
	return ps, 0, true
}

// emptyProject reports (and refuses) a --project given with no value, as from an unset shell variable: dropped, the
// write would go to the default tracker instead of the project that was meant.
func emptyProject(d Deps, fs *flag.FlagSet, verb string) (empty bool) {
	fs.Visit(func(f *flag.Flag) { empty = empty || f.Name == "project" && f.Value.String() == "" })
	if empty {
		fmt.Fprintf(d.Err, "tasks %s: --project needs a value (leave the flag out to use the default tracker)\n", verb)
	}
	return empty
}

// routeTaskWrite points a Tasks write at the tracker of the project that owns the task: --project NAME, or
// the NAME: in a qualified id (workspace:id as the all-workspaces view prints it). A create with no tracker
// in reach asks which project (default: the one used most recently), or refuses when it cannot ask: a
// change never goes to an implicit "global" tracker. It sets o.Tracker; id is the id without the qualifier.
func routeTaskWrite(d Deps, o *Options, verb, project, id string, create, canAsk bool) (newID string, code int, ok bool) {
	if o.Demo || (!o.noEnvDemo && d.getenv(envDemo) == "1") { // ABACUS_DEMO counts here too: resolve runs after routing
		return id, 0, true
	}
	if !create {
		if name, rest, found := core.SplitQualifiedID(id); found {
			if project != "" && project != name {
				fmt.Fprintf(d.Err, "tasks %s: %q is in project %q but --project says %q\n", verb, id, name, project)
				return "", core.ExitUsage, false
			}
			project, id = name, rest
		}
	}
	if project != "" && o.Tracker != "" {
		fmt.Fprintf(d.Err, "tasks %s: --project and --tracker both name where the change goes: use one\n", verb)
		return "", core.ExitUsage, false
	}
	needsAsk := false
	if project == "" && create && o.Tracker == "" && core.TrackerRoot("") == "" && d.getenv("ABACUS_BD_DIR") == "" {
		eff, _ := core.LoadEffective(d.configStoreOrDefault(), "")
		needsAsk = eff.TrackerDir == ""
	}
	if project == "" && !needsAsk {
		return id, 0, true
	}
	ps, code, ok := taskProjects(d, *o)
	if !ok {
		return "", code, false
	}
	if project == "" && len(ps) == 0 { // nothing to choose from: the usual "no tracker" answer follows
		return id, 0, true
	}
	var names []string
	for _, p := range ps {
		names = append(names, p.Name)
	}
	pick := func(name string) bool {
		for _, p := range ps {
			if p.Name == name {
				o.Tracker, o.trackerSet = p.Dir, true
				return true
			}
		}
		return false
	}
	if project != "" {
		if !pick(project) {
			fmt.Fprintf(d.Err, "tasks %s: no project %q (found: %s; `%s workspaces` lists them)\n", verb, core.Sanitize(project), strings.Join(names, ", "), brand.Name)
			return "", core.ExitUsage, false
		}
		return id, 0, true
	}
	if !canAsk {
		return "", failf(d, core.CodeRefused, "tasks %s: which project? Use --project NAME (one of: %s); a task is never created outside a project's own tracker\n", verb, strings.Join(names, ", ")), false
	}
	fmt.Fprintln(d.Err, "Which project is this task for?")
	for i, n := range names {
		def := ""
		if i == 0 {
			def = "  (default)"
		}
		fmt.Fprintf(d.Err, "  %d. %s%s\n", i+1, n, def)
	}
	fmt.Fprint(d.Err, "Number or name [1]: ")
	line, _ := bufio.NewReader(orEmpty(d.In)).ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		line = "1"
	}
	if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= len(names) {
		line = names[n-1]
	}
	if !pick(line) {
		fmt.Fprintf(d.Err, "tasks %s: no project %q: nothing was changed\n", verb, core.Sanitize(line))
		return "", core.ExitUsage, false
	}
	return id, 0, true
}
