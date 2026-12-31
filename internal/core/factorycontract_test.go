package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFakeAdapter(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "adapter.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

const fakeAdapterBody = `
case "$1" in
version) printf '%s\n' '{"version":"fake-1","api_version":1,"capabilities":{"lanes":true,"attention":true,"runs":true,"actions":true,"preview":true,"idempotency":true,"expect_state":true,"reason":true,"workflow":true}}' ;;
doctor) printf '%s\n' '[{"name":"fake","status":"ok","detail":"fine"}]' ;;
lanes) printf '%s\n' '{"schema_version":1,"lanes":[{"host":"fake","active_count":1,"blocked_count":0,"stalled_count":0,"items":[{"key":"f1","kind":"run","id":"f1","host":"fake","state":"running","tone":"ok"}]}]}' ;;
attention) printf '%s\n' '{"schema_version":1,"attention":[{"id":"f1","kind":"needs-input","host":"fake","reason":"needs input","tone":"warn"}]}' ;;
runs) printf '%s\n' '{"schema_version":1,"runs":[{"issue":"f1","state":"running","machine":"fake","actor":"fake","stalled":false}]}' ;;
act)
  apply=0; for a in "$@"; do [ "$a" = "--apply" ] && apply=1; done
  if [ "$apply" = 1 ]; then
    printf '%s\n' '{"schema":"abacus.action.v1","action":"stop","issue":"f1","dry_run":false,"applied":true,"state_before":"running","state_after":"running","effects":[],"receipt_id":"r1","at":"2026-01-01T00:00:00Z"}'
  else
    printf '%s\n' '{"schema":"abacus.action.v1","action":"stop","issue":"f1","dry_run":true,"applied":false,"state_before":"running","state_after":"running","effects":[],"at":"2026-01-01T00:00:00Z"}'
  fi ;;
esac
`

func TestFactoryClientVerbs(t *testing.T) {
	c := NewFactoryClient([]string{writeFakeAdapter(t, fakeAdapterBody)})
	ctx := context.Background()
	v, err := c.Version(ctx)
	if err != nil || v.APIVersion != 1 || !v.Capabilities.Has("lanes") || v.Capabilities.Has("quota") {
		t.Fatalf("version: %+v %v", v, err)
	}
	if !c.Has(ctx, "actions") || c.Has(ctx, "spend") {
		t.Fatal("Has gating wrong")
	}
	if d, err := c.Doctor(ctx); err != nil || len(d) != 1 || d[0].Status != StatusOK {
		t.Fatalf("doctor: %+v %v", d, err)
	}
	if l, err := c.Lanes(ctx); err != nil || len(l.Lanes) != 1 || len(l.Lanes[0].Items) != 1 {
		t.Fatalf("lanes: %+v %v", l, err)
	}
	if a, err := c.Attention(ctx); err != nil || len(a.Attention) != 1 {
		t.Fatalf("attention: %+v %v", a, err)
	}
	if r, err := c.Runs(ctx); err != nil || len(r.Runs) != 1 || r.Runs[0].ID != "f1" {
		t.Fatalf("runs (issue alias): %+v %v", r, err)
	}
	pre, err := c.Act(ctx, ActionRequest{Action: ActionStop, Issue: "f1", DryRun: true})
	if err != nil || !pre.DryRun || pre.Applied {
		t.Fatalf("act preview: %+v %v", pre, err)
	}
	applied, err := c.Act(ctx, ActionRequest{Action: ActionStop, Issue: "f1", DryRun: false, Key: "k1"})
	if err != nil || !applied.Applied || applied.ReceiptID != "r1" {
		t.Fatalf("act apply: %+v %v", applied, err)
	}
}

func TestFactoryClientTimeoutIsUnknownOutcome(t *testing.T) {
	c := NewFactoryClient([]string{writeFakeAdapter(t, "sleep 5\n")})
	c.Timeout = 50 * time.Millisecond
	_, err := c.Act(context.Background(), ActionRequest{Action: ActionStop, Issue: "f1", DryRun: true})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if ae, ok := err.(*ActionError); !ok || ae.Outcome != OutcomeUnknown {
		t.Fatalf("timeout should be unknown outcome, got %T %v", err, err)
	}
}

func TestParseFactoryAdapter(t *testing.T) {
	if got, err := ParseFactoryAdapter(`["/x/adapter.sh"]`); err != nil || len(got) != 1 {
		t.Fatalf("parse: %v %v", got, err)
	}
	if _, err := ParseFactoryAdapter(`not json`); err == nil {
		t.Fatal("expected error for non-JSON")
	}
	if _, err := ParseFactoryAdapter(`[]`); err == nil {
		t.Fatal("expected error for empty list")
	}
}

func TestFactoryAdapterConfigKey(t *testing.T) {
	var c Config
	if err := c.Set("factory_adapter", `["/x/adapter.sh"]`); err != nil {
		t.Fatal(err)
	}
	v, err := c.Get("factory_adapter")
	if err != nil || v != `["/x/adapter.sh"]` {
		t.Fatalf("get: %q %v", v, err)
	}
	if err := c.Set("factory_adapter", `[]`); err == nil {
		t.Fatal("expected error for empty list")
	}
}
