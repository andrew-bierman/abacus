package core

// The queue action contract, abacus.action.v1: add, retry and stop one issue on a queue backend. Abacus
// owns the format; a backend (Lambe) implements it. Every apply goes through the write gate (single use,
// audit before and after, fail closed) with one idempotency key per confirmed plan.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// ActionSchema is the value of the schema field of every abacus.action.v1 document.
const ActionSchema = "abacus.action.v1"

// ActionSchemaID is the schema field: a closed set of one.
type ActionSchemaID string

// SchemaValues implements SchemaEnum.
func (ActionSchemaID) SchemaValues() []string { return []string{ActionSchema} }

// QueueVerb is what an action does.
type QueueVerb string

const (
	ActionAdd   QueueVerb = "add"
	ActionRetry QueueVerb = "retry"
	ActionStop  QueueVerb = "stop"
)

// SchemaValues implements SchemaEnum.
func (QueueVerb) SchemaValues() []string {
	return []string{string(ActionAdd), string(ActionRetry), string(ActionStop)}
}

// ActionOutcome says what became of a failed action.
type ActionOutcome string

const (
	OutcomeNotApplied ActionOutcome = "not_applied"
	OutcomeUnknown    ActionOutcome = "unknown"
)

// SchemaValues implements SchemaEnum.
func (ActionOutcome) SchemaValues() []string {
	return []string{string(OutcomeNotApplied), string(OutcomeUnknown)}
}

// ActionRequest is one action on one issue. The fields with a JSON name are the wire format; the
// others say where to send it (the host and daemon) and are not part of the document.
type ActionRequest struct {
	Schema      ActionSchemaID `json:"schema"`
	Action      QueueVerb      `json:"action"`
	Issue       string         `json:"issue"`
	Workflow    string         `json:"workflow"`
	Reason      string         `json:"reason"`
	DryRun      bool           `json:"dry_run"`
	ExpectState string         `json:"expect_state"`
	Via         string         `json:"via"`

	// Host is the backend's configured name of another machine; empty means this one.
	Host     string `json:"-"`
	Instance string `json:"-"`
	// Key is the idempotency key, required to apply.
	Key string `json:"-"`
}

// ActionResult is a preview or an applied action.
type ActionResult struct {
	Schema      ActionSchemaID `json:"schema"`
	Action      QueueVerb      `json:"action"`
	Issue       string         `json:"issue"`
	Instance    string         `json:"instance"`
	Machine     string         `json:"machine"`
	DryRun      bool           `json:"dry_run"`
	Applied     bool           `json:"applied"`
	Replayed    bool           `json:"replayed"`
	StateBefore string         `json:"state_before"`
	StateAfter  string         `json:"state_after"`
	Effects     []string       `json:"effects"`
	ReceiptID   string         `json:"receipt_id,omitempty"`
	At          string         `json:"at"`
}

// ActionError is a refused or failed action.
type ActionError struct {
	Schema  ActionSchemaID `json:"schema"`
	Code    string         `json:"error"`
	Message string         `json:"message"`
	Outcome ActionOutcome  `json:"outcome"`
	// Workflows is the known workflow names, with unknown_workflow.
	Workflows []string `json:"workflows,omitempty"`
}

func (e *ActionError) Error() string {
	s := e.Code + ": " + e.Message
	if e.Outcome == OutcomeUnknown {
		return "result unknown: " + s
	}
	return s
}

// Is maps the contract's codes to core's typed errors. An unknown outcome is never anything else.
func (e *ActionError) Is(target error) bool {
	if e.Outcome == OutcomeUnknown {
		return target == ErrOutcomeUnknown
	}
	return target == ErrChanged && e.Code == "state_changed"
}

// ErrorCode is the stable CLI and serve code of this error.
func (e *ActionError) ErrorCode() ErrorCode {
	switch {
	case e.Outcome == OutcomeUnknown:
		return CodeUnknownOutcome
	case e.Code == "state_changed":
		return CodeChanged
	case e.Code == "not_found":
		return CodeNotFound
	case e.Code == "unsupported", e.Code == "incompatible":
		return CodeUnsupported
	case e.Code == "daemon_unavailable", e.Code == "tracker_unavailable", e.Code == "host_offline", e.Code == "host_timeout", e.Code == "lambe_missing":
		return CodeNotConnected
	}
	return CodeRefused
}

// NotApplied is an ActionError for a request that was refused before it was sent.
func NotApplied(code, message string) *ActionError {
	return &ActionError{Schema: ActionSchema, Code: code, Message: message, Outcome: OutcomeNotApplied}
}

// QueueActor is the optional write side of a Queues module. A backend that implements it speaks
// abacus.action.v1.
type QueueActor interface {
	// ActionsSupported says why actions are not offered (backend missing or too old), or nil.
	ActionsSupported(context.Context) error
	// Act previews (DryRun) or applies one action. Errors are *ActionError where the backend said why.
	Act(context.Context, ActionRequest) (ActionResult, error)
	// ActionArgv is the command Act would run, for display and the audit log.
	ActionArgv(ActionRequest) ([]string, error)
}

var actionNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:#/@-]{0,127}$`)

// maxActionReason bounds a stop reason.
const maxActionReason = 500

// Validate checks every field that becomes an argument of a command, here or on another host.
func (r ActionRequest) Validate() error {
	switch r.Action {
	case ActionAdd, ActionRetry, ActionStop:
	default:
		return NotApplied("bad_request", "action is add, retry or stop")
	}
	if !actionNameRE.MatchString(r.Issue) {
		return NotApplied("bad_request", "not a valid issue id")
	}
	for _, f := range []struct{ name, v string }{{"workflow", r.Workflow}, {"host", r.Host}, {"instance", r.Instance}, {"expected state", r.ExpectState}, {"via", r.Via}, {"idempotency key", r.Key}} {
		if f.v != "" && !actionNameRE.MatchString(f.v) {
			return NotApplied("bad_request", "not a valid "+f.name)
		}
	}
	if r.Workflow != "" && r.Action != ActionAdd {
		return NotApplied("bad_request", "a workflow is only for add")
	}
	if r.Reason != "" && r.Action != ActionStop {
		return NotApplied("bad_request", "a reason is only for stop")
	}
	if len(r.Reason) > maxActionReason || strings.IndexFunc(r.Reason, unicode.IsControl) >= 0 {
		return NotApplied("bad_request", fmt.Sprintf("the reason is at most %d bytes on one line", maxActionReason))
	}
	if r.Action == ActionAdd && r.Workflow == "" && !r.DryRun {
		return NotApplied("bad_request", "add needs a workflow")
	}
	if !r.DryRun && r.Key == "" {
		return NotApplied("bad_request", "applying needs an idempotency key")
	}
	return nil
}

// NewActionKey is a fresh idempotency key: one per confirmed plan, reused for every resend of it.
func NewActionKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails since Go 1.24
	return "abacus-" + hex.EncodeToString(b[:])
}

// ActionPlan is a previewed action waiting for the user's yes.
type ActionPlan struct {
	id        uint64
	Request   ActionRequest // what Apply sends: DryRun false, the key and the expected state set
	Preview   ActionResult  // empty for a resend, which has nothing left to preview
	Argv      []string
	Lines     []string
	confirmed bool
	resend    bool // an earlier send of this key may have landed
}

// Confirm marks the plan as explicitly approved by the user.
func (p ActionPlan) Confirm() ActionPlan { p.confirmed = true; return p }

// Resend is the same request with the same key as a new single-use plan, for an unknown outcome. It
// needs a new yes.
func (p ActionPlan) Resend() ActionPlan {
	p.id, p.confirmed, p.resend = planSeq.Add(1), false, true
	return p
}

// Digest identifies what would happen: the target and the state it was previewed in, never the key.
func (p ActionPlan) Digest() string {
	r := p.Request
	return PlanDigest(string(DomainQueues), string(r.Action), []string{r.Issue}, nil, map[string]string{
		"host": r.Host, "instance": r.Instance, "workflow": r.Workflow, "reason": r.Reason, "expect_state": r.ExpectState,
	})
}

// PlanAction previews req with the backend and returns the plan that applies it.
func PlanAction(ctx context.Context, a QueueActor, req ActionRequest) (ActionPlan, error) {
	req.Reason = strings.TrimSpace(req.Reason)
	req.Schema, req.DryRun, req.Key = ActionSchema, true, ""
	if err := req.Validate(); err != nil {
		return ActionPlan{}, err
	}
	pre, err := a.Act(ctx, req)
	if err != nil {
		return ActionPlan{}, err
	}
	req.ExpectState = pre.StateBefore
	if req.Instance == "" {
		req.Instance = pre.Instance
	}
	p, err := actionPlan(a, req, NewActionKey())
	if err != nil {
		return ActionPlan{}, err
	}
	p.Preview = pre
	p.Lines = actionLines(p.Request, &pre)
	return p, nil
}

// PlanActionResend rebuilds the plan of a request already sent under key, without a preview (the state
// may already have moved). The backend answers a repeated key with the original result.
func PlanActionResend(a QueueActor, req ActionRequest, key string) (ActionPlan, error) {
	req.Schema = ActionSchema
	req.Reason = strings.TrimSpace(req.Reason) // as the first send did, or the same key carries another request
	p, err := actionPlan(a, req, key)
	if err != nil {
		return ActionPlan{}, err
	}
	p.Lines, p.resend = actionLines(p.Request, nil), true
	return p, nil
}

func actionPlan(a QueueActor, req ActionRequest, key string) (ActionPlan, error) {
	req.DryRun, req.Key = false, key
	if err := req.Validate(); err != nil {
		return ActionPlan{}, err
	}
	argv, err := a.ActionArgv(req)
	if err != nil {
		return ActionPlan{}, err
	}
	return ActionPlan{id: planSeq.Add(1), Request: req, Argv: argv}, nil
}

func actionLines(r ActionRequest, pre *ActionResult) []string {
	host := r.Host
	if host == "" {
		host = "this machine"
	}
	if pre != nil && pre.Machine != "" && pre.Machine != r.Host {
		host += " (" + Sanitize(pre.Machine) + ")"
	}
	out := []string{string(r.Action) + " " + r.Issue + " on " + host}
	if r.Workflow != "" {
		out = append(out, "workflow: "+r.Workflow)
	}
	if r.Reason != "" {
		out = append(out, "reason: "+r.Reason)
	}
	if pre == nil {
		return append(out, "resend of an earlier request with the same idempotency key")
	}
	if pre.Instance != "" {
		out = append(out, "instance: "+Sanitize(pre.Instance))
	}
	out = append(out, "state: "+Sanitize(pre.StateBefore)+" -> "+Sanitize(pre.StateAfter))
	for _, e := range pre.Effects {
		out = append(out, "effect: "+Sanitize(e))
	}
	return out
}

// stillUnknown keeps a resend's outcome open when this attempt never got to judge the request: not
// reaching the backend says nothing about what the first send did. A refusal from the backend's own
// checks stands.
func stillUnknown(err error) error {
	var ae *ActionError
	if !errors.As(err, &ae) || ae.Outcome == OutcomeUnknown {
		return err
	}
	switch ae.Code {
	case "bad_request", "daemon_unavailable", "tracker_unavailable", "host_offline", "host_timeout", "lambe_missing", "incompatible":
		open := *ae
		open.Outcome = OutcomeUnknown
		open.Message += "; the first send is still unanswered, so resend with the same key"
		return &open
	}
	return err
}

// ActionApplier applies confirmed plans through the write gate.
type ActionApplier struct {
	actor QueueActor
	gate  *gate
}

// NewActionApplier is an applier for actor that records in audit.
func NewActionApplier(actor QueueActor, audit Audit) *ActionApplier {
	return &ActionApplier{actor: actor, gate: newGate(audit)}
}

// Apply runs a confirmed plan once. The attempt is audited first (a failed audit blocks it) and the
// outcome after, with the backend's receipt. An error that leaves the outcome open is ErrOutcomeUnknown.
func (a *ActionApplier) Apply(ctx context.Context, p ActionPlan) (ActionResult, error) {
	if !p.confirmed || p.id == 0 {
		return ActionResult{}, ErrNotConfirmed
	}
	var res ActionResult
	e := AuditEntry{Domain: string(DomainQueues), Verb: string(p.Request.Action), Argv: p.Argv}
	err := a.gate.doAnnotated(p.id, e, func() error {
		var err error
		res, err = a.actor.Act(ctx, p.Request)
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return UnknownOutcome("the request ended before it was answered; resend with the same key")
		}
		if p.resend {
			err = stillUnknown(err)
		}
		return err
	}, func(e *AuditEntry) {
		if res.ReceiptID != "" {
			e.Argv = append(append([]string{}, e.Argv...), "receipt="+Sanitize(res.ReceiptID))
		}
	})
	return res, err
}
