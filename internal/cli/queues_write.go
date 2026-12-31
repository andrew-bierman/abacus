package cli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

var queueVerbs = []string{"add", "retry", "stop"}

const queueUsage = "usage: abacus queues add|retry|stop ID [--workflow NAME] [--reason TEXT] [--host NAME] [--instance NAME] [--dry-run] [--yes] [--json]"

var shellPlain = regexp.MustCompile(`^[A-Za-z0-9_./:@#=-]+$`)

// shellLine is argv as a line that is safe to paste into a POSIX shell. The reason is free text, often
// taken from a task, so nothing in it may be expanded (core.DisplayArgv's double quotes would).
func shellLine(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		if !shellPlain.MatchString(a) || strings.HasPrefix(a, "#") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		words[i] = a
	}
	return strings.Join(words, " ")
}

// runQueueWrite handles `queues add|retry|stop ID` through the same plan, confirm, single-use and audit
// gate as the other writes. The preview comes from the backend itself (a dry run).
func runQueueWrite(verb string, rest []string, d Deps) int {
	if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
		if hasFlag(rest, "help") || hasFlag(rest, "h") {
			fmt.Fprintln(d.Out, queueUsage)
			return core.ExitOK
		}
		fmt.Fprintf(d.Err, "queues %s needs an issue id first\n%s\n", verb, queueUsage)
		return core.ExitUsage
	}
	req := core.ActionRequest{Action: core.QueueVerb(verb), Issue: rest[0], Via: core.ActionVia("cli")}
	fs := newFlagSet("queues " + verb)
	fs.SetOutput(d.Err)
	var o Options
	o.bind(fs, false, true)
	o.bindConfig(fs)
	var yes, dry, asJSON bool
	var key string
	expectRaw := expectFlag(fs)
	if req.Action == core.ActionAdd {
		fs.StringVar(&req.Workflow, "workflow", "", "the workflow to queue the issue on")
	}
	if req.Action == core.ActionStop {
		fs.StringVar(&req.Reason, "reason", "", "why it is stopped; shown to the operator")
	}
	fs.StringVar(&req.Host, "host", "", "the Lambe configured name of another machine")
	fs.StringVar(&req.Instance, "instance", "", "the run daemon, when a machine has more than one")
	fs.StringVar(&req.ExpectState, "expect-state", "", "with --idempotency-key: the state the first request expected")
	fs.StringVar(&key, "idempotency-key", "", "resend an earlier request whose outcome is unknown")
	fs.BoolVar(&yes, "yes", false, "skip the confirmation prompt")
	fs.BoolVar(&dry, "dry-run", false, "preview the action; change nothing")
	jsonVar(d, fs, &asJSON, "print JSON")
	if fs.Parse(rest[1:]) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "queues %s: unexpected argument %q\n", verb, fs.Arg(0))
		return core.ExitUsage
	}
	if asJSON && !yes && !dry {
		fmt.Fprintf(d.Err, "queues %s: --json needs --yes or --dry-run (it cannot prompt)\n", verb)
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	expect, ok := parseExpect(d, "queues "+verb, expectRaw)
	if !ok {
		return core.ExitUsage
	}
	ctx, cancel := d.withTimeout(writeTimeout)
	defer cancel()
	reg := d.Build(o)
	if code, refused := refuseUnreadableConfigWrite(d, reg, "queues "+verb, core.DomainQueues); refused {
		return code
	}
	actor, _ := core.ResolveProviders(d.detectRegistry(ctx, reg.For(core.DomainQueues))).Queues.(core.QueueActor)
	if argv := factoryAdapterArgv(d, o); len(argv) > 0 {
		// Writes go through the adapter's `act` (factory.v1), not the
		// in-process lambe module, so every supervisor speaks one contract.
		actor = core.NewFactoryActor(argv)
	}
	if actor == nil {
		return failf(d, core.CodeNotConnected, "queues: not connected. %s\n", core.HowToConnectFor(core.DomainQueues))
	}
	if err := actor.ActionsSupported(ctx); err != nil {
		return failf(d, core.CodeFor(err), "queues %s: %s\n", verb, core.Sanitize(err.Error()))
	}
	var plan core.ActionPlan
	var err error
	if key != "" {
		plan, err = core.PlanActionResend(actor, req, key)
	} else {
		plan, err = core.PlanAction(ctx, actor, req)
	}
	if err != nil {
		var ae *core.ActionError
		hint := ""
		if errors.As(err, &ae) && len(ae.Workflows) > 0 {
			hint = " (--workflow " + core.Sanitize(strings.Join(ae.Workflows, "|")) + ")"
		}
		return failf(d, core.CodeFor(err), "queues %s: %s%s\n", verb, core.Sanitize(err.Error()), hint)
	}
	unknown := false
	code := runWrite(d, writeFlow{label: "queues " + verb, lines: plan.Lines, argv: plan.Argv, yes: yes, dry: dry, asJSON: asJSON,
		digest: digestFor(d, plan.Digest()), expect: expect, prompt: "Apply this action? [y/N] ",
		apply: func(actx context.Context, au core.Audit) (any, string, error) {
			res, err := core.NewActionApplier(actor, au).Apply(actx, plan.Confirm())
			unknown = errors.Is(err, core.ErrOutcomeUnknown)
			done := fmt.Sprintf("done: %s %s is now %s (receipt %s)", verb, res.Issue, res.StateAfter, res.ReceiptID)
			if res.Replayed {
				done += "; already applied earlier, nothing changed again"
			}
			return res, done, err
		}})
	if unknown {
		// The command as typed (so --config and the like are kept), with what the preview settled.
		argv := append([]string{brand.Name, "queues", verb}, rest...)
		r := plan.Request
		for _, f := range [][2]string{{"--instance", r.Instance}, {"--expect-state", r.ExpectState}, {"--idempotency-key", r.Key}} {
			if f[1] != "" {
				argv = append(argv, f[0], f[1])
			}
		}
		fmt.Fprintf(d.Err, "resend the same request (never a new one): %s\n", shellLine(append(argv, "--yes")))
	}
	return code
}
