package probes

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	defaultShortWindowMinutes = 5 * 60
	defaultLongWindowMinutes  = 7 * 24 * 60
)

// QuotaToRateLimits converts an abacus.quota.v1 payload into sanitized
// core.RateLimit entries suitable for Abacus's TUI, CLI, and native Mac views.
// Near and far windows are selected by ascending window duration (with common
// "5h"/"short" and "7d"/"long" names recognized when window_minutes is omitted).
// Entries with no usable percentage measurements are skipped cleanly.
func QuotaToRateLimits(p QuotaPayload, fallbackHost string, now time.Time) []core.RateLimit {
	if len(p.Entries) == 0 {
		return nil
	}
	payloadHost := strings.TrimSpace(core.Sanitize(p.Host))
	if payloadHost == "" {
		payloadHost = strings.TrimSpace(core.Sanitize(fallbackHost))
	}
	out := make([]core.RateLimit, 0, len(p.Entries))
	for _, e := range p.Entries {
		shortW, longW := pickNearFarWindows(e.Windows)
		if shortW == nil && longW == nil {
			continue
		}
		host := strings.TrimSpace(core.Sanitize(e.Host))
		if host == "" {
			host = payloadHost
		}
		updated := normalizeTS(e.UpdatedAt)
		if updated == "" {
			updated = normalizeTS(p.CollectedAt)
		}
		rl := core.RateLimit{
			Harness:    strings.TrimSpace(core.Sanitize(e.Provider)),
			Account:    strings.TrimSpace(core.Sanitize(e.Account)),
			Plan:       strings.TrimSpace(core.Sanitize(e.Plan)),
			SourceHost: host,
			UpdatedAt:  updated,
			Stale:      p.Stale || (!now.IsZero() && core.RateLimitStale(updated, now)),
		}
		if shortW != nil {
			rl.FiveHourPct = shortW.EffectiveUsedPct()
			rl.FiveHourResets = normalizeTS(shortW.ResetsAt)
			rl.ShortWindowMinutes = inferredMinutes(*shortW, defaultShortWindowMinutes)
			if shortW.Pace != nil {
				rl.FiveHourExpectedPct = copyFloatPtr(shortW.Pace.ExpectedPct)
				rl.FiveHourAheadOfPace = copyBoolPtr(shortW.Pace.AheadOfPace)
				rl.FiveHourWillLast = copyBoolPtr(shortW.Pace.WillLastToReset)
				rl.FiveHourExhaustionAt = normalizeTS(shortW.Pace.ProjectedExhaustionAt)
			} else {
				rl.FiveHourExpectedPct, rl.FiveHourAheadOfPace, rl.FiveHourWillLast, rl.FiveHourExhaustionAt =
					deriveWindowPace(rl.FiveHourPct, rl.FiveHourResets, rl.ShortWindowMinutes, now)
			}
		}
		if longW != nil {
			rl.SevenDayPct = longW.EffectiveUsedPct()
			rl.SevenDayResets = normalizeTS(longW.ResetsAt)
			rl.LongWindowMinutes = inferredMinutes(*longW, defaultLongWindowMinutes)
			if longW.Pace != nil {
				rl.SevenDayExpectedPct = copyFloatPtr(longW.Pace.ExpectedPct)
				rl.SevenDayAheadOfPace = copyBoolPtr(longW.Pace.AheadOfPace)
				rl.SevenDayWillLast = copyBoolPtr(longW.Pace.WillLastToReset)
				rl.SevenDayExhaustionAt = normalizeTS(longW.Pace.ProjectedExhaustionAt)
			} else {
				rl.SevenDayExpectedPct, rl.SevenDayAheadOfPace, rl.SevenDayWillLast, rl.SevenDayExhaustionAt =
					deriveWindowPace(rl.SevenDayPct, rl.SevenDayResets, rl.LongWindowMinutes, now)
			}
		}
		out = append(out, rl)
	}
	return out
}

func pickNearFarWindows(windows []QuotaWindow) (near, far *QuotaWindow) {
	type ranked struct {
		w     QuotaWindow
		mins  int64
		order int
	}
	var usable []ranked
	for i, w := range windows {
		if w.EffectiveUsedPct() == nil {
			continue
		}
		usable = append(usable, ranked{w: w, mins: inferredMinutes(w, 0), order: i})
	}
	if len(usable) == 0 {
		return nil, nil
	}
	if len(usable) == 1 {
		only := usable[0]
		if only.mins >= 24*60 || isLongWindowName(only.w.Name) {
			return nil, &only.w
		}
		return &only.w, nil
	}
	sort.SliceStable(usable, func(i, j int) bool {
		mi, mj := usable[i].mins, usable[j].mins
		if mi > 0 && mj > 0 && mi != mj {
			return mi < mj
		}
		if (mi > 0) != (mj > 0) {
			return mi > 0
		}
		return usable[i].order < usable[j].order
	})
	first := usable[0].w
	last := usable[len(usable)-1].w
	return &first, &last
}

func inferredMinutes(w QuotaWindow, fallback int64) int64 {
	if w.WindowMinutes > 0 {
		return w.WindowMinutes
	}
	switch strings.ToLower(strings.TrimSpace(w.Name)) {
	case "5h", "5hr", "short", "session":
		return defaultShortWindowMinutes
	case "daily", "day", "24h", "1d":
		return 24 * 60
	case "7d", "weekly", "week", "long":
		return defaultLongWindowMinutes
	case "30d", "monthly", "month":
		return 30 * 24 * 60
	default:
		return fallback
	}
}

func isLongWindowName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "7d", "weekly", "week", "long", "30d", "monthly", "month", "daily", "day", "24h", "1d":
		return true
	default:
		return false
	}
}

func normalizeTS(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func copyFloatPtr(p *float64) *float64 {
	if p == nil || !isValidNonNeg(*p) {
		return nil
	}
	v := *p
	return &v
}

func copyBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// deriveWindowPace computes linear pace projections when a probe omits explicit Pace fields.
func deriveWindowPace(usedPct *float64, resetsAt string, windowMins int64, now time.Time) (expected *float64, ahead *bool, willLast *bool, exhaustionAt string) {
	if usedPct == nil || resetsAt == "" || windowMins <= 0 || now.IsZero() {
		return nil, nil, nil, ""
	}
	resetTime, err := time.Parse(time.RFC3339, resetsAt)
	if err != nil {
		return nil, nil, nil, ""
	}
	remaining := resetTime.Sub(now)
	windowDur := time.Duration(windowMins) * time.Minute
	if remaining <= 0 || remaining >= windowDur {
		return nil, nil, nil, ""
	}
	elapsed := windowDur - remaining
	expPct := math.Max(0, math.Min(100, (elapsed.Seconds()/windowDur.Seconds())*100))
	expected = &expPct

	isAhead := *usedPct > expPct
	ahead = &isAhead

	if *usedPct <= 0 {
		lasts := true
		return expected, ahead, &lasts, ""
	}
	ratePerSec := *usedPct / elapsed.Seconds()
	projectedTotal := ratePerSec * windowDur.Seconds()
	lasts := projectedTotal <= 100.0
	willLast = &lasts

	if !lasts {
		secsToFull := (100.0 - *usedPct) / ratePerSec
		if secsToFull > 0 && secsToFull < 365*24*3600 {
			exTime := now.UTC().Add(time.Duration(secsToFull * float64(time.Second)))
			exhaustionAt = exTime.Format(time.RFC3339)
		}
	}
	return expected, ahead, willLast, exhaustionAt
}

// SpendToCard converts an abacus.spend.v1 payload into a validated abacus.card.v1 card.
func SpendToCard(p SpendPayload, fallbackHost string) CardPayload {
	host := strings.TrimSpace(core.Sanitize(p.Host))
	if host == "" {
		host = strings.TrimSpace(core.Sanitize(fallbackHost))
	}
	currency := strings.TrimSpace(core.Sanitize(p.Currency))
	if currency == "" {
		currency = "USD"
	}
	probeName := strings.TrimSpace(core.Sanitize(p.Probe))
	id := "spend"
	if probeName != "" {
		id = "spend-" + probeName
	}

	var totalCost float64
	var totalTokens int64
	var hasTokens bool
	var budgetUSD float64
	var burnRate float64
	var series []float64
	var rows [][]string

	for _, e := range p.Entries {
		var cost float64
		if e.CostUSD != nil && isValidNonNeg(*e.CostUSD) {
			cost = *e.CostUSD
		} else if e.Amount != nil && isValidNonNeg(*e.Amount) {
			cost = *e.Amount
		}
		totalCost += cost
		series = append(series, cost)

		if e.BudgetUSD != nil && isValidNonNeg(*e.BudgetUSD) && *e.BudgetUSD > budgetUSD {
			budgetUSD = *e.BudgetUSD
		}
		if e.BurnRateUSDPerHour != nil && isValidNonNeg(*e.BurnRateUSDPerHour) {
			burnRate += *e.BurnRateUSDPerHour
		}

		tokStr := "-"
		if e.Tokens != nil && e.Tokens.Total != nil && *e.Tokens.Total >= 0 {
			totalTokens += *e.Tokens.Total
			hasTokens = true
			tokStr = formatCompactTokens(*e.Tokens.Total)
		}

		label := strings.TrimSpace(core.Sanitize(e.Provider))
		if e.Model != "" {
			label += " / " + strings.TrimSpace(core.Sanitize(e.Model))
		}
		rows = append(rows, []string{
			strings.TrimSpace(core.Sanitize(e.Period)),
			label,
			fmt.Sprintf("$%.2f", cost),
			tokStr,
		})
	}

	if p.Totals != nil {
		if p.Totals.CostUSD != nil && isValidNonNeg(*p.Totals.CostUSD) {
			totalCost = *p.Totals.CostUSD
		}
		if p.Totals.BudgetUSD != nil && isValidNonNeg(*p.Totals.BudgetUSD) {
			budgetUSD = *p.Totals.BudgetUSD
		}
		if p.Totals.BurnRateUSDPerHour != nil && isValidNonNeg(*p.Totals.BurnRateUSDPerHour) {
			burnRate = *p.Totals.BurnRateUSDPerHour
		}
		if p.Totals.Tokens != nil && p.Totals.Tokens.Total != nil && *p.Totals.Tokens.Total >= 0 {
			totalTokens = *p.Totals.Tokens.Total
			hasTokens = true
		}
	}

	var blocks []CardBlock
	costHint := ""
	if burnRate > 0 {
		costHint = fmt.Sprintf("$%.2f/hr", burnRate)
	}
	blocks = append(blocks, CardBlock{
		Type:  BlockStat,
		Label: "Total Spend",
		Value: fmt.Sprintf("$%.2f", totalCost),
		Unit:  currency,
		Hint:  costHint,
		Tone:  "info",
	})
	if hasTokens {
		blocks = append(blocks, CardBlock{
			Type:  BlockStat,
			Label: "Tokens",
			Value: formatCompactTokens(totalTokens),
			Tone:  "neutral",
		})
	}
	if budgetUSD > 0 {
		pct := (totalCost / budgetUSD) * 100
		tone := "ok"
		if pct >= 95 {
			tone = "error"
		} else if pct >= 75 {
			tone = "warn"
		}
		maxVal := 100.0
		blocks = append(blocks, CardBlock{
			Type:     BlockProgress,
			Label:    "Budget",
			Progress: &pct,
			Max:      &maxVal,
			Display:  fmt.Sprintf("$%.2f / $%.2f", totalCost, budgetUSD),
			Tone:     tone,
		})
	}
	if len(series) >= 2 {
		blocks = append(blocks, CardBlock{
			Type:   BlockSparkline,
			Label:  "Trend",
			Values: series,
			Unit:   " " + currency,
			Tone:   "info",
		})
	}
	if len(rows) > 0 {
		if len(rows) > 8 {
			rows = rows[len(rows)-8:]
		}
		blocks = append(blocks, CardBlock{
			Type: BlockTable,
			Columns: []TableColumn{
				{Key: "period", Label: "Period", Align: AlignLeft},
				{Key: "source", Label: "Source", Align: AlignLeft},
				{Key: "cost", Label: "Cost", Align: AlignRight},
				{Key: "tokens", Label: "Tokens", Align: AlignRight},
			},
			Rows: rows,
		})
	}

	collected := p.CollectedAt
	if collected == "" {
		collected = time.Now().UTC().Format(time.RFC3339)
	}
	return CardPayload{
		Schema:      SchemaCardV1,
		ID:          id,
		Title:       "AI Spend",
		Subtitle:    probeName,
		Icon:        "dollarsign.circle",
		Tone:        "info",
		Probe:       probeName,
		Source:      p.Source,
		Host:        host,
		CollectedAt: collected,
		TTLSeconds:  p.TTLSeconds,
		Stale:       p.Stale,
		Error:       p.Error,
		Blocks:      blocks,
		Actions: []CardAction{
			{Kind: ActionRefresh, Label: "Refresh", Target: id},
		},
	}
}

func formatCompactTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}
