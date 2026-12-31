package core

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

// FactoryActor is the QueueActor backed by a factory.v1 adapter program
// (`abacus adapter lambe` or any configured factory_adapter). It preserves the
// safety of the in-process lambe actor: preview by default, a single-use plan
// with audit before and after (ActionApplier), one idempotency key per plan,
// --expect-state, and an unknown outcome whenever an apply was sent but
// not clearly answered. The adapter's `act` is the only write; this type never
// touches lambe's state API or tracker directly.
type FactoryActor struct {
	client *FactoryClient
}

var _ QueueActor = (*FactoryActor)(nil)

// NewFactoryActor builds a QueueActor for an adapter command, e.g.
// []string{self, "adapter", "lambe"} or a configured factory_adapter argv.
func NewFactoryActor(command []string) *FactoryActor {
	c := NewFactoryClient(command)
	c.Timeout = 45 * time.Second // lambe's own --timeout is 30s; give the adapter room
	return &FactoryActor{client: c}
}

// ActionsSupported reports whether the adapter offers `act` (capabilities.actions).
func (a *FactoryActor) ActionsSupported(ctx context.Context) error {
	v, err := a.client.Version(ctx)
	if err != nil {
		return NotApplied("daemon_unavailable", "could not ask the factory adapter whether it can act: "+Sanitize(err.Error()))
	}
	if !v.Capabilities.Has("actions") {
		return NotApplied("incompatible", "this factory adapter has no `act` command: upgrade it to add, retry and stop")
	}
	return nil
}

// ActionArgv is the command an action runs, for display and the audit log.
func (a *FactoryActor) ActionArgv(r ActionRequest) ([]string, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	argv := append([]string(nil), a.client.Command...)
	argv = append(argv, "act", string(r.Action), r.Issue, "--json")
	add := func(flag, v string) {
		if v != "" {
			argv = append(argv, flag, v)
		}
	}
	workflow := r.Workflow
	if r.Action == ActionAdd && workflow == "" && r.DryRun {
		// Previewing an add with no workflow asks the adapter for its list:
		// the adapter answers unknown_workflow with the names it knows.
		workflow = "abacus-list-workflows"
	}
	add("--workflow", workflow)
	add("--reason", r.Reason)
	add("--host", r.Host)
	add("--instance", r.Instance)
	add("--via", r.Via)
	add("--expect-state", r.ExpectState)
	if !r.DryRun {
		argv = append(argv, "--apply", "--idempotency-key", r.Key)
	}
	argv = append(argv, "--timeout", "30s")
	return argv, nil
}

// Act previews (DryRun) or applies one action through the adapter's `act`.
func (a *FactoryActor) Act(ctx context.Context, r ActionRequest) (ActionResult, error) {
	var none ActionResult
	if err := r.Validate(); err != nil {
		return none, err
	}
	argv, err := a.ActionArgv(r)
	if err != nil {
		return none, err
	}
	// Run the exact argv ActionArgv built (not a re-derivation), so the audit
	// log and the command that ran cannot drift apart.
	out, exit, runErr := runArgv(ctx, argv)
	unclear := func(msg string) error {
		if r.DryRun {
			return NotApplied("incompatible", msg)
		}
		return &ActionError{Schema: ActionSchema, Code: "unknown_outcome", Outcome: OutcomeUnknown,
			Message: msg + ": the write may have landed, so resend the same request"}
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return none, unclear("adapter act did not finish (" + Sanitize(runErr.Error()) + ")")
		}
		// A structured error on stdout is an answer even with a non-zero exit.
		var ae ActionError
		if json.Unmarshal(out, &ae) == nil && ae.Code != "" {
			return none, &ae
		}
		if !r.DryRun {
			return none, unclear("adapter act did not finish (" + Sanitize(runErr.Error()) + ")")
		}
		return none, NotApplied("daemon_unavailable", "adapter act: "+Sanitize(runErr.Error()))
	}
	var doc struct {
		ActionResult
		Code      string        `json:"error"`
		Message   string        `json:"message"`
		Outcome   ActionOutcome `json:"outcome"`
		Workflows []string      `json:"workflows"`
	}
	if json.Unmarshal(out, &doc) != nil || doc.Schema != ActionSchema {
		if exit == 2 { // adapter rejected the command line: nothing ran
			return none, NotApplied("incompatible", "adapter rejected the command (exit 2): compare adapter and abacus versions")
		}
		return none, unclear("unreadable answer from adapter act")
	}
	if doc.Code != "" {
		code := Sanitize(doc.Code)
		e := &ActionError{Schema: ActionSchema, Code: code, Message: Sanitize(doc.Message), Outcome: OutcomeUnknown}
		if r.DryRun || (doc.Outcome == OutcomeNotApplied && e.Code != "unknown_outcome") {
			e.Outcome = OutcomeNotApplied
		}
		for _, w := range doc.Workflows {
			e.Workflows = append(e.Workflows, Sanitize(w))
		}
		return none, e
	}
	res := doc.ActionResult
	if exit != 0 || res.Action != r.Action || res.Issue != r.Issue || res.DryRun != r.DryRun || res.Applied == r.DryRun {
		return none, unclear("adapter act answered something other than what was asked")
	}
	for _, s := range []*string{&res.Instance, &res.Machine, &res.StateBefore, &res.StateAfter, &res.ReceiptID, &res.At} {
		*s = Sanitize(*s)
	}
	for i := range res.Effects {
		res.Effects[i] = Sanitize(res.Effects[i])
	}
	return res, nil
}

// runArgv runs argv[0] with argv[1:], returning stdout and the exit code.
// A non-zero exit is not an error: structured answers arrive on stdout.
func runArgv(ctx context.Context, argv []string) ([]byte, int, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return stdout.Bytes(), ee.ExitCode(), nil
		}
		return stdout.Bytes(), -1, err
	}
	return stdout.Bytes(), 0, nil
}
