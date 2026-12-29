package probes

import (
	"testing"
	"time"
)

func TestQuotaToRateLimitsDerivesPaceWhenOmitted(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	// 5h window: 2.5h elapsed (50% expected), 75% used -> ahead of pace, will not last.
	resets5h := now.Add(150 * time.Minute).Format(time.RFC3339)
	used75 := 75.0
	// 7d window: 50% elapsed, 20% used -> behind pace, will last.
	resets7d := now.Add(84 * time.Hour).Format(time.RFC3339)
	used20 := 20.0

	p := QuotaPayload{
		Schema:      SchemaQuotaV1,
		Host:        "nucbox",
		CollectedAt: now.Format(time.RFC3339),
		Entries: []QuotaEntry{
			{
				Provider: "claude",
				Account:  "andrew",
				Windows: []QuotaWindow{
					{Name: "5h", WindowMinutes: 300, UsedPct: &used75, ResetsAt: resets5h},
					{Name: "7d", WindowMinutes: 10080, UsedPct: &used20, ResetsAt: resets7d},
				},
			},
		},
	}

	limits := QuotaToRateLimits(p, "", now)
	if len(limits) != 1 {
		t.Fatalf("len(limits) = %d, want 1", len(limits))
	}
	rl := limits[0]
	if rl.FiveHourExpectedPct == nil || *rl.FiveHourExpectedPct < 49.9 || *rl.FiveHourExpectedPct > 50.1 {
		t.Fatalf("FiveHourExpectedPct = %v, want ~50", rl.FiveHourExpectedPct)
	}
	if rl.FiveHourAheadOfPace == nil || !*rl.FiveHourAheadOfPace {
		t.Fatalf("FiveHourAheadOfPace = %v, want true", rl.FiveHourAheadOfPace)
	}
	if rl.FiveHourWillLast == nil || *rl.FiveHourWillLast {
		t.Fatalf("FiveHourWillLast = %v, want false", rl.FiveHourWillLast)
	}
	if rl.FiveHourExhaustionAt == "" {
		t.Fatal("expected FiveHourExhaustionAt to be populated")
	}
	if rl.SevenDayAheadOfPace == nil || *rl.SevenDayAheadOfPace {
		t.Fatalf("SevenDayAheadOfPace = %v, want false", rl.SevenDayAheadOfPace)
	}
	if rl.SevenDayWillLast == nil || !*rl.SevenDayWillLast {
		t.Fatalf("SevenDayWillLast = %v, want true", rl.SevenDayWillLast)
	}
}

func TestSpendToCardProducesValidCard(t *testing.T) {
	t.Parallel()
	c1, c2 := 4.50, 8.25
	budget := 20.0
	burn := 1.25
	tok1, tok2 := int64(45000), int64(120000)
	sp := SpendPayload{
		Schema:      SchemaSpendV1,
		Probe:       "ccusage",
		Host:        "macmini",
		Currency:    "USD",
		CollectedAt: "2026-12-28T23:55:00Z",
		Entries: []SpendEntry{
			{Provider: "claude", Model: "sonnet", Period: "2026-12-27", CostUSD: &c1, Tokens: &TokenUsage{Total: &tok1}},
			{Provider: "claude", Model: "opus", Period: "2026-12-28", CostUSD: &c2, BudgetUSD: &budget, BurnRateUSDPerHour: &burn, Tokens: &TokenUsage{Total: &tok2}},
		},
	}

	card := SpendToCard(sp, "fallback")
	if err := card.Validate(); err != nil {
		t.Fatalf("SpendToCard produced invalid card: %v", err)
	}
	if card.ID != "spend-ccusage" || card.Host != "macmini" {
		t.Fatalf("card metadata = (%q, %q)", card.ID, card.Host)
	}
	if len(card.Blocks) < 5 {
		t.Fatalf("expected Stat+Tokens+Progress+Sparkline+Table blocks, got %d", len(card.Blocks))
	}
}
