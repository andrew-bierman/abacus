package lambe

// The write side of the module: abacus.action.v1 through `lambe act ... --json`. It runs the binary and
// nothing else, never the state API, so a host's tokens stay on the host and lambe applies its own rules.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os/exec"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

var _ core.QueueActor = (*Module)(nil)

const (
	// actTimeout is what lambe is given; actExecTimeout is when abacus stops waiting for lambe itself.
	actTimeout     = "30s"
	actExecTimeout = 45 * time.Second
)

// ActionsSupported is nil when the lambe found here has `act`. Demo mode previews only, and offers it.
func (m *Module) ActionsSupported(ctx context.Context) error {
	if m.o.Demo {
		return nil
	}
	bin := m.Bin()
	if bin == "" {
		return core.NotApplied("lambe_missing", "Lambe was not found, so there is nothing to act with")
	}
	m.mu.Lock()
	known := m.actBin == bin
	m.mu.Unlock()
	if known {
		return nil
	}
	_, exit, err := m.o.Runner.Run(ctx, bin, "help", "act")
	if err != nil {
		return core.NotApplied("daemon_unavailable", "could not ask Lambe whether it can act: "+core.Sanitize(err.Error()))
	}
	if exit != 0 {
		return core.NotApplied("incompatible", "this Lambe has no `act` command: upgrade Lambe to add, retry and stop")
	}
	m.mu.Lock()
	m.actBin = bin
	m.mu.Unlock()
	return nil
}

// ActionArgv is the command an action runs, with lambe by name.
func (m *Module) ActionArgv(r core.ActionRequest) ([]string, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	argv := []string{"lambe", "act", string(r.Action), r.Issue}
	add := func(flag, v string) {
		if v != "" {
			argv = append(argv, flag, v)
		}
	}
	workflow := r.Workflow
	if r.Action == core.ActionAdd && workflow == "" {
		workflow = listWorkflows // only reachable in a preview: applying needs a workflow
	}
	add("--workflow", workflow)
	add("--reason", r.Reason)
	add("--host", r.Host)
	add("--instance", r.Instance)
	if r.Host == "" { // on another machine lambe uses that host's configured state directories
		add("--state-dir", m.o.StateDir)
	}
	if !r.DryRun {
		argv = append(argv, "--apply", "--idempotency-key", r.Key)
	}
	add("--expect-state", r.ExpectState)
	add("--via", r.Via)
	cfg, _ := m.config()
	add("--config", cfg)
	return append(argv, "--timeout", actTimeout, "--json"), nil
}

// Act previews or applies one action. After an apply was sent, anything but a clear answer is an unknown
// outcome: it is never reported as not applied.
func (m *Module) Act(ctx context.Context, r core.ActionRequest) (core.ActionResult, error) {
	var none core.ActionResult
	if err := r.Validate(); err != nil {
		return none, err
	}
	if m.o.Demo {
		return demoAct(r)
	}
	if err := m.ActionsSupported(ctx); err != nil {
		return none, err
	}
	argv, err := m.ActionArgv(r)
	if err != nil {
		return none, err
	}
	if !r.DryRun {
		defer m.hostsStale.Store(true)
	}
	out, exit, err := m.act.Run(core.WithExecTimeout(ctx, actExecTimeout), m.Bin(), argv[1:]...)
	unclear := func(msg string) error {
		if r.DryRun {
			return core.NotApplied("incompatible", msg)
		}
		return &core.ActionError{Schema: core.ActionSchema, Code: "unknown_outcome", Outcome: core.OutcomeUnknown,
			Message: msg + ": the write may have landed, so resend the same request"}
	}
	if err != nil {
		switch {
		case errors.Is(err, core.ErrNotStarted), errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
			return none, core.NotApplied("lambe_missing", "lambe could not be started: "+core.Sanitize(err.Error()))
		case r.DryRun:
			return none, core.NotApplied("daemon_unavailable", "lambe act: "+core.Sanitize(err.Error()))
		}
		return none, unclear("lambe act did not finish (" + core.Sanitize(err.Error()) + ")")
	}
	var doc struct {
		core.ActionResult
		Code      string             `json:"error"`
		Message   string             `json:"message"`
		Outcome   core.ActionOutcome `json:"outcome"`
		Workflows []string           `json:"workflows"`
	}
	if json.NewDecoder(bytes.NewReader(out)).Decode(&doc) != nil || doc.Schema != core.ActionSchema {
		if exit == 2 { // lambe rejected the command line: nothing ran
			return none, core.NotApplied("incompatible", "lambe rejected the command (exit 2): compare lambe and abacus versions")
		}
		return none, unclear("unreadable answer from lambe act")
	}
	if doc.Code != "" {
		code := core.Sanitize(doc.Code)
		e := &core.ActionError{Schema: core.ActionSchema, Code: code, Message: actionMessage(code, core.Sanitize(doc.Message)), Outcome: core.OutcomeUnknown}
		if r.DryRun || (doc.Outcome == core.OutcomeNotApplied && e.Code != "unknown_outcome") {
			e.Outcome = core.OutcomeNotApplied
		}
		for _, w := range doc.Workflows {
			e.Workflows = append(e.Workflows, core.Sanitize(w))
		}
		return none, e
	}
	res := doc.ActionResult
	if exit != 0 || res.Action != r.Action || res.Issue != r.Issue || res.DryRun != r.DryRun || res.Applied == r.DryRun {
		return none, unclear("lambe act answered something other than what was asked")
	}
	for _, s := range []*string{&res.Instance, &res.Machine, &res.StateBefore, &res.StateAfter, &res.ReceiptID, &res.At} {
		*s = core.Sanitize(*s)
	}
	for i := range res.Effects {
		res.Effects[i] = core.Sanitize(res.Effects[i])
	}
	return res, nil
}

// actionMessage keeps lambe's refusal, but if a lambe says operator actions are off without naming
// its setting (older or reworded output), tells the operator to set stateapi.actions: true.
func actionMessage(code, message string) string {
	low := strings.ToLower(message)
	if code != "unsupported" || !strings.Contains(low, "operator actions") ||
		(!strings.Contains(low, "off") && !strings.Contains(low, "disabled")) ||
		strings.Contains(message, "stateapi.actions") {
		return message
	}
	return strings.TrimSuffix(strings.TrimSpace(message), ".") + "; set stateapi.actions: true"
}

// listWorkflows is a workflow name nothing has. `lambe act add` needs one, and previewing with this
// makes it answer unknown_workflow with the names it knows.
const listWorkflows = "abacus-list-workflows"

// demoWorkflows are the workflows the demo knows.
var demoWorkflows = []string{"implement", "review"}

// demoAct previews against the fixtures. Nothing can be applied in demo mode.
func demoAct(r core.ActionRequest) (core.ActionResult, error) {
	if !r.DryRun {
		return core.ActionResult{}, core.NotApplied("unsupported", "demo data cannot be changed")
	}
	v, err := demoView()
	if err != nil {
		return core.ActionResult{}, err
	}
	state := "open"
	for _, x := range v.Snapshot.Runs {
		if x.Issue == r.Issue {
			state = "in_progress"
		}
	}
	for _, x := range v.Snapshot.NeedsHuman {
		if x.Issue == r.Issue {
			state = "needs-human"
		}
	}
	res := core.ActionResult{Schema: core.ActionSchema, Action: r.Action, Issue: r.Issue, Instance: "demo", Machine: "demo", DryRun: true, StateBefore: state}
	refuse := func(code, msg string) (core.ActionResult, error) {
		return core.ActionResult{}, core.NotApplied(code, msg)
	}
	switch r.Action {
	case core.ActionAdd:
		known := false
		for _, w := range demoWorkflows {
			known = known || w == r.Workflow
		}
		if !known {
			return core.ActionResult{}, &core.ActionError{Schema: core.ActionSchema, Code: "unknown_workflow", Outcome: core.OutcomeNotApplied,
				Message: "choose a workflow: " + strings.Join(demoWorkflows, ", "), Workflows: demoWorkflows}
		}
		if state != "open" {
			return refuse("not_eligible", r.Issue+" is "+state)
		}
		res.StateAfter, res.Effects = "open", []string{"add the " + r.Workflow + " workflow label", "dispatch on the next tick"}
	case core.ActionRetry:
		if state != "needs-human" {
			return refuse("not_retryable", r.Issue+" is "+state)
		}
		res.StateAfter, res.Effects = "open", []string{"clear the park and the retry counters", "dispatch on the next tick"}
	case core.ActionStop:
		if state == "needs-human" {
			return refuse("not_stoppable", r.Issue+" is already waiting for a person")
		}
		res.StateAfter, res.Effects = "needs-human", []string{"park as needs-human", "cancel the running agent on the next tick; workspace kept"}
	}
	return res, nil
}
