package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

func setupFor(d Deps, entries []core.Entry) *core.Setup { return setupWith(d, entries, d.Audit) }

// setupWith is setupFor with the audit log its writes are recorded in (the server's says which front end asked).
func setupWith(d Deps, entries []core.Entry, au core.Audit) *core.Setup {
	if d.Setup != nil {
		return d.Setup(entries)
	}
	o := core.DefaultSetupOptions()
	o.Audit = au
	if demoRun(d) {
		o.Audit = demoAudit{}
	}
	return core.NewSetup(entries, o)
}

type setupResult = core.SetupResult

// setupStepTimeout bounds one applied setup step, starting only after the y/N confirm prompt.
// It is longer than cliTimeout because bd init alone allows 60s (it creates a git repository and a
// database), plus headroom for the re-check and the config write around it. Planning and the
// initial report stay under cliTimeout.
const setupStepTimeout = 90 * time.Second

// runSetup is `abacus setup [--json] [--yes] [--dry-run]`: report the first-run steps and,
// only when asked (--yes, or a y at the prompt), perform them through the same confirmed,
// single-use, audited gate the TUI uses. It starts nothing.
func runSetup(rest []string, d Deps) int {
	fs := newFlagSet("setup")
	fs.SetOutput(d.Err)
	var o Options
	var yes, dry, asJSON, repair bool
	expectRaw := expectFlag(fs)
	fs.BoolVar(&yes, "yes", false, "apply every step that is needed without asking")
	fs.BoolVar(&dry, "dry-run", false, "report only; change nothing")
	jsonVar(d, fs, &asJSON, "print JSON")
	fs.BoolVar(&repair, "repair", false, "repair a half-created workspace: show the plan, set the unfinished files aside (nothing is deleted) and create it again")
	fs.StringVar(&o.LambeConfig, "lambe-config", "", "Queues config file (selects the run daemon)")
	o.bind(fs, false, true)
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "setup: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	// in demo mode setup is only ever a report or a --dry-run plan
	if code, refused := refuseDemoWrite(d, "setup", dry || !(yes || repair)); refused {
		return code
	}
	if demoRun(d) && repair { // a repair looks at the real workspace folder: demo data has none, and nothing is read
		return failf(d, core.CodeRefused, "setup --repair: demo data has no workspace to repair (nothing was read or changed)\n")
	}
	expect, okDigest := parseExpect(d, "setup", expectRaw)
	if !okDigest {
		return core.ExitUsage
	}
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	entries := d.detect(ctx, o)
	s := setupFor(d, entries)
	if repair {
		return runRepair(s, d, yes, dry, asJSON, expect)
	}
	var steps []core.StepInfo
	var reviewed []core.SetupStepPlan
	if demoRun(d) { // demo data has no tracker to set up: the report shows the steps a first run has, as plans only
		steps, reviewed = core.DemoSetupSteps(), core.DemoSetupStepPlans()
	} else {
		steps, reviewed = s.Steps(ctx), s.SetupStepPlans(ctx)
	}
	digest := digestFor(d, core.SetupDigest(reviewed))
	if expect != "" && expect != digest {
		return planChanged(d, "setup", expect, digest)
	}
	var results []setupResult
	failed, changedStep, unknownStep := false, false, false
	var mismatch error // a step that was written but not wholly as asked
	// Applying needs an explicit yes: --yes, or a y at the prompt (which needs input and text mode).
	canAsk := !asJSON && !demoRun(d) && d.In != nil && interactive(d.In)
	if !dry && (yes || canAsk) {
		in := bufio.NewReader(orEmpty(d.In))
		for _, st := range steps {
			if interrupted(d) { // a signal arrived: no further step is planned, audited or run
				failed = true
				break
			}
			if st.State != core.StepNeeded && st.State != core.StepBlocked {
				continue
			}
			// Re-plan now under its own planning budget: an earlier step (the workspace) can unblock
			// a later one (Queues), and a slow earlier step or prompt must not starve this check.
			pctx, pcancel := d.withTimeout(cliTimeout)
			guide := s.Guide(pctx, st.Domain)
			pcancel()
			if guide == nil {
				continue
			}
			p, err := s.Plan(st.Step)
			if err != nil {
				// With --yes the caller asked for it to be done: a step that cannot be is a failure.
				failed = failed || yes
				results = append(results, setupResult{Step: st.Step, Error: err.Error()})
				continue
			}
			if expect != "" && !slices.Equal(p.Argv, reviewedArgv(reviewed, st.Step)) {
				// a step that was blocked when the plan was reviewed, or whose command differs now, was never reviewed
				failed = true
				results = append(results, setupResult{Step: st.Step, Error: "the plan changed since you reviewed it: this step was not run; review it again"})
				changedStep = true
				continue
			}
			if !asJSON {
				fmt.Fprintf(d.Out, "\n%s\n", st.Message)
				for _, l := range p.Lines {
					fmt.Fprintf(d.Out, "  %s\n", l)
				}
				fmt.Fprintf(d.Out, "  command: %s\n", core.DisplayArgv(p.Argv))
			}
			if !yes {
				fmt.Fprint(d.Out, "Apply this step? [y/N] ")
				line, _ := in.ReadString('\n')
				if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
					fmt.Fprintln(d.Out)
					results = append(results, setupResult{Step: st.Step, Error: "not confirmed"})
					continue
				}
			}
			// The step gets a fresh context after the confirm prompt, so waiting at the prompt
			// and the planning budget never cut off a long write such as bd init.
			sctx, scancel := d.withTimeout(setupStepTimeout)
			sctx = core.WithExecTimeout(sctx, setupStepTimeout)
			msg, err := trapped(d, func() applyOut { m, e := s.Apply(sctx, p.Confirm()); return applyOut{m, e} }).unpack()
			scancel()
			if err != nil {
				failed = true
				unknownStep = unknownStep || errors.Is(err, core.ErrOutcomeUnknown)
				if mismatch == nil && errors.Is(err, core.ErrAppliedMismatch) {
					mismatch = err
				}
				results = append(results, setupResult{Step: st.Step, Error: core.DescribeWriteError(err)})
				continue
			}
			results = append(results, setupResult{Step: st.Step, Applied: true, Message: msg})
		}
		if !interrupted(d) {
			rctx, rcancel := d.withTimeout(cliTimeout)
			steps = s.Steps(rctx) // what is left after applying, under a fresh planning budget
			rcancel()
		}
	}
	if asJSON {
		rep := core.SetupReport{Steps: steps, Results: results, PlanDigest: digest}
		if changedStep { // a step was not run because it was never reviewed: the same error object as any refusal
			b := core.NewErrorDoc(core.CodeChanged, "the plan changed since you reviewed it: a step was not run; review it again").Error
			rep.Error = &b
		} else if unknownStep || (failed && interrupted(d)) { // a cancelled step may or may not have run
			b := core.NewErrorDoc(core.CodeUnknownOutcome, "a step was interrupted or timed out: its result is unknown; refresh before running setup again").Error
			rep.Error = &b
		} else if mismatch != nil {
			b := core.NewErrorDoc(core.CodeAppliedMismatch, core.DescribeWriteError(mismatch)).Error
			rep.Error = &b
		}
		jsonOut(d.Out, rep)
	} else {
		renderSetup(d.Out, steps, results, demoRun(d), canAsk)
	}
	if failed {
		return core.ExitFail
	}
	return core.ExitOK
}

func reviewedArgv(r []core.SetupStepPlan, id core.StepID) []string {
	for _, sp := range r {
		if sp.Step == id {
			return sp.Argv
		}
	}
	return nil
}

// interactive reports whether r can answer a prompt: a real terminal, not a pipe, a file or
// /dev/null (a plain io.Reader, as tests pass, is taken at its word).
func interactive(r any) bool {
	f, ok := r.(*os.File)
	if !ok {
		return true
	}
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if dn, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, dn) {
		return false
	}
	return true
}

func orEmpty(r io.Reader) io.Reader {
	if r == nil {
		return strings.NewReader("")
	}
	return r
}

func renderSetup(w io.Writer, steps []core.StepInfo, results []setupResult, demo, canAsk bool) {
	remaining, needed, unavailable := 0, 0, 0
	for _, st := range steps {
		if st.State != core.StepDone {
			remaining++
		}
		switch st.State {
		case core.StepNeeded:
			needed++
		case core.StepUnavailable:
			unavailable++
		}
	}
	for _, r := range results {
		if r.Applied {
			fmt.Fprintf(w, "done: %s\n", r.Message)
		} else if r.Error != "" {
			fmt.Fprintf(w, "%s: %s\n", r.Step, r.Error)
		}
	}
	switch {
	case demo:
		fmt.Fprintln(w, "Fixture setup demo (preview-only):")
	case remaining == 0:
		fmt.Fprintln(w, "Nothing left to set up.")
	default:
		fmt.Fprintf(w, "%d step(s) remaining:\n", remaining)
	}
	for _, st := range steps {
		if demo {
			renderDemoSetupStep(w, st)
			continue
		}
		fmt.Fprintf(w, "  %-11s %s\n", st.State, st.Message)
		for _, l := range st.Lines {
			fmt.Fprintf(w, "              %s\n", l)
		}
		if st.Command != "" {
			fmt.Fprintf(w, "              command: %s\n", st.Command)
		}
	}
	if unavailable > 0 {
		fmt.Fprintln(w, "Live setup needs a provider-capable build or configured tools for the unavailable steps.")
		fmt.Fprintf(w, "Try the preview-only fixture demo with `%s setup --demo --dry-run`.\n", brand.Name)
	}
	if !demo && remaining > 0 {
		fmt.Fprintf(w, "What abacus writes, and where: `%s where` (docs/where-abacus-writes.md). Nothing is written until you confirm a step.\n", brand.Name)
	}
	if !demo && needed > 0 && !canAsk {
		fmt.Fprintf(w, "Run `%s setup --yes` to apply available steps, or press the key shown in the TUI. To look around first: `%s tui --demo`.\n", brand.Name, brand.Name)
	}
}

func renderDemoSetupStep(w io.Writer, st core.StepInfo) {
	fmt.Fprintf(w, "  %-11s %s\n", st.State, st.Message)
	if st.Command != "" {
		fmt.Fprintf(w, "              example command: %s\n", st.Command)
	}
}

// runRepair is `abacus setup --repair`: plan the repair, show exactly what it will do, and
// apply it only after --yes or a y at the prompt, through the same audited gate. --dry-run only
// shows the plan. A folder that holds anything else of the user's is refused.
func runRepair(s *core.Setup, d Deps, yes, dry, asJSON bool, expect string) int {
	res := setupResult{Step: core.StepRepair}
	digest := ""
	var finishWith func(code int, ec core.ErrorCode) int
	finish := func(code int) int { return finishWith(code, "") }
	finishWith = func(code int, ec core.ErrorCode) int {
		if asJSON {
			rep := core.SetupRepairReport{Results: []setupResult{res}, PlanDigest: digest}
			if code != core.ExitOK { // the same error object every failing command prints, inside this document
				if ec == "" {
					ec = core.CodeFailed
				}
				b := core.NewErrorDoc(ec, res.Error).Error
				rep.Error = &b
			}
			jsonOut(d.Out, rep)
		}
		return code
	}
	p, err := s.Plan(core.StepRepair)
	if err != nil {
		res.Error = err.Error()
		if !asJSON {
			fmt.Fprintf(d.Err, "repair: %s\n", res.Error)
		}
		return finishWith(core.ExitFail, core.CodeRefused)
	}
	digest = digestFor(d, p.Digest())
	if expect != "" && expect != digest {
		return planChanged(d, "repair", expect, digest) // before anything is printed: under --json this is the error document
	}
	if !asJSON {
		for _, l := range p.Lines {
			fmt.Fprintf(d.Out, "%s\n", l)
		}
	}
	if dry {
		res.Message = "dry run: nothing was changed"
		if !asJSON {
			fmt.Fprintln(d.Out, res.Message)
		}
		return finish(core.ExitOK)
	}
	if !yes {
		if asJSON || d.In == nil || !interactive(d.In) {
			res.Error = "not confirmed: run `" + brand.Name + " setup --repair --yes` to apply the plan above"
			if !asJSON {
				fmt.Fprintln(d.Err, res.Error)
			}
			return finishWith(core.ExitFail, core.CodeRefused)
		}
		fmt.Fprint(d.Out, "Apply this repair? [y/N] ")
		line, _ := bufio.NewReader(d.In).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			res.Error = "not confirmed: nothing was changed"
			if !asJSON {
				fmt.Fprintln(d.Out, res.Error)
			}
			return finishWith(core.ExitFail, core.CodeRefused)
		}
	}
	// A repair re-runs bd init: give the apply its own longer deadline after the confirm prompt.
	sctx, scancel := d.withTimeout(setupStepTimeout)
	sctx = core.WithExecTimeout(sctx, setupStepTimeout)
	msg, err := trapped(d, func() applyOut { m, e := s.Apply(sctx, p.Confirm()); return applyOut{m, e} }).unpack()
	scancel()
	if err != nil {
		res.Error = core.DescribeWriteError(err)
		if !asJSON {
			fmt.Fprintf(d.Err, "repair: %s\n", res.Error)
		}
		return finishWith(core.ExitFail, core.CodeFor(err))
	}
	res.Applied, res.Message = true, msg
	if !asJSON {
		fmt.Fprintf(d.Out, "done: %s\n", msg)
	}
	return finish(core.ExitOK)
}

// applyOut is one setup step's answer, carried out of trapped.
type applyOut struct {
	msg string
	err error
}

func (a applyOut) unpack() (string, error) { return a.msg, a.err }
