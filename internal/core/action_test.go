package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// The golden documents of abacus.action.v1: a backend keeps its own copy of these.
func TestActionGoldenDocumentsRoundTrip(t *testing.T) {
	for name, v := range map[string]any{"request": &ActionRequest{}, "preview": &ActionResult{}, "applied": &ActionResult{}, "error": &ActionError{}} {
		want, err := os.ReadFile("testdata/action/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(bytes.NewReader(want))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, _ := json.Marshal(v)
		var a, b any
		_ = json.Unmarshal(want, &a)
		_ = json.Unmarshal(got, &b)
		ab, _ := json.Marshal(a)
		bb, _ := json.Marshal(b)
		if string(ab) != string(bb) {
			t.Errorf("%s: %s != %s", name, bb, ab)
		}
	}
}

type fakeActor struct {
	sent []ActionRequest
	err  error
}

func (f *fakeActor) ActionsSupported(context.Context) error { return nil }
func (f *fakeActor) ActionArgv(r ActionRequest) ([]string, error) {
	return []string{"lambe", "act", string(r.Action), r.Issue, "--host", r.Host, "--idempotency-key", r.Key}, nil
}
func (f *fakeActor) Act(_ context.Context, r ActionRequest) (ActionResult, error) {
	f.sent = append(f.sent, r)
	if !r.DryRun && f.err != nil {
		return ActionResult{}, f.err
	}
	res := ActionResult{Schema: ActionSchema, Action: r.Action, Issue: r.Issue, DryRun: r.DryRun, Applied: !r.DryRun, StateBefore: "in_progress", StateAfter: "needs-human"}
	if !r.DryRun {
		res.ReceiptID = "abc123"
	}
	return res, nil
}

func TestActionPlanAppliesOnceWithOneKey(t *testing.T) {
	ctx := context.Background()
	f, au := &fakeActor{}, &memAuditInternal{}
	p, err := PlanAction(ctx, f, ActionRequest{Action: ActionStop, Issue: "proj-42", Host: "mini"})
	if err != nil {
		t.Fatal(err)
	}
	ap := NewActionApplier(f, au)
	if _, err := ap.Apply(ctx, p); !errors.Is(err, ErrNotConfirmed) || len(au.lines) != 0 {
		t.Fatalf("unconfirmed: %v", err)
	}
	if _, err := ap.Apply(ctx, p.Confirm()); err != nil {
		t.Fatal(err)
	}
	if _, err := ap.Apply(ctx, p.Confirm()); !errors.Is(err, ErrAlreadyApplied) {
		t.Fatalf("second apply: %v", err)
	}
	if len(f.sent) != 2 || !f.sent[0].DryRun || f.sent[0].Key != "" || f.sent[1].DryRun || f.sent[1].Key == "" || f.sent[1].ExpectState != "in_progress" {
		t.Fatalf("sent %+v", f.sent)
	}
	if len(au.lines) != 2 || au.lines[0].Phase != "attempt" || au.lines[1].Phase != "ok" || au.lines[0].Domain != "queues" {
		t.Fatalf("audit %+v", au.lines)
	}
	if out := strings.Join(au.lines[1].Argv, " "); !strings.Contains(out, "--host mini") || !strings.HasSuffix(out, "receipt=abc123") {
		t.Errorf("outcome argv %q", out)
	}
}

func TestActionUnknownOutcomeResendsTheSameKey(t *testing.T) {
	ctx := context.Background()
	f, au := &fakeActor{err: context.DeadlineExceeded}, &memAuditInternal{}
	p, err := PlanAction(ctx, f, ActionRequest{Action: ActionRetry, Issue: "proj-42"})
	if err != nil {
		t.Fatal(err)
	}
	ap := NewActionApplier(f, au)
	if _, err := ap.Apply(ctx, p.Confirm()); !errors.Is(err, ErrOutcomeUnknown) || au.lines[1].Phase != "unknown" {
		t.Fatalf("%v %+v", err, au.lines)
	}
	f.err = nil
	again := p.Resend()
	if _, err := ap.Apply(ctx, again); !errors.Is(err, ErrNotConfirmed) {
		t.Fatalf("a resend needs its own yes: %v", err)
	}
	if _, err := ap.Apply(ctx, again.Confirm()); err != nil {
		t.Fatal(err)
	}
	if f.sent[1].Key != f.sent[2].Key {
		t.Errorf("keys differ: %q %q", f.sent[1].Key, f.sent[2].Key)
	}
}

func TestActionValidateAndCodes(t *testing.T) {
	for _, r := range []ActionRequest{
		{Action: "drop", Issue: "a", DryRun: true},
		{Action: ActionStop, Issue: "-rf", DryRun: true},
		{Action: ActionStop, Issue: "a b", DryRun: true},
		{Action: ActionStop, Issue: "a", Host: "$(x)", DryRun: true},
		{Action: ActionStop, Issue: "a", Reason: "x\ny", DryRun: true},
		{Action: ActionRetry, Issue: "a", Workflow: "w", DryRun: true},
		{Action: ActionRetry, Issue: "a"},
	} {
		if r.Validate() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	unknown := &ActionError{Code: "host_timeout", Outcome: OutcomeUnknown}
	if !errors.Is(unknown, ErrOutcomeUnknown) || CodeFor(unknown) != CodeUnknownOutcome {
		t.Error("unknown outcome")
	}
	if e := NotApplied("state_changed", "x"); !errors.Is(e, ErrChanged) || CodeFor(e) != CodeChanged {
		t.Error("state_changed")
	}
}

type memAuditInternal struct{ lines []AuditEntry }

func (m *memAuditInternal) Record(e AuditEntry) error { m.lines = append(m.lines, e); return nil }

type offlineActor struct{ QueueActor }

type resendAudit struct{}

func (resendAudit) Record(AuditEntry) error { return nil }

func (offlineActor) Act(context.Context, ActionRequest) (ActionResult, error) {
	return ActionResult{}, NotApplied("host_offline", "no route")
}
func (offlineActor) ActionArgv(ActionRequest) ([]string, error) { return []string{"lambe"}, nil }

func TestResendThatCannotReachTheBackendStaysUnknown(t *testing.T) {
	a := offlineActor{}
	p, err := PlanActionResend(a, ActionRequest{Action: ActionStop, Issue: "p-1"}, "k1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewActionApplier(a, resendAudit{}).Apply(context.Background(), p.Confirm())
	if !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("want unknown, got %v", err)
	}
}

// A resend is typed again by hand: it must carry the same request as the first send.
func TestResendTrimsTheReasonLikeThePreview(t *testing.T) {
	req := ActionRequest{Action: ActionStop, Issue: "proj-42", Reason: "  wrong branch "}
	first, err := PlanAction(context.Background(), &fakeActor{}, req)
	if err != nil {
		t.Fatal(err)
	}
	req.ExpectState = first.Request.ExpectState
	again, err := PlanActionResend(&fakeActor{}, req, first.Request.Key)
	if err != nil {
		t.Fatal(err)
	}
	if again.Request.Reason != first.Request.Reason || again.Digest() != first.Digest() {
		t.Errorf("resend %+v differs from %+v", again.Request, first.Request)
	}
}
