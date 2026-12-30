package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/agents"
	"github.com/andrew-bierman/abacus/internal/core"
)

// runAgents handles `agents [--json] [--harness H] [--state S] [--repo R] [WORDS...]`: every
// running coding agent, from one read of the Agents domain. Read-only. Words after the flags are
// matched against the task, repository, branch and harness.
func runAgents(rest []string, d Deps) int {
	fs := newFlagSet("agents")
	fs.SetOutput(d.Err)
	var o Options
	var asJSON bool
	var f core.AgentFilter
	var state string
	jsonVar(d, fs, &asJSON, "print JSON")
	fs.StringVar(&f.Harness, "harness", "", "only this harness (claude-code, codex, ...)")
	fs.StringVar(&state, "state", "", "only this state: "+statesList())
	fs.StringVar(&f.Repo, "repo", "", "only this repository")
	o.bind(fs, false, true)
	o.bindConfig(fs)
	fs.BoolVar(&o.AllUsers, "all", false, "include agents run by other users (default: only yours)")
	var words []string
	for len(rest) > 0 { // flags and words may be mixed: the flag package stops at the first word
		if fs.Parse(rest) != nil {
			return core.ExitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		if n := len(rest) - fs.NArg(); n > 0 && rest[n-1] == "--" { // after "--" everything is a word
			words = append(words, fs.Args()...)
			break
		}
		words = append(words, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if state != "" {
		f.State = core.AgentState(strings.ToLower(state))
		if !f.State.Valid() {
			fmt.Fprintf(d.Err, "agents: unknown state %q (%s)\n", state, statesList())
			return core.ExitUsage
		}
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	f.Query = strings.Join(words, " ")
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	r := core.ReadDomain(ctx, d.detectRegistry(ctx, d.Build(o).For(core.DomainAgents)), core.DomainAgents).Agents
	r = r.Filtered(f)
	if asJSON {
		jsonOut(d.Out, r)
		return core.ExitOK
	}
	now := time.Now()
	if d.Now != nil {
		now = d.Now()
	}
	renderAgents(d.Out, r, now)
	return core.ExitOK
}

func statesList() string {
	s := make([]string, len(core.AgentStates))
	for i, st := range core.AgentStates {
		s[i] = string(st)
	}
	return strings.Join(s, ", ")
}

// renderAgents prints the report as a table. The last column says how the state was learned, and
// a state that is an inference rather than a report is marked with "~".
func renderAgents(w io.Writer, r core.AgentsReport, now time.Time) {
	head(w, r.Header)
	for _, n := range r.Notes {
		fmt.Fprintf(w, "  note: %s\n", n)
	}
	for _, a := range r.Agents {
		mark := " "
		if a.Guess() {
			mark = "~"
		}
		where := orDashStr(a.Repo)
		if a.Branch != "" {
			where += "@" + a.Branch
		}
		ctxPct := ""
		if a.ContextPct != nil {
			ctxPct = fmt.Sprintf("  ctx %.0f%%", *a.ContextPct)
		}
		if g := a.Git; g != nil && g.Added+g.Modified > 0 {
			ctxPct += fmt.Sprintf("  %d new, %d changed", g.Added, g.Modified)
		}
		fmt.Fprintf(w, "  %-8s%s %-11s %-30s %-5s %s%s  (%s)\n", a.State, mark, a.Title(), where, orDashStr(a.Age(now)), a.Task, ctxPct, a.Source)
	}
	for _, l := range r.RateLimits {
		s := "  limits " + core.Sanitize(core.HarnessTitle(l.Harness))
		if l.Account != "" {
			s += " " + core.Sanitize(l.Account)
		}
		if l.Plan != "" {
			s += " (" + core.Sanitize(l.Plan) + ")"
		}
		if agents.QuotaLimitWarns(l) {
			s += "  " + agents.QuotaWarnBadge
		}
		if l.FiveHourPct != nil {
			s += fmt.Sprintf("  %s %.0f%%%s", core.WindowLabel(l.ShortWindowMinutes, "5h"), *l.FiveHourPct, paceSuffix(l.FiveHourExpectedPct, l.FiveHourWillLast, l.Stale))
		}
		if l.SevenDayPct != nil {
			s += fmt.Sprintf("  %s %.0f%%%s", core.WindowLabel(l.LongWindowMinutes, "7d"), *l.SevenDayPct, paceSuffix(l.SevenDayExpectedPct, l.SevenDayWillLast, l.Stale))
		}
		if l.Stale {
			s += "  (stale)"
		}
		fmt.Fprintln(w, s)
	}
	for _, p := range r.OrphanPorts {
		fmt.Fprintf(w, "  orphan port %d  %s\n", p.Port, core.Sanitize(p.Command))
	}
}

func paceSuffix(expectedPct *float64, willLast *bool, stale bool) string {
	if stale || (expectedPct == nil && willLast == nil) {
		return ""
	}
	var bits []string
	if expectedPct != nil {
		bits = append(bits, fmt.Sprintf("exp %.0f%%", *expectedPct))
	}
	if willLast != nil {
		if *willLast {
			bits = append(bits, "ok")
		} else {
			bits = append(bits, "fast")
		}
	}
	return " (" + strings.Join(bits, ", ") + ")"
}

func orDashStr(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
