package probes

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestApplyProbeMap_ReshapesToQuotaV1(t *testing.T) {
	t.Parallel()
	raw := []byte(`{
  "accounts": [
    {
      "alias": "work",
      "plan": "max",
      "five_hour": {"pct": 37.5, "resets_at": "2026-12-29T04:00:00Z"},
      "seven_day": {"pct": 12.0, "resets_at": "2027-01-04T00:00:00Z"}
    }
  ]
}`)
	expr := `{
  schema: "abacus.quota.v1",
  probe: "cswap",
  host: $host,
  collected_at: $now,
  ttl_seconds: 60,
  entries: [.accounts[] | {
    provider: "claude",
    account: .alias,
    plan: .plan,
    windows: [
      {name: "5h", window_minutes: 300, used_pct: .five_hour.pct, resets_at: .five_hour.resets_at},
      {name: "7d", window_minutes: 10080, used_pct: .seven_day.pct, resets_at: .seven_day.resets_at}
    ]
  }]
}`
	fixedNow := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	mapped, err := ApplyProbeMapWithVars(context.Background(), raw, expr, fixedNow, "macmini")
	if err != nil {
		t.Fatalf("ApplyProbeMapWithVars: %v", err)
	}
	q, err := DecodeQuota(mapped)
	if err != nil {
		t.Fatalf("DecodeQuota: %v (json=%s)", err, string(mapped))
	}
	if q.Host != "macmini" || len(q.Entries) != 1 || q.Entries[0].Account != "work" {
		t.Fatalf("unexpected decoded quota: %+v", q)
	}
	if *q.Entries[0].Windows[0].UsedPct != 37.5 {
		t.Fatalf("5h used_pct = %v, want 37.5", *q.Entries[0].Windows[0].UsedPct)
	}
}

func TestApplyProbeMap_Errors(t *testing.T) {
	t.Parallel()
	if _, err := ApplyProbeMap(context.Background(), []byte(`{}`), ""); err == nil {
		t.Fatal("expected error for empty mapExpr")
	}
	if _, err := ApplyProbeMap(context.Background(), []byte(`not-json`), `.`); err == nil {
		t.Fatal("expected error for invalid JSON input")
	}
	if _, err := ApplyProbeMap(context.Background(), []byte(`{}`), `.invalid[`); err == nil || !strings.Contains(err.Error(), "parse probe map") {
		t.Fatalf("expected parse error, got %v", err)
	}
	if _, err := ApplyProbeMap(context.Background(), []byte(`{}`), `empty`); err == nil || !strings.Contains(err.Error(), "no output") {
		t.Fatalf("expected no output error, got %v", err)
	}
}
