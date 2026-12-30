package serve

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/andrew-bierman/abacus/internal/core"
)

// planQueue plans `queues add|retry|stop`: the backend's own dry run, held with one idempotency key and
// applied once. A plan with idempotency_key resends an earlier request whose outcome is unknown.
func (e *Engine) planQueue(verb core.QueueVerb) handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p struct {
			ID          string `json:"id"`
			Workflow    string `json:"workflow"`
			Reason      string `json:"reason"`
			Host        string `json:"host"`
			Instance    string `json:"instance"`
			Key         string `json:"idempotency_key"`
			ExpectState string `json:"expect_state"`
		}
		if err := decodeParams(raw, &p); err != nil {
			return nil, err
		}
		req := core.ActionRequest{Action: verb, Issue: p.ID, Workflow: p.Workflow, Reason: p.Reason, Host: p.Host, Instance: p.Instance, ExpectState: p.ExpectState, Via: core.ActionVia("serve")}
		actor, _ := core.ResolveProviders(e.entries(ctx, core.DomainQueues)).Queues.(core.QueueActor)
		if actor == nil {
			return nil, failErr(core.CodeNotConnected, "queues: not connected. %s", core.HowToConnectFor(core.DomainQueues))
		}
		var plan core.ActionPlan
		var err error
		if p.Key != "" {
			plan, err = core.PlanActionResend(actor, req, p.Key)
		} else {
			plan, err = core.PlanAction(ctx, actor, req)
		}
		if err != nil {
			return nil, failErr(core.CodeFor(err), "queues %s: %s", verb, core.Sanitize(err.Error()))
		}
		h := &heldPlan{kind: "queue", digest: plan.Digest()}
		h.apply = func(ctx context.Context) (*core.ServeApplied, bool, error) {
			res, err := core.NewActionApplier(actor, e.audit()).Apply(ctx, plan.Confirm())
			if err != nil {
				var ae *core.AuditError
				var refused *core.ActionError
				wrote := !errors.As(err, &ae) && !(errors.As(err, &refused) && refused.Outcome == core.OutcomeNotApplied)
				return nil, wrote, gateErr(err, h.id, h.digest)
			}
			return &core.ServeApplied{PlanID: h.id, PlanDigest: h.digest, Kind: "queue", Outcome: "applied", Queue: &res}, true, nil
		}
		return e.hold(h, core.ServePlan{Op: string(verb), Lines: plan.Lines, Argv: plan.Argv, IdempotencyKey: plan.Request.Key}), nil
	}
}
