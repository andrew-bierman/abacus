package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// An account's rate limits, as a harness's own files (or cswap's account list) record them. A
// window the source does not carry stays nil (unknown, never 0% used); core checks the share range
// and marks old reads stale.

const (
	shortWindowMinutes = 5 * 60
	longWindowMinutes  = 7 * 24 * 60
	// maxQuotaFile bounds a file abacus does not own: the real one is a few hundred bytes.
	maxQuotaFile = 64 << 10
)

// QuotaWarnPct is the share of a usage window at which abacus shows a warning: 95% used (or any
// value above it) is nearly exhausted. It is independent of cswap's autoswitch threshold: a read at
// 95% warns even when autoswitching is off.
const QuotaWarnPct = 95

// QuotaWarnBadge is the short warning marker the TUI and CLI put beside a nearly-exhausted account.
const QuotaWarnBadge = "⚠95%+"

// QuotaPctWarns reports whether a window at pct has reached the warning threshold (>= 95%).
// Unknown (nil), NaN and negative shares never warn.
func QuotaPctWarns(pct *float64) bool {
	if pct == nil || math.IsNaN(*pct) {
		return false
	}
	return *pct >= QuotaWarnPct
}

// QuotaLimitWarns reports whether either window of a rate-limit read is at or above 95% used.
func QuotaLimitWarns(l core.RateLimit) bool {
	return QuotaPctWarns(l.FiveHourPct) || QuotaPctWarns(l.SevenDayPct)
}

type quotaWin struct {
	Pct     float64
	Resets  time.Time
	Minutes int64
}

type quotaRead struct {
	Short, Long *quotaWin
	Updated     time.Time
}

func (w *quotaWin) pct() *float64 {
	if w == nil {
		return nil
	}
	return &w.Pct
}

func (w *quotaWin) resets() string {
	if w == nil {
		return ""
	}
	return iso(w.Resets)
}

func (w *quotaWin) minutes() int64 {
	if w == nil {
		return 0
	}
	return w.Minutes
}

func (q quotaRead) limit(harness string) core.RateLimit {
	return core.RateLimit{
		Harness:     harness,
		FiveHourPct: q.Short.pct(), FiveHourResets: q.Short.resets(), ShortWindowMinutes: q.Short.minutes(),
		SevenDayPct: q.Long.pct(), SevenDayResets: q.Long.resets(), LongWindowMinutes: q.Long.minutes(),
		UpdatedAt: iso(q.Updated),
	}
}

func epochTime(sec int64) time.Time {
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

// ---- Codex: the rate_limits object of a token_count event ----

type codexWindow struct {
	UsedPercent *float64 `json:"used_percent"`
	Minutes     int64    `json:"window_minutes"`
	ResetsAt    int64    `json:"resets_at"`
}

type codexLimits struct {
	LimitID   string       `json:"limit_id"`
	Primary   *codexWindow `json:"primary"`
	Secondary *codexWindow `json:"secondary"`
}

// read folds the two slots by window length, not by position: on a free plan the primary slot holds
// a 30-day window. A model-specific allowance (a limit id other than the account's) is not the
// account's. A slot needs both a usage percentage and a positive duration to be classified.
func (l *codexLimits) read(timestamp string) (quotaRead, bool) {
	if l == nil || (l.LimitID != "" && l.LimitID != "codex") {
		return quotaRead{}, false
	}
	var q quotaRead
	if t, err := time.Parse(time.RFC3339Nano, timestamp); err == nil {
		q.Updated = t.UTC()
	}
	for _, w := range []*codexWindow{l.Primary, l.Secondary} {
		if w == nil || w.UsedPercent == nil || w.Minutes <= 0 {
			continue
		}
		win := &quotaWin{Pct: *w.UsedPercent, Resets: epochTime(w.ResetsAt), Minutes: w.Minutes}
		if w.Minutes <= shortWindowMinutes {
			q.Short = win
		} else {
			q.Long = win
		}
	}
	return q, q.Short != nil || q.Long != nil
}

// ---- Claude Code: the file a status-line hook writes ----

// claudeQuotaFile is where a Claude Code status-line hook that persists the rate limits Claude gives
// it writes them (Claude keeps them out of its session files). It exists only when such a hook is set
// up; the live monitor reads the same file. Nothing here creates it.
const claudeQuotaFile = "abtop-rate-limits.json"

type claudeWindow struct {
	Pct      *float64 `json:"used_percentage"`
	ResetsAt int64    `json:"resets_at"`
	Minutes  int64    `json:"window_minutes"`
}

func (w *claudeWindow) read(def int64) *quotaWin {
	if w == nil || w.Pct == nil {
		return nil
	}
	m := w.Minutes
	if m <= 0 {
		m = def
	}
	return &quotaWin{Pct: *w.Pct, Resets: epochTime(w.ResetsAt), Minutes: m}
}

func parseClaudeQuota(raw []byte) (quotaRead, bool) {
	var f struct {
		FiveHour  *claudeWindow `json:"five_hour"`
		SevenDay  *claudeWindow `json:"seven_day"`
		UpdatedAt int64         `json:"updated_at"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return quotaRead{}, false
	}
	q := quotaRead{Short: f.FiveHour.read(shortWindowMinutes), Long: f.SevenDay.read(longWindowMinutes), Updated: epochTime(f.UpdatedAt)}
	return q, q.Short != nil || q.Long != nil
}

func readClaudeQuota(fsys fs.FS, claudeDir string) (quotaRead, bool) {
	raw, err := readBounded(fsys, path.Join(claudeDir, claudeQuotaFile), maxQuotaFile)
	if err != nil {
		return quotaRead{}, false
	}
	return parseClaudeQuota(raw)
}

// ---- cswap: multi-account Claude usage - (delegates account state to cswap, never reimplements it) ----

// cswapBin locates the external cswap tool; ABACUS_CSWAP_BIN overrides PATH lookup.
func cswapBin() string {
	if b := strings.TrimSpace(os.Getenv("ABACUS_CSWAP_BIN")); b != "" {
		return b
	}
	return "cswap"
}

// CswapQuota reads every account cswap knows about and returns their usage as core.RateLimit
// entries, one per account (harness claude-code, Account set to the alias or email). A model-scoped
// allowance (usage.scoped such as "Fable") is not the account's whole allowance and is not drawn as
// one of the two account windows. When cswap is absent or fails, the error is returned for the
// caller to turn into a note; no quota line is invented.
func CswapQuota(ctx context.Context, bin string) ([]core.RateLimit, error) {
	if bin == "" {
		bin = cswapBin()
	}
	if _, err := exec.LookPath(bin); err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, "list", "--json")
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return ParseCswapQuota(raw)
}

type cswapWindow struct {
	Pct                   *float64 `json:"pct"`
	ResetsAt              string   `json:"resetsAt"`
	ExpectedPct           *float64 `json:"expectedPct"`
	AheadOfPace           *bool    `json:"aheadOfPace"`
	WillLastToReset       *bool    `json:"willLastToReset"`
	ProjectedExhaustionAt string   `json:"projectedExhaustionAt"`
}

type cswapUsage struct {
	FiveHour *cswapWindow `json:"fiveHour"`
	SevenDay *cswapWindow `json:"sevenDay"`
	// Scoped holds model-scoped allowances (e.g. Fable). They are deliberately not folded into the
	// account's two windows: a 100% scoped allowance is not a 100% account allowance.
	Scoped []json.RawMessage `json:"scoped"`
}

type cswapPlan struct {
	Label           string `json:"label"`
	PlanDisplayName string `json:"planDisplayName"`
	Tier            string `json:"tier"`
}

type cswapAccount struct {
	Number         int         `json:"number"`
	Email          string      `json:"email"`
	Alias          string      `json:"alias"`
	Active         bool        `json:"active"`
	Disabled       bool        `json:"disabled"`
	Usage          *cswapUsage `json:"usage"`
	Plan           cswapPlan   `json:"plan"`
	UsageFetchedAt string      `json:"usageFetchedAt"`
}

type cswapList struct {
	SchemaVersion int            `json:"schemaVersion"`
	Accounts      []cswapAccount `json:"accounts"`
}

func cswapAccountName(a cswapAccount) string {
	if s := strings.TrimSpace(a.Alias); s != "" {
		return s
	}
	return strings.TrimSpace(a.Email)
}

func cswapPlanName(p cswapPlan) string {
	for _, s := range []string{p.Label, p.PlanDisplayName, p.Tier} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

func cswapResets(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return iso(t)
	}
	return ""
}

func (w *cswapWindow) pct() *float64 {
	if w == nil {
		return nil
	}
	return w.Pct
}

func (w *cswapWindow) resets() string {
	if w == nil {
		return ""
	}
	return cswapResets(w.ResetsAt)
}

func (w *cswapWindow) expectedPct() *float64 {
	if w == nil {
		return nil
	}
	return w.ExpectedPct
}

func (w *cswapWindow) aheadOfPace() *bool {
	if w == nil {
		return nil
	}
	return w.AheadOfPace
}

func (w *cswapWindow) willLast() *bool {
	if w == nil {
		return nil
	}
	return w.WillLastToReset
}

func (w *cswapWindow) exhaustionAt() string {
	if w == nil {
		return ""
	}
	return cswapResets(w.ProjectedExhaustionAt)
}

// ParseCswapQuota parses `cswap list --json` (schemaVersion 1) into per-account rate-limit entries.
// Accounts without any usage window are omitted rather than shown as 0%. Disabled accounts are skipped.
func ParseCswapQuota(raw []byte) ([]core.RateLimit, error) {
	var list cswapList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	if list.SchemaVersion != 0 && list.SchemaVersion != 1 {
		return nil, fmt.Errorf("cswap list: unsupported schemaVersion %d", list.SchemaVersion)
	}
	var out []core.RateLimit
	for _, a := range list.Accounts {
		if a.Disabled {
			continue
		}
		usage := a.Usage
		if usage == nil || (usage.FiveHour.pct() == nil && usage.SevenDay.pct() == nil) {
			continue
		}
		account := cswapAccountName(a)
		if account == "" {
			account = "account"
		}
		updated := ""
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(a.UsageFetchedAt)); err == nil {
			updated = iso(t)
		}
		out = append(out, core.RateLimit{
			Harness:     core.HarnessClaude,
			Account:     account,
			Plan:        cswapPlanName(a.Plan),
			FiveHourPct: usage.FiveHour.pct(), FiveHourResets: usage.FiveHour.resets(),
			FiveHourExpectedPct: usage.FiveHour.expectedPct(), FiveHourAheadOfPace: usage.FiveHour.aheadOfPace(),
			FiveHourWillLast: usage.FiveHour.willLast(), FiveHourExhaustionAt: usage.FiveHour.exhaustionAt(),
			SevenDayPct: usage.SevenDay.pct(), SevenDayResets: usage.SevenDay.resets(),
			SevenDayExpectedPct: usage.SevenDay.expectedPct(), SevenDayAheadOfPace: usage.SevenDay.aheadOfPace(),
			SevenDayWillLast: usage.SevenDay.willLast(), SevenDayExhaustionAt: usage.SevenDay.exhaustionAt(),
			ShortWindowMinutes: shortWindowMinutes, LongWindowMinutes: longWindowMinutes,
			UpdatedAt: updated,
		})
	}
	return out, nil
}
