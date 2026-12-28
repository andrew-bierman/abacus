package probes

import (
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
