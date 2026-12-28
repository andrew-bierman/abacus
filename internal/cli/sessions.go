package cli

import (
	"context"
	"fmt"

	"github.com/andrew-bierman/abacus/internal/abtop"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/rex"
)

// triageModule is the optional capability a Rex module has (Module.Triage). It is an interface so
// a test module can supply a snapshot without running rex.
type triageModule interface {
	Triage(context.Context) rex.TriageResult
}

// runSessions handles `sessions [--json] [--demo]`: Rex's optional rex-status triage in three
// attention buckets (needs you, working, quiet) with the away-note delta and health. It is
// read-only and never fails because rex-status is absent: the report says unavailable, exit 0.
func runSessions(rest []string, d Deps) int {
	fs := newFlagSet("sessions")
	fs.SetOutput(d.Err)
	var o Options
	var asJSON bool
	jsonVar(d, fs, &asJSON, "print JSON")
	o.bind(fs, false, true)
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "sessions: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	if o.Demo {
		rep := abtop.DemoSessionsReport()
		return writeSessionsReport(d, rep, asJSON)
	}
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	// Sessions reads only Rex, so no other tool is detected or unpacked.
	entries := d.detectRegistry(ctx, d.Build(o).Only("rex"))
	res := rex.TriageResult{State: rex.TriageUnavailable, Note: "Rex triage is not available (optional)"}
	for _, e := range entries {
		if m, ok := e.Module.(triageModule); ok {
			res = m.Triage(ctx)
			break
		}
	}
	return writeSessionsReport(d, abtop.NewSessionsReport(res), asJSON)
}

func writeSessionsReport(d Deps, rep abtop.SessionsReport, asJSON bool) int {
	if asJSON {
		jsonOut(d.Out, rep)
		return core.ExitOK
	}
	abtop.RenderSessionsText(d.Out, rep)
	return core.ExitOK
}
