package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeActAdapter answers version/act like lambe's `act --json`, recording
// every act argv to $FAKE_ACT_LOG. Preview add with the sentinel workflow
// returns unknown_workflow; apply returns a receipt derived from the key.
func fakeActAdapter(t *testing.T) string {
	t.Helper()
	body := `
case "$1" in
version) printf '%s\n' '{"version":"fake-1","api_version":1,"capabilities":{"lanes":true,"attention":true,"runs":true,"actions":true,"preview":true,"idempotency":true,"expect_state":true,"reason":true,"workflow":true}}' ;;
act)
  printf '%s\n' "$*" >> "$FAKE_ACT_LOG"
  apply=0; key=""; wf=""; verb="$2"; id="$3"
  while [ $# -gt 0 ]; do case "$1" in --apply) apply=1;; --idempotency-key) shift; key="$1";; --workflow) shift; wf="$1";; esac; shift; done
  if [ "$wf" = "abacus-list-workflows" ]; then
    printf '%s\n' '{"schema":"abacus.action.v1","error":"unknown_workflow","message":"choose a workflow","outcome":"not_applied","workflows":["implement","review"]}'
    exit 0
  fi
  if [ "$apply" = 1 ]; then
    printf '%s\n' "{\"schema\":\"abacus.action.v1\",\"action\":\"$verb\",\"issue\":\"$id\",\"dry_run\":false,\"applied\":true,\"state_before\":\"running\",\"state_after\":\"needs-human\",\"effects\":[\"parked\"],\"receipt_id\":\"receipt-$key\",\"at\":\"2026-12-31T00:00:00Z\"}"
  else
    printf '%s\n' "{\"schema\":\"abacus.action.v1\",\"action\":\"$verb\",\"issue\":\"$id\",\"dry_run\":true,\"applied\":false,\"state_before\":\"running\",\"state_after\":\"needs-human\",\"effects\":[\"parked\"],\"at\":\"2026-12-31T00:00:00Z\"}"
  fi ;;
esac
`
	p := filepath.Join(t.TempDir(), "adapter.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFactoryActorPreviewThenApplyAudit(t *testing.T) {
	log := filepath.Join(t.TempDir(), "argv.log")
	t.Setenv("FAKE_ACT_LOG", log)
	a := NewFactoryActor([]string{fakeActAdapter(t)})
	ctx := context.Background()
	if err := a.ActionsSupported(ctx); err != nil {
		t.Fatalf("ActionsSupported: %v", err)
	}
	plan, err := PlanAction(ctx, a, ActionRequest{Action: ActionStop, Issue: "ISS-1", Reason: "done"})
	if err != nil {
		t.Fatalf("PlanAction: %v", err)
	}
	if plan.Preview.DryRun != true || plan.Preview.StateBefore != "running" {
		t.Fatalf("preview = %+v", plan.Preview)
	}
	if plan.Request.Key == "" || plan.Request.ExpectState != "running" {
		t.Fatalf("plan request = %+v", plan.Request)
	}
	// Audit before and after, single use: apply once, second apply refused.
	au := &memAuditInternal{}
	audit := au
	ap := NewActionApplier(a, audit)
	res, err := ap.Apply(ctx, plan.Confirm())
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !res.Applied || res.ReceiptID == "" || res.StateAfter != "needs-human" {
		t.Fatalf("result = %+v", res)
	}
	if len(au.lines) != 2 {
		t.Fatalf("audit entries = %d, want 2 (before + after): %+v", len(au.lines), au.lines)
	}
	if !strings.Contains(au.lines[0].Argv[len(au.lines[0].Argv)-1], "30s") {
		t.Fatalf("audit argv missing --timeout: %v", au.lines[0].Argv)
	}
	if !strings.Contains(strings.Join(au.lines[1].Argv, " "), "receipt="+res.ReceiptID) {
		t.Fatalf("after audit missing receipt: %v", au.lines[1].Argv)
	}
	if _, err := ap.Apply(ctx, plan.Confirm()); !errors.Is(err, ErrAlreadyApplied) {
		t.Fatalf("second apply of same plan should be refused (single use): %v", err)
	}
	// Preview argv: no --apply, no key; apply argv: --apply + key + expect-state.
	raw, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("act calls = %d, want 2:\n%s", len(lines), raw)
	}
	if strings.Contains(lines[0], "--apply") || strings.Contains(lines[0], "--idempotency-key") {
		t.Fatalf("preview argv = %s", lines[0])
	}
	if !strings.Contains(lines[1], "--apply") || !strings.Contains(lines[1], "--idempotency-key") || !strings.Contains(lines[1], "--expect-state running") {
		t.Fatalf("apply argv = %s", lines[1])
	}
}

func TestFactoryActorAddPreviewListsWorkflows(t *testing.T) {
	t.Setenv("FAKE_ACT_LOG", filepath.Join(t.TempDir(), "log"))
	a := NewFactoryActor([]string{fakeActAdapter(t)})
	_, err := PlanAction(context.Background(), a, ActionRequest{Action: ActionAdd, Issue: "ISS-2"})
	var ae *ActionError
	if !errors.As(err, &ae) || ae.Code != "unknown_workflow" || len(ae.Workflows) != 2 {
		t.Fatalf("add preview err = %v (%T), want unknown_workflow with 2 workflows", err, err)
	}
}

func TestFactoryActorUnknownOutcomeOnTimeout(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\nversion) printf '%s\\n' '{\"version\":\"slow\",\"api_version\":1,\"capabilities\":{\"actions\":true}}' ;;\nact) sleep 2; printf '%s\\n' '{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"ISS-1\",\"dry_run\":false,\"applied\":true}' ;;\nesac\n"
	p := filepath.Join(dir, "adapter.sh")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	a := NewFactoryActor([]string{p})
		ctx, cancel := context.WithTimeout(context.Background(), 200*1000*1000)
	defer cancel()
	_, err := a.Act(ctx, ActionRequest{Action: ActionStop, Issue: "ISS-1", DryRun: false, Key: "k1"})
	if !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("timeout err = %v, want ErrOutcomeUnknown", err)
	}
}

func TestFactoryActorRefusalKeepsNotApplied(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\nversion) printf '%s\\n' '{\"version\":\"fake\",\"api_version\":1,\"capabilities\":{\"actions\":true}}' ;;\nact) printf '%s\\n' '{\"schema\":\"abacus.action.v1\",\"error\":\"state_changed\",\"message\":\"moved\",\"outcome\":\"not_applied\"}'; exit 1 ;;\nesac\n"
	p := filepath.Join(dir, "adapter.sh")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	a := NewFactoryActor([]string{p})
	_, err := a.Act(context.Background(), ActionRequest{Action: ActionStop, Issue: "ISS-1", DryRun: false, Key: "k1"})
	var ae *ActionError
	if !errors.As(err, &ae) || ae.Outcome != OutcomeNotApplied || ae.Code != "state_changed" {
		t.Fatalf("refusal = %v, want state_changed not_applied", err)
	}
}
