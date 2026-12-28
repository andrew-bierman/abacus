package tui

import (
	"strings"

	"github.com/andrew-bierman/abacus/internal/agents"
	"github.com/andrew-bierman/abacus/internal/core"
)

// quotaBarWidth is the cell count of a usage window gauge (5h and weekly bars).
const quotaBarWidth = 8

// quotaGauge draws a usage window like the context gauge but at the quota warning threshold: at or
// above 95% the fill is a warning (and a full/over-limit window a failure), untouched otherwise.
func quotaGauge(th Theme, pct *float64, w int) string {
	if w < 1 {
		return ""
	}
	if pct == nil {
		return th.Text(KindMuted, strings.Repeat(th.G("·"), w))
	}
	filled := int(*pct/100*float64(w) + 0.5)
	filled = max(0, min(w, filled))
	kind := KindOK
	switch {
	case *pct >= 100:
		kind = KindFail
	case agents.QuotaPctWarns(pct):
		kind = KindWarn
	case *pct >= 75:
		kind = KindWarn
	}
	return th.Text(kind, strings.Repeat(th.G("▰"), filled)) + th.Text(KindMuted, strings.Repeat(th.G("▱"), w-filled))
}

// quotaTitle is the header of one rate-limit line: harness title plus the account when known, so two
// accounts of one harness are distinct rows.
func quotaTitle(l core.RateLimit) string {
	title := core.HarnessTitle(l.Harness)
	if l.Account != "" {
		title += " " + l.Account
	}
	if l.Plan != "" {
		title += " (" + l.Plan + ")"
	}
	return san(title)
}

// quotaWarnBadge returns the warning marker for an account at or above 95% on either window, or "".
func quotaWarnBadge(th Theme, l core.RateLimit) string {
	if !agents.QuotaLimitWarns(l) {
		return ""
	}
	return th.Text(KindWarn, agents.QuotaWarnBadge)
}
