package serve_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/demo"
)

// wantSpent checks the answer of an apply whose request ended after the claim and before the write: "timeout" with
// the plan named, nothing sent or audited, and the plan spent.
func wantSpent(t *testing.T, c *client, f *fixture, m rpcMsg, planID string) *rpcError {
	t.Helper()
	e := m.wantErr(t, core.CodeTimeout)
	if e.Data.PlanID != planID || e.Data.Outcome != "not_applied" || e.Data.UnknownOutcome || !strings.Contains(e.Message, "nothing was written") {
		t.Errorf("%+v", e)
	}
	if f.tasks.runs() != 0 || f.audit.phases() != "" {
		t.Errorf("writes=%d audit=%q", f.tasks.runs(), f.audit.phases())
	}
	c.call("apply", map[string]any{"plan_id": planID}).wantErr(t, core.CodeChanged)
	return e
}

// holdReads makes every read of a task wait for its request to end, and then return what end says.
func holdReads(f *fixture, end func(context.Context) error) (started chan struct{}) {
	started = make(chan struct{}, 8)
	f.tasks.mu.Lock()
	f.tasks.readSlow = func(ctx context.Context) error { started <- struct{}{}; <-ctx.Done(); return end(ctx) }
	f.tasks.mu.Unlock()
	return started
}

// The re-read can answer just as the request is cancelled: the write must not start then.
func TestACancelAsTheReReadAnswersWritesNothing(t *testing.T) {
	for method, id := range map[string]string{"plan.task.close": "ac-12", "plan.task.reopen": "ac-03"} {
		t.Run(method, func(t *testing.T) {
			c, f := readyClient(t)
			p := plan(t, c, method, map[string]any{"id": id})
			started := holdReads(f, func(context.Context) error { return nil })
			req := c.send("apply", map[string]any{"plan_id": p.PlanID})
			<-started
			c.cancel(req)
			if e := wantSpent(t, c, f, c.await(req), p.PlanID); e.Code != -32800 {
				t.Errorf("code %d", e.Code)
			}
		})
	}
}

// A batch whose request ends in the first re-read sent nothing. It is a timeout like a single write, not a result:
// its tasks are neither "partial" nor, worse, of unknown outcome.
func TestABatchThatEndsBeforeItsFirstWriteIsATimeout(t *testing.T) {
	batch := map[string]any{"ids": []string{"ac-12", "ac-15"}, "op": "priority", "value": "4"}
	t.Run("cancel", func(t *testing.T) {
		c, f := readyClient(t)
		p := plan(t, c, "plan.tasks.bulk", batch)
		started := holdReads(f, context.Context.Err)
		req := c.send("apply", map[string]any{"plan_id": p.PlanID})
		<-started
		c.cancel(req)
		if e := wantSpent(t, c, f, c.await(req), p.PlanID); e.Code != -32800 {
			t.Errorf("code %d", e.Code)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		c, f := readyClient(t)
		p := plan(t, c, "plan.tasks.bulk", batch)
		holdReads(f, context.Context.Err)
		wantSpent(t, c, f, c.call("apply", map[string]any{"plan_id": p.PlanID}, 1000), p.PlanID)
	})
}

// Once a task of the batch was written, a cancel leaves a result that says which.
func TestABatchCancelledAfterAWriteIsAResult(t *testing.T) {
	c, f := readyClient(t)
	p := plan(t, c, "plan.tasks.bulk", map[string]any{"ids": []string{"ac-12", "ac-15"}, "op": "priority", "value": "4"})
	var started chan struct{}
	armed := make(chan struct{})
	f.tasks.mu.Lock()
	f.tasks.runHook = func(context.Context, []string) error {
		started = holdReads(f, context.Context.Err)
		close(armed)
		return nil
	}
	f.tasks.mu.Unlock()
	req := c.send("apply", map[string]any{"plan_id": p.PlanID})
	<-armed
	<-started
	c.cancel(req)
	var a core.ServeApplied
	c.await(req).into(t, &a)
	if a.Outcome != "partial" || a.Bulk.Applied != 1 || len(a.Bulk.Items) != 2 {
		t.Errorf("%+v", a.Bulk)
	}
	c.call("apply", map[string]any{"plan_id": p.PlanID}).wantErr(t, core.CodeAlreadyApplied)
}

// probedGuide is the actor guide behind a probe the test holds: like a tool that is asked again at apply, it keeps its
// last answer when the request ends first.
type probedGuide struct {
	guideMod
	hold    chan struct{} // closed: the next probes wait for their request to end
	started chan struct{}
}

func (g probedGuide) Guide(ctx context.Context) *core.Guide {
	select {
	case <-g.hold:
		select {
		case g.started <- struct{}{}:
		default:
		}
		<-ctx.Done()
	default:
	}
	return g.guideMod.Guide(ctx)
}

// A setup step whose request is cancelled while the step is planned again is not run.
func TestASetupStepCancelledInItsRecheckIsNotRun(t *testing.T) {
	f := newFixture(t)
	g := probedGuide{guideMod{&modtest.Fake{IDStr: "actor-guide", Det: core.Detection{State: core.Ready, Version: "1"}}, f.cfg.Config}, make(chan struct{}), make(chan struct{}, 1)}
	f.cfg.Build = func() *core.Registry {
		return core.NewRegistry(lambe.NewDemo(), f.leases, f.tasks, f.board, fixedAgents{demo.NewAgents()}, g)
	}
	c := startClient(t, f.cfg)
	c.init()
	p := plan(t, c, "plan.setup", map[string]any{"step": "actor"})
	close(g.hold)
	req := c.send("apply", map[string]any{"plan_id": p.PlanID})
	select {
	case <-g.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the step was not checked again")
	}
	c.cancel(req)
	wantSpent(t, c, f, c.await(req), p.PlanID)
	if cfg, _ := f.cfg.Config.Load(); cfg.Actor != "" {
		t.Errorf("the step ran after its request was cancelled: actor %q", cfg.Actor)
	}
}
