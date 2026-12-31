// Package pace measures how work moves from Git history: what landed on the main line in the last
// seven days compared with the seven days before, how long changes took to land, how many were
// repairs or reverted, and whether plain-file limits are breached or the flow regressed.
//
// Everything is read-only and offline: git is run with fsmonitor, hooks, optional locks, external
// ssh and inherited GIT_* steering switched off. The package never writes to the repository.
package pace

import (
	"context"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// SchemaVersion is the version of Report's JSON shape.
const SchemaVersion = 1

// Days is the length of the sparkline and comparison window: seven days now against seven before.
const Days = 14

// WindowDays is one half of Days.
const WindowDays = 7

// DefaultLimitsFile is the plain-file thresholds file read from the repository root when no
// explicit limits file is chosen.
const DefaultLimitsFile = "limits.json"

// State is how one limit stands. The values match the watch vocabulary the report renders.
const (
	StateOK   = "ok"
	StateOver = "over"
	StateFew  = "few"
	StateNone = "none"
)

// Status is the overall report state.
const (
	StatusOK          = "ok"
	StatusAlert       = "alert"
	StatusUnavailable = "unavailable"
)

// Alert kinds for week-over-week regressions.
const (
	AlertShippedDrop        = "shipped_drop"
	AlertLeadTimeRegression = "lead_time_regression"
)

// Options chooses what to read. Zero values are usable: the current directory, automatic main
// branch detection, time.Now, the real PATH and read-only git.
type Options struct {
	Repo       string // repository directory; "" means "."
	Branch     string // ref to read; "" picks origin/HEAD, origin/main, origin/master, main, master, HEAD
	LimitsPath string // explicit limits file; "" uses <repo>/limits.json, else .openfactory.json watch
	Now        time.Time
	LookPath   func(string) (string, error) // nil means exec.LookPath
	Runner     core.Runner                  // nil means a bounded, scrubbed core.ExecRunner
}

// Week holds one seven-day window's counts.
type Week struct {
	Shipped   int      `json:"shipped"`
	PRs       int      `json:"prs"`
	Timed     int      `json:"timed"`
	Hours     *float64 `json:"hours"` // median commit-to-land hours; null when no change has a known start
	Repairs   int      `json:"repairs"`
	RepairPct *float64 `json:"repair_pct"` // share of shipped changes that were repairs; null when nothing shipped
	Reverts   int      `json:"reverts"`    // changes taken back on the main line
}

// Alert is one week-over-week regression.
type Alert struct {
	Kind    string  `json:"kind"`
	Metric  string  `json:"metric"`
	Message string  `json:"message"`
	Now     float64 `json:"now"`
	Before  float64 `json:"before"`
}

// LimitResult is one threshold from limits.json evaluated against this week's numbers.
type LimitResult struct {
	ID    string   `json:"id"`
	From  string   `json:"from"`
	Title string   `json:"title"`
	Min   *float64 `json:"min,omitempty"`
	Max   *float64 `json:"max,omitempty"`
	Unit  string   `json:"unit,omitempty"`
	Why   string   `json:"why,omitempty"`
	Value *float64 `json:"value"`
	State string   `json:"state"`
	Note  string   `json:"note,omitempty"`
	At    string   `json:"at,omitempty"`
}

// Report is the full JSON-ready result of Analyze and the input to the human and TUI renderers.
type Report struct {
	SchemaVersion int           `json:"schema_version"`
	Repo          string        `json:"repo"`
	Branch        string        `json:"branch,omitempty"`
	GeneratedAt   string        `json:"generated_at"`
	Available     bool          `json:"available"`
	Error         string        `json:"error,omitempty"`
	Last          string        `json:"last,omitempty"`
	Partial       bool          `json:"partial"`
	Days          []int         `json:"days"`
	Sparkline     string        `json:"sparkline"`
	Now           Week          `json:"now"`
	Before        Week          `json:"before"`
	Alerts        []Alert       `json:"alerts"`
	LimitsSource  string        `json:"limits_source,omitempty"`
	LimitsError   string        `json:"limits_error,omitempty"`
	Limits        []LimitResult `json:"limits"`
	Status        string        `json:"status"`
}

// Sparkline draws one tick per day for 0..8 relative to the busiest day: a dot for zero, a space
// for a missing day, and rising eighth-block bars for counts. It is meant for a terminal or TUI.
func Sparkline(days []int) string {
	eighths := []rune(" ▁▂▃▄▅▆▇█")
	most := 0
	for _, v := range days {
		if v > most {
			most = v
		}
	}
	var b strings.Builder
	// Each day renders as one rune (at most 3 bytes), so this avoids regrowth.
	b.Grow(len(days) * 4)
	for _, v := range days {
		if v < 0 {
			b.WriteRune(' ')
			continue
		}
		if v == 0 {
			b.WriteRune('·')
			continue
		}
		idx := int(math.Ceil(float64(v) / float64(most) * 8))
		if idx < 1 {
			idx = 1
		}
		if idx > 8 {
			idx = 8
		}
		b.WriteRune(eighths[idx])
	}
	return b.String()
}

// WithUnit formats a number with a limit's unit, rounding to one decimal like the limit screen.
func WithUnit(n float64, unit string) string {
	r := math.Round(n*10) / 10
	if unit == "%" {
		return fmt.Sprintf("%g%%", r)
	}
	if unit != "" {
		return fmt.Sprintf("%g %s", r, unit)
	}
	return fmt.Sprintf("%g", r)
}

// Evaluate compares a report's seven-day numbers with every limit in limits. A limit whose metric
// has no value is StateNone; one that cannot be judged because the history is partial is StateFew;
// a violated min or max is StateOver. Results are ordered worst first, then by id, for stable output.
func Evaluate(r Report, limits Limits) []LimitResult {
	out := make([]LimitResult, 0, len(limits))
	ids := make([]string, 0, len(limits))
	for id := range limits {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	at := r.GeneratedAt
	if at == "" {
		at = time.Now().UTC().Format(time.RFC3339)
	}
	for _, id := range ids {
		l := limits[id]
		if l.ID == "" {
			l.ID = id
		}
		res := LimitResult{ID: l.ID, From: l.From, Title: l.Title, Min: l.Min, Max: l.Max, Unit: l.Unit, Why: l.Why, At: at}
		var value *float64
		known := true
		enough := !r.Partial
		var noteOf string
		switch l.From {
		case FromShipped:
			value = numPtr(float64(r.Now.Shipped))
			noteOf = countNote(r.Now.Shipped)
		case FromRepairs:
			if r.Now.Shipped > 0 {
				value = numPtr(float64(r.Now.Repairs) / float64(r.Now.Shipped) * 100)
				noteOf = fmt.Sprintf("from %d of %d changes in 7 days", r.Now.Repairs, r.Now.Shipped)
			}
		case FromTakenBack:
			value = numPtr(float64(r.Now.Reverts))
			noteOf = fmt.Sprintf("from %d changes taken back in 7 days", r.Now.Reverts)
		case FromToLand:
			if r.Now.Hours != nil {
				value = numPtr(*r.Now.Hours)
				noteOf = fmt.Sprintf("from %d with a known start, of %d changes in 7 days", r.Now.Timed, r.Now.Shipped)
			}
		default:
			known = false
		}
		res.Value = value
		if !known || value == nil {
			res.State = StateNone
		} else if !enough {
			res.State = StateFew
		} else {
			v := *value
			switch {
			case l.Max != nil && v > *l.Max:
				res.State = StateOver
			case l.Min != nil && v < *l.Min:
				res.State = StateOver
			default:
				res.State = StateOK
			}
		}
		if res.State != StateNone {
			res.Note = noteOf
		}
		out = append(out, res)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := stateRank(out[i].State), stateRank(out[j].State)
		if ri != rj {
			return ri < rj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func stateRank(s string) int {
	switch s {
	case StateOver:
		return 0
	case StateFew:
		return 1
	case StateNone:
		return 2
	default:
		return 3
	}
}

func countNote(n int) string {
	if n == 1 {
		return "from 1 change in 7 days"
	}
	return fmt.Sprintf("from %d changes in 7 days", n)
}

func numPtr(v float64) *float64 { return &v }

// regressions returns the week-over-week alerts. A drop is only called when the week before had
// at least five changes and this week is below 60% of it; a slower median needs both weeks to have
// at least five changes, a rise of over 50% and at least two more hours. Partial history never alerts.
func regressions(r Report) []Alert {
	out := []Alert{}
	if r.Partial {
		return out
	}
	b, n := r.Before, r.Now
	if b.Shipped >= 5 && float64(n.Shipped) < float64(b.Shipped)*0.6 {
		out = append(out, Alert{
			Kind:   AlertShippedDrop,
			Metric: "shipped",
			Message: fmt.Sprintf("ships less: %d changes in 7 days, %d the week before",
				n.Shipped, b.Shipped),
			Now:    float64(n.Shipped),
			Before: float64(b.Shipped),
		})
	}
	if n.Hours != nil && b.Hours != nil && n.Shipped >= 5 && b.Shipped >= 5 &&
		*n.Hours > *b.Hours*1.5 && *n.Hours-*b.Hours >= 2 {
		out = append(out, Alert{
			Kind:    AlertLeadTimeRegression,
			Metric:  "hours",
			Message: "a change takes longer to land than the week before",
			Now:     *n.Hours,
			Before:  *b.Hours,
		})
	}
	return out
}

// Collect is Analyze without a caller-provided context, for CLI wiring.
func Collect(opts Options) (Report, error) {
	return Analyze(context.Background(), opts)
}

// RenderText writes the plain human summary with a trailing newline.
func RenderText(w io.Writer, r Report) error {
	_, err := io.WriteString(w, Render(r)+"\n")
	return err
}

// Render returns a plain, terminal-safe summary: no colour codes, bounded wording, and external
// text sanitized. A TUI can draw the structured Report itself or show RenderLines.
func Render(r Report) string { return strings.Join(RenderLines(r), "\n") }

// RenderLines is Render split into lines suitable for a TUI panel.
func RenderLines(r Report) []string {
	if !r.Available || r.Error != "" {
		lines := make([]string, 0, 3)
		lines = append(lines, "pace: "+core.Sanitize(r.Error))
		if r.Repo != "" {
			lines = append(lines, "  repo: "+core.Sanitize(r.Repo))
		}
		if r.LimitsError != "" {
			lines = append(lines, "  limits: "+core.Sanitize(r.LimitsError))
		}
		return lines
	}
	name := repoName(r.Repo)
	branch := core.Sanitize(r.Branch)
	// Pre-size for the fixed header/rows/sparkline plus the optional sections, so
	// the appends below do not regrow the slice. The cap is an upper bound only.
	capLines := 9 // header, blank, 5 rows, blank, sparkline line
	if r.Partial {
		capLines++
	}
	if r.LimitsError != "" {
		capLines += 2
	}
	if len(r.Limits) > 0 {
		capLines += 2 + 3*len(r.Limits) // blank, header, then line/note/why per limit
	}
	if len(r.Alerts) > 0 {
		capLines += 2 + len(r.Alerts) // blank, header, plus one line per alert
	}
	lines := make([]string, 0, capLines)
	lines = append(lines,
		fmt.Sprintf("%s on %s: the last 7 days and the 7 before", name, branch),
		"",
	)
	rows := [][4]string{
		{"Changes shipped", fmt.Sprint(r.Now.Shipped), fmt.Sprint(r.Before.Shipped), movedCount(r.Now.Shipped, r.Before.Shipped)},
		{"Pull requests", fmt.Sprint(r.Now.PRs), fmt.Sprint(r.Before.PRs), movedCount(r.Now.PRs, r.Before.PRs)},
		{"First commit to landed, typical", formatTime(r.Now.Hours), formatTime(r.Before.Hours), movedHours(r.Now.Hours, r.Before.Hours)},
		{"Share that were repairs", share(r.Now.Repairs, r.Now.Shipped), share(r.Before.Repairs, r.Before.Shipped), ""},
		{"Taken back (reverts)", fmt.Sprint(r.Now.Reverts), fmt.Sprint(r.Before.Reverts), ""},
	}
	for _, row := range rows {
		lines = append(lines, fmt.Sprintf("  %-33s%8s%10s  %s", row[0], row[1], row[2], row[3]))
	}
	minDay, maxDay := 0, 0
	for i, d := range r.Days {
		if i == 0 || d < minDay {
			minDay = d
		}
		if i == 0 || d > maxDay {
			maxDay = d
		}
	}
	lines = append(lines, "", fmt.Sprintf("  %s  shipped on each of %d days, %d to %d", r.Sparkline, Days, minDay, maxDay))
	if r.Partial {
		lines = append(lines, "  Only a part of the history is here, so the numbers are too low.")
	}
	if r.LimitsError != "" {
		lines = append(lines, "", "  limits could not be read: "+core.Sanitize(r.LimitsError))
	}
	if len(r.Limits) > 0 {
		off := 0
		for _, l := range r.Limits {
			if l.State != StateOK {
				off++
			}
		}
		head := fmt.Sprintf("  Limits (%s): ", sourceName(r.LimitsSource))
		if off == 0 {
			head += fmt.Sprintf("all %d numbers are within their limits", len(r.Limits))
		} else {
			head += fmt.Sprintf("%d of %d numbers need a look", off, len(r.Limits))
		}
		lines = append(lines, "", head)
		for _, l := range r.Limits {
			mark := "✓"
			switch l.State {
			case StateOver:
				mark = "✗"
			case StateFew, StateNone:
				mark = "?"
			}
			limit := "no limit"
			if l.Min != nil {
				limit = "at least " + WithUnit(*l.Min, l.Unit)
			}
			if l.Max != nil {
				limit = "at most " + WithUnit(*l.Max, l.Unit)
			}
			value := "not measured"
			if l.Value != nil {
				value = WithUnit(*l.Value, l.Unit)
			}
			line := fmt.Sprintf("  %s %s: %s  (%s)", mark, core.Sanitize(l.Title), value, limit)
			switch l.State {
			case StateOver:
				line += ", past its limit"
			case StateFew:
				line += ", from too few cases to count"
			}
			lines = append(lines, line)
			if l.Note != "" {
				lines = append(lines, "      "+core.Sanitize(l.Note))
			}
			if l.State != StateOK && l.Why != "" {
				lines = append(lines, "      Why it matters: "+core.Sanitize(l.Why))
			}
		}
	}
	if len(r.Alerts) > 0 {
		lines = append(lines, "", "  Alerts:")
		for _, a := range r.Alerts {
			lines = append(lines, "  ! "+core.Sanitize(a.Message))
		}
	}
	return lines
}

func repoName(repo string) string {
	clean := strings.TrimRight(repo, "/\\")
	if clean == "" {
		return "repository"
	}
	if i := strings.LastIndexAny(clean, "/\\"); i >= 0 {
		clean = clean[i+1:]
	}
	return core.Sanitize(clean)
}

func sourceName(path string) string {
	clean := strings.TrimRight(path, "/\\")
	if i := strings.LastIndexAny(clean, "/\\"); i >= 0 {
		clean = clean[i+1:]
	}
	if clean == "" {
		return "limits"
	}
	return core.Sanitize(clean)
}

func formatTime(h *float64) string {
	if h == nil {
		return "–"
	}
	v := *h
	switch {
	case v < 1:
		m := math.Round(v * 60)
		if m < 1 {
			m = 1
		}
		return fmt.Sprintf("%d min", int(m))
	case v < 48:
		return fmt.Sprintf("%g h", math.Round(v*10)/10)
	default:
		return fmt.Sprintf("%d days", int(math.Round(v/24)))
	}
}

func share(n, of int) string {
	if of == 0 {
		return "–"
	}
	return fmt.Sprintf("%d%%", int(math.Round(float64(n)/float64(of)*100)))
}

func movedCount(now, before int) string {
	if before == 0 {
		return ""
	}
	pct := int(math.Round((float64(now)/float64(before) - 1) * 100))
	if pct == 0 {
		return "="
	}
	if pct > 0 {
		return fmt.Sprintf("↑ %d%%", pct)
	}
	return fmt.Sprintf("↓ %d%%", -pct)
}

func movedHours(now, before *float64) string {
	if now == nil || before == nil || *before == 0 {
		return ""
	}
	pct := int(math.Round((*now / *before - 1) * 100))
	if pct == 0 {
		return "="
	}
	if pct > 0 {
		return fmt.Sprintf("↑ %d%%", pct)
	}
	return fmt.Sprintf("↓ %d%%", -pct)
}
