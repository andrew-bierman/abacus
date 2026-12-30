package probes

import (
	"context"
	"errors"
	"fmt"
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

func TestApplyProbeMapCachesCompiledCodeAndEvictsWhenFull(t *testing.T) {
	probeMapCacheMu.Lock()
	clear(probeMapCache)
	probeMapCacheMu.Unlock()

	expr := `{host: $host, now: $now, v: .x}`
	c1, err := compileProbeMap(expr)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := compileProbeMap(expr)
	if err != nil {
		t.Fatal(err)
	}
	if c1 != c2 {
		t.Fatal("expected compileProbeMap to return cached *gojq.Code pointer")
	}

	// Concurrent evaluation using the cached *gojq.Code must be race-free.
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		go func(idx int) {
			out, aerr := ApplyProbeMapWithVars(context.Background(), []byte(`{"x":42}`), expr, time.Unix(int64(idx), 0), "nucbox")
			if aerr != nil {
				errs <- aerr
				return
			}
			if !strings.Contains(string(out), `"v":42`) {
				errs <- errors.New("unexpected output: " + string(out))
				return
			}
			errs <- nil
		}(i)
	}
	for i := 0; i < 16; i++ {
		if aerr := <-errs; aerr != nil {
			t.Fatal(aerr)
		}
	}

	// Filling past maxCompiledMapCache evicts cleanly without exceeding the cap.
	for i := 0; i < maxCompiledMapCache+10; i++ {
		if _, ferr := compileProbeMap(fmt.Sprintf(".x + %d", i)); ferr != nil {
			t.Fatal(ferr)
		}
	}
	probeMapCacheMu.RLock()
	n := len(probeMapCache)
	probeMapCacheMu.RUnlock()
	if n > maxCompiledMapCache {
		t.Fatalf("cache size %d exceeded cap %d", n, maxCompiledMapCache)
	}
}

func TestApplyProbeMap_NDJSONStreamToCardV1(t *testing.T) {
	t.Parallel()
	// Simulates newline-delimited JSON output such as `docker ps --format '{{json .}}'` with CRLF & blank lines.
	ndjson := []byte("{\"Names\":\"api\",\"State\":\"running\",\"Image\":\"abacus:latest\"}\r\n\r\n{\"Names\":\"worker\",\"State\":\"exited\",\"Image\":\"worker:v2\"}\n")
	expr := `{
  schema: "abacus.card.v1",
  id: "containers-ndjson",
  title: "Containers",
  host: $host,
  collected_at: $now,
  blocks: [
    {type: "stat", label: "Total", value: (length | tostring)},
    {
      type: "table",
      columns: [{label: "Name"}, {label: "State"}],
      rows: [.[] | [.Names, .State]]
    }
  ]
}`
	fixedNow := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	mapped, err := ApplyProbeMapWithVars(context.Background(), ndjson, expr, fixedNow, "nucbox")
	if err != nil {
		t.Fatalf("ApplyProbeMapWithVars NDJSON failed: %v", err)
	}
	card, err := DecodeCard(mapped)
	if err != nil {
		t.Fatalf("DecodeCard failed: %v (json=%s)", err, string(mapped))
	}
	if card.ID != "containers-ndjson" || len(card.Blocks) != 2 || len(card.Blocks[1].Rows) != 2 || card.Blocks[1].Rows[0][0] != "api" {
		t.Fatalf("unexpected NDJSON card: %+v", card)
	}

	// Mixed invalid line still fails cleanly.
	if _, err := ApplyProbeMapWithVars(context.Background(), []byte("{\"a\":1}\nnot-json\n"), `.`, fixedNow, "nucbox"); err == nil {
		t.Fatal("expected error for malformed NDJSON line")
	}
}
