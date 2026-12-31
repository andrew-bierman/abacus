package cli

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/trackerstore"
)

// jsonOut prints v with schema_version added (core.ReportJSON), so every standalone command is versioned
// the same way as the reports. The embedded report is flattened by encoding/json.
func jsonOut(w io.Writer, v any) {
	report := core.ReportJSON
	if c, ok := w.(*counter); ok && c.demo {
		report = core.DemoReportJSON
	}
	b, _ := report(v)
	_, _ = w.Write(b)
}

// cliTimeout bounds the planning part of a command, so a stuck provider cannot hang it. It is a
// var so tests can shorten it; the confirmed apply gets its own fresh context (writeTimeout).
var cliTimeout = 30 * time.Second

// writeTimeout bounds one confirmed apply. It starts after the y/N confirm, so a slow answer never
// eats the write's budget, and it is long enough for a re-read plus the write.
var writeTimeout = 60 * time.Second

func isDemoWriter(w io.Writer) bool {
	c, ok := w.(*counter)
	return ok && c.demo
}

func head(w io.Writer, h core.Header) {
	state := strings.ReplaceAll(string(h.State), "-", " ")
	source := h.Source
	if isDemoWriter(w) {
		if h.State == core.Connected {
			state = "demo"
			if source == "" || source == core.SourceLive {
				source = "fixtures"
			}
		} else if source == core.SourceLive {
			source = "fixtures"
		}
	}
	line := h.Title + "  " + state
	if source != "" {
		line += "  (" + source + ")"
	}
	fmt.Fprintln(w, line)
	if h.Summary != "" {
		fmt.Fprintf(w, "  %s\n", h.Summary)
	}
	if h.Reason != "" {
		fmt.Fprintf(w, "  %s\n", h.Reason)
	}
	if h.HowToConnect != "" {
		fmt.Fprintf(w, "  how to connect: %s\n", h.HowToConnect)
	}
}

func renderInsights(w io.Writer, in *core.InsightsReport) {
	if in == nil {
		return
	}
	head(w, in.Header)
	for _, p := range in.TopPicks {
		fmt.Fprintf(w, "    next %s  %s  (unblocks %d)\n", p.ID, p.Title, p.Unblocks)
	}
	for _, p := range in.Blockers {
		fmt.Fprintf(w, "    blocker %s  %s  (unblocks %d)\n", p.ID, p.Title, p.Unblocks)
	}
	for _, c := range in.CriticalPath {
		fmt.Fprintf(w, "    critical path %s  %g\n", c.ID, c.Value)
	}
	if in.CriticalPathNote != "" {
		fmt.Fprintf(w, "    %s\n", in.CriticalPathNote)
	}
	for _, c := range in.Cycles {
		fmt.Fprintf(w, "    cycle %s\n", strings.Join(c, " -> "))
	}
}

func renderTasks(w io.Writer, r core.TasksReport) {
	head(w, r.Header)
	if len(r.Recent) > 0 {
		fmt.Fprintln(w, "  recent changes")
	}
	for _, t := range r.Recent {
		fmt.Fprintf(w, "    %-10s %-11s P%d  %s\n", t.ID, statusWord(t.Status), t.Priority, t.Title)
	}
	renderInsights(w, r.Insights)
}

func renderLeases(w io.Writer, r core.LeasesReport) {
	head(w, r.Header)
	for _, l := range r.Leases {
		line := fmt.Sprintf("    %s  %s", l.Resource, l.State)
		if d := l.Detail(); d != "" {
			line += " " + d
		}
		fmt.Fprintln(w, line)
	}
}

func renderQueues(w io.Writer, r core.QueuesReport) {
	head(w, r.Header)
	for _, x := range r.Runs {
		s := fmt.Sprintf("    run %s  %s  %s", x.Issue, orQ(string(x.State)), orQ(x.Phase))
		if x.Stalled {
			s += "  (stalled)"
		}
		fmt.Fprintln(w, s)
	}
	for _, x := range r.Queue {
		state := "ready"
		if x.Blocked {
			state = "blocked"
		}
		fmt.Fprintf(w, "    queued %s  %s  %s\n", x.ID, state, x.Title)
	}
	for _, x := range r.Attention {
		fmt.Fprintf(w, "    attention %s  %s  %s\n", x.Issue, x.Reason, x.Detail)
	}
	for _, x := range r.History {
		fmt.Fprintf(w, "    history %s\n", strings.Join(nonEmpty(x.Issue, x.Outcome, x.Title), "  "))
	}
}

func orQ(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

func renderBoard(w io.Writer, r core.BoardReport) {
	head(w, r.Header)
	if r.Truncated != "" {
		fmt.Fprintf(w, "  note: %s\n", r.Truncated)
	}
	for _, c := range r.Channels {
		if c.Threads > 0 { // a board that gives no counts shows none, not (0)
			fmt.Fprintf(w, "    channel %s  (%s)\n", c.Path, core.Count(c.Threads, "thread", "threads"))
		} else {
			fmt.Fprintf(w, "    channel %s\n", c.Path)
		}
	}
	for _, t := range r.Threads {
		fmt.Fprintf(w, "    thread #%s  %s  %s  %s  (%s)\n", t.Root.ID, t.Root.Channel, t.Root.Author, oneLine(t.Root.Text), core.Count(t.Replies, "reply", "replies"))
		if t.Last != nil {
			fmt.Fprintf(w, "      latest #%s  %s  %s\n", t.Last.ID, t.Last.Author, oneLine(t.Last.Text))
		}
	}
	for _, t := range r.Tasks {
		s := fmt.Sprintf("    task #%s  %s", t.ID, t.State)
		if t.Claimant != "" {
			s += "  held by " + t.Claimant
		}
		fmt.Fprintf(w, "%s  %s\n", s, oneLine(t.Text))
	}
}

func oneLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return l
}

func renderDomains(w io.Writer, d core.DomainsReport) {
	renderBoard(w, d.Board)
	renderTasks(w, d.Tasks)
	renderLeases(w, d.Leases)
	renderQueues(w, d.Queues)
	head(w, d.Agents.Header) // the list is `abacus agents`: a status line is a summary
}

// runDomain handles `board|tasks|leases|queues [--json]` and `tasks create|update|close`.
func runDomain(cmd string, rest []string, d Deps) int {
	if cmd == "tasks" && firstOf(rest) == "summary" { // `tasks summary` is `tasks`
		rest = rest[1:]
	}
	if cmd == "queues" && slices.Contains(queueVerbs, firstOf(rest)) {
		return runQueueWrite(rest[0], rest[1:], d)
	}
	if cmd == "tasks" && len(rest) > 0 && (rest[0] == "list" || rest[0] == "show" || rest[0] == "board") {
		return runTaskView(rest[0], rest[1:], d)
	}
	if cmd == "tasks" && len(rest) > 0 && rest[0] == "history" {
		return runTaskHistory(rest[1:], d)
	}
	if cmd == "tasks" && len(rest) > 0 && rest[0] == "graph" {
		return runTaskGraph(rest[1:], d)
	}
	if cmd == "tasks" && firstOf(rest) == "export" {
		return runTasksExport(rest[1:], d)
	}
	if cmd == "tasks" && firstOf(rest) == "bulk" {
		return runTaskBulk(rest[1:], d)
	}
	if _, edit := editVerbs[firstOf(rest)]; cmd == "tasks" && edit {
		return runTaskEdit(rest[0], rest[1:], d)
	}
	if cmd == "tasks" && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		return runTaskWrite(rest[0], rest[1:], d)
	}
	if cmd == "board" && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		return runBoardWrite(rest[0], rest[1:], d)
	}
	fs := newFlagSet(cmd)
	fs.SetOutput(d.Err)
	var o Options
	asJSON := jsonBool(d, fs, "print JSON")
	fs.StringVar(&o.LambeConfig, "lambe-config", "", "Queues config file (selects the run daemon)")
	o.bind(fs, cmd == "tasks", true)
	o.bindConfig(fs)
	if cmd == "tasks" {
		o.bindRepo(fs)
		o.bindAll(fs)
	}
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "%s: unexpected argument %q\n", cmd, fs.Arg(0))
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	if code, ok := o.checkAll(d); !ok {
		return code
	}
	if o.All {
		return runTasksSummaryAll(d, o, *asJSON)
	}
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	dom := core.ReadDomain(ctx, d.detectRegistry(ctx, d.Build(o).For(core.DomainID(cmd))), core.DomainID(cmd))
	var v any
	switch cmd {
	case "tasks":
		v = dom.Tasks
		if !*asJSON {
			renderTasks(d.Out, dom.Tasks)
		}
	case "leases":
		v = dom.Leases
		if !*asJSON {
			renderLeases(d.Out, dom.Leases)
		}
	case "queues":
		v = dom.Queues
		if !*asJSON {
			renderQueues(d.Out, dom.Queues)
		}
	case "board":
		v = dom.Board
		if !*asJSON {
			renderBoard(d.Out, dom.Board)
		}
	}
	if *asJSON {
		jsonOut(d.Out, v)
	}
	return core.ExitOK
}

func firstOf(a []string) string {
	if len(a) == 0 {
		return ""
	}
	return a[0]
}

// refuseUnreadableConfigWrite stops a Tasks or Board write when the global settings file could not
// be read and the target did not come from an explicit flag or environment variable. Reads still
// continue with the warning from app.Build; a write to a target that may have come from settings it
// could not read is refused until the target is named explicitly.
func refuseUnreadableConfigWrite(d Deps, reg *core.Registry, label string, domain core.DomainID) (int, bool) {
	if reg == nil || !reg.ConfigUnreadable() {
		return 0, false
	}
	if domain == core.DomainQueues { // the settings say which lambe writes, and nothing on the command line replaces them
		return failf(d, core.CodeRefused, "%s: the global settings file could not be read (%s); fix it first (nothing was written)\n",
			label, core.Sanitize(reg.ConfigError().Error())), true
	}
	var what, explicit string
	switch domain {
	case core.DomainBoard:
		what, explicit = "board", "ABACUS_BOARD_URL or BOARD_URL"
		if reg.BoardTargetExplicit() {
			return 0, false
		}
	default:
		what, explicit = "tracker", "--tracker DIR or ABACUS_BD_DIR"
		if reg.TrackerTargetExplicit() {
			return 0, false
		}
	}
	return failf(d, core.CodeRefused, "%s: the global settings file could not be read (%s), so the %s target from settings cannot be trusted; name it with %s or fix the settings file (nothing was written)\n",
		label, core.Sanitize(reg.ConfigError().Error()), what, explicit), true
}

func runTaskWrite(verb string, rest []string, d Deps) int {
	op := core.TaskOp(verb)
	if op != core.TaskCreate && op != core.TaskUpdate && op != core.TaskClose && op != core.TaskReopen {
		fmt.Fprintf(d.Err, "unknown tasks command %q (list, show, board, graph, history, export, create, update, close, reopen, label, assign, priority, dep, comment, bulk)\n", verb)
		return core.ExitUsage
	}
	ch := core.TaskChange{Op: op}
	if op != core.TaskCreate {
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			fmt.Fprintf(d.Err, "tasks %s needs an issue id first\n", verb)
			return core.ExitUsage
		}
		ch.ID, rest = rest[0], rest[1:]
	}
	fs := newFlagSet("tasks " + verb)
	fs.SetOutput(d.Err)
	var o Options
	o.bind(fs, true, true)
	var yes, dry, asJSON bool
	var title, desc, status, reason, typ, prio string
	expectRaw := expectFlag(fs)
	fs.BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	fs.BoolVar(&dry, "dry-run", false, "print the change and the command; run nothing")
	jsonVar(d, fs, &asJSON, "print JSON")
	var project string
	fs.StringVar(&project, "project", "", "the project, as `abacus workspaces` names it, whose tracker the change is made in (an id may also be written project:id)")
	if op == core.TaskCreate || op == core.TaskUpdate { // close and reopen have no use for these: refused, not ignored
		fs.StringVar(&title, "title", "", "title")
		fs.StringVar(&desc, "description", "", "description (update: \"\" clears it)")
		fs.StringVar(&prio, "priority", "", "priority 0-4")
	}
	if op == core.TaskUpdate {
		fs.StringVar(&status, "status", "", "status: "+strings.Join(core.TaskStatuses, ", "))
	}
	if op == core.TaskCreate {
		fs.StringVar(&typ, "type", "", "type: "+strings.Join(core.TaskTypes, ", "))
	}
	if op == core.TaskClose || op == core.TaskReopen {
		fs.StringVar(&reason, "reason", "", "reason for closing or reopening")
	}
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "tasks %s: unexpected argument %q (quote values that contain spaces)\n", verb, fs.Arg(0))
		return core.ExitUsage
	}
	if asJSON && !yes && !dry {
		fmt.Fprintf(d.Err, "tasks %s: --json needs --yes or --dry-run (it cannot prompt)\n", verb)
		return core.ExitUsage
	}
	if emptyProject(d, fs, verb) {
		return core.ExitUsage
	}
	var code int
	var routed bool
	if ch.ID, code, routed = routeTaskWrite(d, &o, verb, project, ch.ID, op == core.TaskCreate, !asJSON && !yes && !dry && d.In != nil && interactive(d.In)); !routed {
		return code
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	expect, okDigest := parseExpect(d, "tasks "+verb, expectRaw)
	if !okDigest {
		return core.ExitUsage
	}
	ch.Title, ch.Description, ch.Status, ch.Reason, ch.Type = title, desc, status, reason, typ
	// A flag given with an empty value is not a flag left out: --description "" clears the description, and
	// the fields that cannot be empty say so instead of being dropped.
	var empty string
	fs.Visit(func(f *flag.Flag) {
		if f.Value.String() == "" && (f.Name == "priority" || op == core.TaskUpdate && (f.Name == "title" || f.Name == "status")) {
			empty = f.Name
		}
		ch.ClearDescription = ch.ClearDescription || op == core.TaskUpdate && f.Name == "description" && desc == ""
	})
	if empty != "" {
		fmt.Fprintf(d.Err, "tasks %s: --%s needs a value (leave the flag out to keep it as it is)\n", verb, empty)
		return core.ExitUsage
	}
	if prio != "" {
		n, err := strconv.Atoi(prio)
		if err != nil {
			fmt.Fprintf(d.Err, "invalid priority %q\n", prio)
			return core.ExitUsage
		}
		ch.Priority = &n
	}
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	reg := d.Build(o)
	if code, refused := refuseUnreadableConfigWrite(d, reg, "tasks "+verb, core.DomainTasks); refused {
		return code
	}
	entries := d.detectRegistry(ctx, reg.For(core.DomainTasks))
	w := core.ResolveProviders(entries).Writer
	if op == core.TaskCreate && w == nil {
		// The default files tracker has no bd writer: create through
		// taskstore's files adapter when nothing is configured or detected
		// (no .beads/.tickets, no adapter env). bd keeps its path otherwise.
		dir := o.Tracker
		if dir == "" {
			if cwd, err := os.Getwd(); err == nil {
				dir = cwd
			}
		}
		if dir != "" && trackerstore.IsDefault(dir) {
			w = filesWriter{dir: dir}
		}
	}
	if w == nil {
		return failf(d, core.CodeNotConnected, "tasks: not connected. %s\n", core.HowToConnectFor(core.DomainTasks))
	}
	if ch.Status != "" && !slices.Contains(core.TaskStatuses, ch.Status) {
		fmt.Fprintf(d.Err, "tasks %s: status must be one of %s (use close to close)\n", verb, strings.Join(core.TaskStatuses, ", "))
		return core.ExitUsage
	}
	reader := core.ResolveProviders(entries).Reader
	if op == core.TaskUpdate { // read the task first: its status guards the change, even when only other fields move
		if reader == nil {
			if ch.Status != "" {
				return failf(d, core.CodeUnsupported, "tasks %s: cannot read the task's current status, so --status is not available\n", verb)
			}
			return failf(d, core.CodeUnsupported, "tasks %s: cannot read the task's current state, so it cannot be changed safely\n", verb)
		}
		cur, err := reader.ReadTask(ctx, ch.ID)
		if err != nil {
			return failf(d, core.CodeFor(err), "tasks %s: could not read %s first: %s\n", verb, core.Sanitize(ch.ID), core.Sanitize(err.Error()))
		}
		ch.Before, ch.Expect = cur, cur.Status
		if ch.Status != "" {
			ch.IfStatus = cur.Status
			// naming the status it already has is not a change: drop it (and its guard) when other fields
			// are set; alone it stays the "already X" refusal
			if ch.Status == cur.Status && (ch.Title != "" || ch.Description != "" || ch.ClearDescription || ch.Priority != nil) {
				ch.Status, ch.IfStatus = "", ""
			}
		}
	}
	if op == core.TaskClose { // close has no tracker-side guard: read the status it was planned against
		if reader == nil {
			return failf(d, core.CodeUnsupported, "tasks %s: cannot read the task's current state, so it cannot be changed safely\n", verb)
		}
		cur, err := reader.ReadTask(ctx, ch.ID)
		if err != nil {
			return failf(d, core.CodeFor(err), "tasks %s: could not read %s first: %s\n", verb, core.Sanitize(ch.ID), core.Sanitize(err.Error()))
		}
		ch.Before, ch.Expect = cur, cur.Status
	}
	if op == core.TaskReopen { // like the kanban move out of closed: the task is read first, and again before the write
		if !core.TaskIDRE.MatchString(ch.ID) {
			fmt.Fprintf(d.Err, "invalid issue id %q\n", ch.ID)
			return core.ExitUsage
		}
		if reader == nil {
			return failf(d, core.CodeUnsupported, "tasks reopen: cannot read the task's current status, so it cannot be reopened safely\n")
		}
		cur, err := reader.ReadTask(ctx, ch.ID)
		if err != nil {
			return failf(d, core.CodeFor(err), "tasks reopen: could not read %s first: %s\n", core.Sanitize(ch.ID), core.Sanitize(err.Error()))
		}
		if cur.ID != ch.ID { // the tracker resolved a prefix or alias: only a whole id is reopened
			fmt.Fprintf(d.Err, "tasks reopen: %s is not a whole task id (it resolves to %s): use the full id\n", core.Sanitize(ch.ID), core.Sanitize(cur.ID))
			return core.ExitUsage
		}
		if cur.Status != "closed" {
			code := core.CodeRefused
			if expect != "" {
				code = core.CodeChanged // it was closed when the plan was reviewed
			}
			return failf(d, code, "tasks reopen: %s is not closed (it is %s), so there is nothing to reopen\n", core.Sanitize(ch.ID), core.Sanitize(cur.Status))
		}
		ch.Before, ch.Expect = cur, cur.Status
	}
	plan, err := core.PlanTaskChange(w, ch)
	if err != nil {
		return planFailed(d, "tasks "+verb, expect, err)
	}
	return runWrite(d, writeFlow{label: "tasks " + verb, lines: plan.Lines, argv: plan.Argv, yes: yes, dry: dry, asJSON: asJSON, digest: digestFor(d, plan.Digest()), expect: expect, prompt: "Apply this change? [y/N] ",
		apply: func(actx context.Context, au core.Audit) (any, string, error) {
			if op == core.TaskReopen { // someone else may have reopened it, or changed it, since the plan
				cur, err := reader.ReadTask(actx, ch.ID)
				if err != nil {
					return core.TaskResult{}, "", fmt.Errorf("%w (%s)", core.ErrCannotVerify, core.Sanitize(err.Error()))
				}
				if cur.ID != ch.ID || cur.Status != ch.Expect {
					return core.TaskResult{}, "", core.Stale(fmt.Sprintf("%s is now %s (it was %s)", ch.ID, cur.Status, ch.Expect))
				}
			} else if err := core.FreshDep(actx, reader, plan.Change, nil); err != nil {
				return core.TaskResult{}, "", err // nothing was written: the task no longer matches the plan
			}
			res, err := core.NewApplier(w, au).Apply(actx, plan.Confirm())
			return res, fmt.Sprintf("done: %s %s", res.ID, res.Title), err
		}})
}

// writeFlow is everything one confirmed write needs; runWrite is the one flow shared by the
// Tasks and Board writes: print the plan, honor --dry-run, ask (on stderr, so stdout stays the
// result) unless --yes, audit, apply, print the result.
type writeFlow struct {
	label      string
	lines, ctx []string // the plan, and read-only context for the confirm step
	argv       []string
	more       [][]string // later commands of a plan with several steps
	yes, dry   bool
	asJSON     bool
	digest     string // the plan digest (core.PlanDigest) of this plan
	expect     string // --expect-digest: refuse unless the plan made now has this digest
	prompt     string
	apply      func(ctx context.Context, au core.Audit) (result any, done string, err error)
}

func runWrite(d Deps, f writeFlow) int {
	if f.expect != "" && f.expect != f.digest {
		return planChanged(d, f.label, f.expect, f.digest)
	}
	if code, refused := refuseDemoWrite(d, f.label, f.dry); refused {
		return code
	}
	if f.dry && f.asJSON {
		jsonOut(d.Out, core.WriteDryRun{DryRun: true, Lines: f.lines, Context: f.ctx, Argv: f.argv, Steps: f.more, PlanDigest: f.digest})
		return core.ExitOK
	}
	if !f.asJSON {
		for _, l := range append(append([]string{}, f.lines...), f.ctx...) {
			fmt.Fprintln(d.Out, l)
		}
		fmt.Fprintf(d.Out, "command: %s\n", core.DisplayArgv(f.argv))
		for _, a := range f.more {
			fmt.Fprintf(d.Out, "command: %s\n", core.DisplayArgv(a))
		}
	}
	if f.dry {
		return core.ExitOK
	}
	if !f.yes {
		fmt.Fprint(d.Err, f.prompt)
		if !confirmed(d.In) {
			fmt.Fprintln(d.Err)
			return failf(d, core.CodeRefused, "not applied: the change was not confirmed\n")
		}
	}
	au := auditFor(d)
	// The plan-time context may have expired while the person was deciding: the confirmed apply gets
	// a fresh deadline after the prompt (the same pattern as tasks bulk).
	actx, acancel := d.withTimeout(writeTimeout)
	defer acancel()
	type outcome struct {
		res  any
		done string
		err  error
	}
	got := trapped(d, func() outcome { r, dn, e := f.apply(actx, au); return outcome{r, dn, e} })
	if got.err != nil {
		return failf(d, core.CodeFor(got.err), "%s: %s\n", f.label, core.DescribeWriteError(got.err))
	}
	if f.asJSON {
		jsonOut(d.Out, core.WriteApplied{Applied: true, Result: got.res, PlanDigest: f.digest})
	} else {
		fmt.Fprintln(d.Out, got.done)
	}
	return core.ExitOK
}

func confirmed(in io.Reader) bool {
	if in == nil {
		return false
	}
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// runBoardWrite handles `board post CHANNEL TEXT` and `board reply ID TEXT`, through the same
// plan, confirm, single-use and audit gate as the Tasks writes.
func runBoardWrite(verb string, rest []string, d Deps) int {
	op := core.BoardOp(verb)
	if op != core.BoardPost && op != core.BoardReply {
		fmt.Fprintf(d.Err, "unknown board command %q (post CHANNEL TEXT, reply ID TEXT)\n", verb)
		return core.ExitUsage
	}
	if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
		what := "a channel"
		if op == core.BoardReply {
			what = "a message id"
		}
		fmt.Fprintf(d.Err, "board %s needs %s first\n", verb, what)
		return core.ExitUsage
	}
	target, rest := rest[0], rest[1:]
	text := ""
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		text, rest = rest[0], rest[1:]
	}
	fs := newFlagSet("board " + verb)
	fs.SetOutput(d.Err)
	var o Options
	o.bind(fs, false, true)
	var yes, dry, asJSON bool
	expectRaw := expectFlag(fs)
	fs.BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	fs.BoolVar(&dry, "dry-run", false, "print the change and the command; run nothing")
	jsonVar(d, fs, &asJSON, "print JSON")
	fs.StringVar(&text, "text", text, "the message text (use it when the text starts with -)")
	var again bool
	fs.BoolVar(&again, "again", false, "post even though the same message was just posted (or tried) from this machine")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "board %s: unexpected argument %q (quote the text as one argument)\n", verb, fs.Arg(0))
		return core.ExitUsage
	}
	if asJSON && !yes && !dry {
		fmt.Fprintf(d.Err, "board %s: --json needs --yes or --dry-run (it cannot prompt)\n", verb)
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	expect, okDigest := parseExpect(d, "board "+verb, expectRaw)
	if !okDigest {
		return core.ExitUsage
	}
	ch := core.BoardChange{Op: op, Text: text}
	if op == core.BoardPost {
		ch.Channel = target
	} else {
		ch.ID = target
	}
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	reg := d.Build(o)
	if code, refused := refuseUnreadableConfigWrite(d, reg, "board "+verb, core.DomainBoard); refused {
		return code
	}
	w := core.ResolveProviders(d.detectRegistry(ctx, reg.For(core.DomainBoard))).BoardWriter
	if w == nil {
		return failf(d, core.CodeNotConnected, "board: not connected. %s\n", core.HowToConnectFor(core.DomainBoard))
	}
	au := auditFor(d)
	// The key comes from the content, not the clock; the audit log says whether this is a repeat.
	nonce, repeat, err := core.BoardCLINonce(au, w.Target(), ch, core.BoardKeyWindow, time.Now())
	if err != nil {
		return failf(d, core.CodeAuditFailed, "board %s: %v\n", verb, err)
	}
	ch.Nonce = nonce
	if repeat && !again {
		return failf(d, core.CodeRefused, "board %s: the same message was posted, or tried, from this machine in the last %d minutes (the board may already have it: refresh it first); nothing was written. --again posts it anyway\n", verb, int(core.BoardKeyWindow/time.Minute))
	}
	plan, err := core.PlanBoardChange(w, ch)
	if err != nil {
		return planFailed(d, "board "+verb, expect, err)
	}
	dctx, dcancel := context.WithTimeout(ctx, 2*core.DefaultExecTimeout)
	defer dcancel()
	return runWrite(d, writeFlow{label: "board " + verb, lines: plan.Lines, ctx: w.Describe(dctx, ch), argv: plan.Argv, yes: yes, dry: dry, asJSON: asJSON, digest: digestFor(d, plan.Digest()), expect: expect, prompt: "Post this to the board? [y/N] ",
		apply: func(actx context.Context, au core.Audit) (any, string, error) {
			res, err := core.NewBoardApplier(w, au).Apply(actx, plan.Confirm())
			return res, "done: posted #" + res.ID, err
		}})
}

// nonEmpty drops the empty strings, so a missing field leaves no gap in a line.
func nonEmpty(ss ...string) []string {
	out := ss[:0:0]
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
