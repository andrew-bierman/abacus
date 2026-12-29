package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// FactoryCardStage is the normalized lifecycle or off-track stage of a Moving Cards
// transition. Mirrors `FactoryCardStage` in `apps/mac/Sources/AbacusKit/FactoryEventStream.swift`.
type FactoryCardStage string

const (
	// Canonical lifecycle: Backlog -> In progress -> PR -> Merged/Done.
	StageBacklog    FactoryCardStage = "backlog"
	StageInProgress FactoryCardStage = "in_progress"
	StagePR         FactoryCardStage = "pr"
	StageMergedDone FactoryCardStage = "merged_done"

	// Off-track stages.
	StageNeedsInput FactoryCardStage = "needs_input"
	StageBlocked    FactoryCardStage = "blocked"
	StageStalled    FactoryCardStage = "stalled"
	StageFailed     FactoryCardStage = "failed"
	StageCanceled   FactoryCardStage = "canceled"
)

// CanonicalFactoryStages lists the four canonical lifecycle stages in progression order.
var CanonicalFactoryStages = []FactoryCardStage{
	StageBacklog,
	StageInProgress,
	StagePR,
	StageMergedDone,
}

// OffTrackFactoryStages lists the five off-track stages.
var OffTrackFactoryStages = []FactoryCardStage{
	StageNeedsInput,
	StageBlocked,
	StageStalled,
	StageFailed,
	StageCanceled,
}

// Label returns the human-readable canonical stage label.
func (s FactoryCardStage) Label() string {
	switch s {
	case StageBacklog:
		return "Backlog"
	case StageInProgress:
		return "In progress"
	case StagePR:
		return "PR"
	case StageMergedDone:
		return "Merged/Done"
	case StageNeedsInput:
		return "Needs input"
	case StageBlocked:
		return "Blocked"
	case StageStalled:
		return "Stalled"
	case StageFailed:
		return "Failed"
	case StageCanceled:
		return "Canceled"
	default:
		return "Backlog"
	}
}

// IsOffTrack reports whether s is outside the canonical lifecycle.
func (s FactoryCardStage) IsOffTrack() bool {
	switch s {
	case StageNeedsInput, StageBlocked, StageStalled, StageFailed, StageCanceled:
		return true
	default:
		return false
	}
}

// NeedsYou reports whether s is a human-gated attention stage that should be pinned
// and emphasized at the top of the event stream.
func (s FactoryCardStage) NeedsYou() bool {
	switch s {
	case StageNeedsInput, StageBlocked, StageStalled, StageFailed:
		return true
	default:
		return false
	}
}

// NeedsYouPriority orders human-gated stages by urgency (matches core attentionPriority).
func (s FactoryCardStage) NeedsYouPriority() int {
	switch s {
	case StageNeedsInput:
		return 0
	case StageStalled:
		return 1
	case StageFailed:
		return 2
	case StageBlocked:
		return 3
	default:
		return 4
	}
}

// CanonicalIndex returns 0..3 for canonical lifecycle stages, or -1 for off-track stages.
func (s FactoryCardStage) CanonicalIndex() int {
	switch s {
	case StageBacklog:
		return 0
	case StageInProgress:
		return 1
	case StagePR:
		return 2
	case StageMergedDone:
		return 3
	default:
		return -1
	}
}

// DefaultTone returns the semantic tone for s when an event carries no stronger tone.
func (s FactoryCardStage) DefaultTone() core.Tone {
	switch s {
	case StageMergedDone:
		return core.ToneOK
	case StageNeedsInput, StageStalled, StageFailed:
		return core.ToneFail
	case StageBlocked:
		return core.ToneWarn
	case StageCanceled:
		return core.ToneMuted
	default:
		return core.ToneInfo
	}
}

// NormalizeFactoryStage maps an arbitrary stage label onto the canonical lifecycle
// (Backlog -> In progress -> PR -> Merged/Done) or an off-track stage.
// Keep this token/priority order identical to `FactoryCardStage.normalize(_:)` in Swift.
func NormalizeFactoryStage(raw string) FactoryCardStage {
	tokens, tokenSet, phrase := stageTokens(raw)
	if len(tokens) == 0 {
		return StageBacklog
	}

	if strings.Contains(phrase, "needs input") ||
		strings.Contains(phrase, "need input") ||
		strings.Contains(phrase, "needs human") ||
		strings.Contains(phrase, "needs you") ||
		strings.Contains(phrase, "waiting for input") ||
		strings.Contains(phrase, "human gate") ||
		strings.Contains(phrase, "user input") ||
		hasAnyToken(tokenSet, "approval", "approvals", "waiting", "attention", "escalated") {
		return StageNeedsInput
	}

	if hasAnyToken(tokenSet, "stalled", "stall", "stuck", "hung", "stale", "timeout") ||
		strings.Contains(phrase, "timed out") {
		return StageStalled
	}

	if hasAnyToken(tokenSet, "failed", "fail", "failure", "error", "errored", "crashed", "rejected", "broken") {
		return StageFailed
	}

	if hasAnyToken(tokenSet, "blocked", "block", "deferred", "paused") ||
		strings.Contains(phrase, "on hold") {
		return StageBlocked
	}

	if hasAnyToken(tokenSet, "canceled", "cancelled", "cancel", "aborted", "abort", "dropped", "skipped", "stopped", "interrupted", "wontfix") {
		return StageCanceled
	}

	if hasAnyToken(tokenSet, "merged", "done", "completed", "complete", "closed", "settled", "shipped", "resolved", "finished", "ok") {
		return StageMergedDone
	}

	if hasAnyToken(tokenSet, "pr", "review", "reviewing", "merge", "merging", "gating", "gate", "ci") ||
		strings.Contains(phrase, "pull request") {
		return StagePR
	}

	if strings.Contains(phrase, "in progress") ||
		hasAnyToken(tokenSet, "progress", "running", "active", "working", "doing", "started", "implementing", "implement", "building", "build", "coding", "executing") {
		return StageInProgress
	}

	if hasAnyToken(tokenSet, "backlog", "queued", "queue", "open", "todo", "ready", "pending", "triage", "new", "unstarted") ||
		strings.Contains(phrase, "to do") {
		return StageBacklog
	}

	return StageBacklog
}

func stageTokens(raw string) ([]string, map[string]bool, string) {
	cleaned := strings.ToLower(strings.TrimSpace(core.Sanitize(raw)))
	if cleaned == "" {
		return nil, nil, ""
	}
	var tokens []string
	tokenSet := make(map[string]bool)
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := cur.String()
		tokens = append(tokens, tok)
		tokenSet[tok] = true
		cur.Reset()
	}
	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			cur.WriteByte(c)
		} else {
			flush()
		}
	}
	flush()
	return tokens, tokenSet, strings.Join(tokens, " ")
}

func hasAnyToken(set map[string]bool, candidates ...string) bool {
	for _, c := range candidates {
		if set[c] {
			return true
		}
	}
	return false
}

// parseFactoryISO8601 parses an ISO-8601 / RFC3339 internet date-time string.
func parseFactoryISO8601(raw string) (time.Time, bool) {
	cleaned := strings.TrimSpace(core.Sanitize(raw))
	if cleaned == "" {
		return time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, cleaned)
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

// FormatFactoryRelativeTime formats an ISO-8601 `at` string relative to `now`
// (for example "5m ago", "just now", "1h 12m ago", "in 5m"). Non-date strings
// pass through sanitized and trimmed.
func FormatFactoryRelativeTime(raw string, now time.Time) string {
	cleaned := strings.TrimSpace(core.Sanitize(raw))
	if cleaned == "" {
		return ""
	}
	ts, ok := parseFactoryISO8601(cleaned)
	if !ok || now.IsZero() {
		return cleaned
	}
	gap := ts.Sub(now)
	absGap := gap
	if absGap < 0 {
		absGap = -absGap
	}
	if absGap < 10*time.Second {
		return "just now"
	}
	span := formatFactorySpan(int64(absGap / time.Second))
	if gap < 0 {
		return span + " ago"
	}
	return "in " + span
}

func formatFactorySpan(seconds int64) string {
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	m := seconds / 60
	if m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	h := m / 60
	if h < 48 {
		if m%60 == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, m%60)
	}
	return fmt.Sprintf("%dd", h/24)
}

// FactoryStreamFilter controls host/lane, free-text, and Needs You filtering on the event stream.
type FactoryStreamFilter struct {
	Host      string
	Query     string
	NeedsOnly bool
}

// IsActive reports whether any filter constraint is set.
func (f FactoryStreamFilter) IsActive() bool {
	return strings.TrimSpace(core.Sanitize(f.Host)) != "" ||
		strings.TrimSpace(core.Sanitize(f.Query)) != "" ||
		f.NeedsOnly
}

// FactoryStreamItem is one normalized, sanitized event in the Moving Cards / Event Stream.
type FactoryStreamItem struct {
	ID           string
	Title        string
	FromStage    FactoryCardStage
	ToStage      FactoryCardStage
	RawFromStage string
	RawToStage   string
	Host         string
	Detail       string
	RawAt        string
	RelativeAt   string
	Timestamp    time.Time
	HasTimestamp bool
	Tone         core.Tone
	NeedsYou     bool
	OffTrack     bool
	SourceIndex  int
}

// TransitionLabel formats the normalized stage transition (e.g. "In progress → PR",
// or "Backlog" when both ends normalize to the same stage).
func (it FactoryStreamItem) TransitionLabel(arrow string) string {
	if arrow == "" {
		arrow = "→"
	}
	if it.FromStage == it.ToStage {
		return it.ToStage.Label()
	}
	return fmt.Sprintf("%s %s %s", it.FromStage.Label(), arrow, it.ToStage.Label())
}

// DisplayTitle returns Title when present, otherwise ID.
func (it FactoryStreamItem) DisplayTitle() string {
	if it.Title != "" {
		return it.Title
	}
	return it.ID
}

// FactoryEventStream is the pure, filtered, ordered Moving Cards / Event Stream view model.
type FactoryEventStream struct {
	Items              []FactoryStreamItem
	Hosts              []string
	TotalCount         int
	NeedsYouCount      int
	TotalNeedsYouCount int
	StageCounts        map[FactoryCardStage]int
}

// CountFor returns the count of filtered stream items whose normalized ToStage equals stage.
func (s FactoryEventStream) CountFor(stage FactoryCardStage) int {
	if s.StageCounts == nil {
		return 0
	}
	return s.StageCounts[stage]
}

// NeedsYouItems returns the pinned human-gated prefix of Items.
func (s FactoryEventStream) NeedsYouItems() []FactoryStreamItem {
	if s.NeedsYouCount <= 0 || len(s.Items) == 0 {
		return nil
	}
	n := min(s.NeedsYouCount, len(s.Items))
	return s.Items[:n]
}

// LifecycleItems returns the non-Needs-You suffix of Items.
func (s FactoryEventStream) LifecycleItems() []FactoryStreamItem {
	if s.NeedsYouCount >= len(s.Items) {
		return nil
	}
	return s.Items[s.NeedsYouCount:]
}

// BuildFactoryEventStream normalizes, filters, orders, and summarizes events from snap.
// Pure function: zero I/O, deterministic output identical to AbacusKit FactoryEventStream.build.
func BuildFactoryEventStream(snap core.FactorySnapshot, filter FactoryStreamFilter, now time.Time) FactoryEventStream {
	extraHosts := make([]string, 0, len(snap.Lanes)+len(snap.OfflineHosts))
	for _, lane := range snap.Lanes {
		extraHosts = append(extraHosts, lane.Host)
	}
	extraHosts = append(extraHosts, snap.OfflineHosts...)
	return BuildFactoryEventStreamFromEvents(snap.Events, extraHosts, filter, now)
}

// BuildFactoryEventStreamFromEvents builds a FactoryEventStream directly from events and optional lane hosts.
func BuildFactoryEventStreamFromEvents(events []core.FactoryEvent, extraHosts []string, filter FactoryStreamFilter, now time.Time) FactoryEventStream {
	hosts := collectFactoryStreamHosts(events, extraHosts)
	hostNeedle := strings.ToLower(strings.TrimSpace(core.Sanitize(filter.Host)))
	queryTerms := strings.Fields(strings.ToLower(core.Sanitize(filter.Query)))

	stageCounts := make(map[FactoryCardStage]int, len(CanonicalFactoryStages)+len(OffTrackFactoryStages))
	items := make([]FactoryStreamItem, 0, len(events))
	totalNeedsYou := 0
	needsYouCount := 0

	for idx, ev := range events {
		id := strings.TrimSpace(core.Sanitize(ev.ID))
		title := strings.TrimSpace(core.Sanitize(ev.Title))
		rawFrom := strings.TrimSpace(core.Sanitize(ev.FromStage))
		rawTo := strings.TrimSpace(core.Sanitize(ev.ToStage))
		host := strings.TrimSpace(core.Sanitize(ev.Host))
		detail := strings.TrimSpace(core.Sanitize(ev.Detail))
		rawAt := strings.TrimSpace(core.Sanitize(ev.At))

		fromStage := NormalizeFactoryStage(rawFrom)
		toStage := NormalizeFactoryStage(rawTo)
		needsYou := toStage.NeedsYou()
		if needsYou {
			totalNeedsYou++
		}

		ts, hasTS := parseFactoryISO8601(rawAt)
		relAt := FormatFactoryRelativeTime(rawAt, now)
		tone := resolveFactoryStreamTone(ev.Tone, toStage)

		item := FactoryStreamItem{
			ID:           id,
			Title:        title,
			FromStage:    fromStage,
			ToStage:      toStage,
			RawFromStage: rawFrom,
			RawToStage:   rawTo,
			Host:         host,
			Detail:       detail,
			RawAt:        rawAt,
			RelativeAt:   relAt,
			Timestamp:    ts,
			HasTimestamp: hasTS,
			Tone:         tone,
			NeedsYou:     needsYou,
			OffTrack:     toStage.IsOffTrack(),
			SourceIndex:  idx,
		}

		if filter.NeedsOnly && !item.NeedsYou {
			continue
		}
		if hostNeedle != "" && strings.ToLower(item.Host) != hostNeedle {
			continue
		}
		if len(queryTerms) > 0 && !streamItemMatchesTerms(item, queryTerms) {
			continue
		}

		items = append(items, item)
		stageCounts[item.ToStage]++
		if item.NeedsYou {
			needsYouCount++
		}
	}

	sort.Slice(items, func(i, j int) bool {
		return streamItemLess(items[i], items[j])
	})

	return FactoryEventStream{
		Items:              items,
		Hosts:              hosts,
		TotalCount:         len(events),
		NeedsYouCount:      needsYouCount,
		TotalNeedsYouCount: totalNeedsYou,
		StageCounts:        stageCounts,
	}
}

func resolveFactoryStreamTone(raw core.Tone, toStage FactoryCardStage) core.Tone {
	valid := raw == core.ToneOK || raw == core.ToneInfo || raw == core.ToneWarn || raw == core.ToneFail || raw == core.ToneMuted
	if toStage.NeedsYou() {
		if raw == core.ToneFail || raw == core.ToneWarn {
			return raw
		}
		return toStage.DefaultTone()
	}
	if valid {
		return raw
	}
	return toStage.DefaultTone()
}

func collectFactoryStreamHosts(events []core.FactoryEvent, extraHosts []string) []string {
	seen := make(map[string]bool)
	hosts := make([]string, 0)
	add := func(raw string) {
		h := strings.TrimSpace(core.Sanitize(raw))
		if h == "" {
			return
		}
		low := strings.ToLower(h)
		if seen[low] {
			return
		}
		seen[low] = true
		hosts = append(hosts, h)
	}
	for _, h := range extraHosts {
		add(h)
	}
	for _, ev := range events {
		add(ev.Host)
	}
	sort.Slice(hosts, func(i, j int) bool {
		li, lj := strings.ToLower(hosts[i]), strings.ToLower(hosts[j])
		if li != lj {
			return li < lj
		}
		return hosts[i] < hosts[j]
	})
	return hosts
}

func streamItemMatchesTerms(it FactoryStreamItem, terms []string) bool {
	parts := []string{
		it.ID,
		it.Title,
		it.Host,
		it.FromStage.Label(),
		it.ToStage.Label(),
		it.RawFromStage,
		it.RawToStage,
		it.Detail,
		it.RelativeAt,
		it.RawAt,
	}
	if it.NeedsYou {
		parts = append(parts, "needs you")
	}
	hay := strings.ToLower(strings.Join(parts, " "))
	for _, term := range terms {
		if !strings.Contains(hay, term) {
			return false
		}
	}
	return true
}

func streamItemLess(a, b FactoryStreamItem) bool {
	if a.NeedsYou != b.NeedsYou {
		return a.NeedsYou
	}
	if a.NeedsYou {
		pa, pb := a.ToStage.NeedsYouPriority(), b.ToStage.NeedsYouPriority()
		if pa != pb {
			return pa < pb
		}
	}
	if a.HasTimestamp != b.HasTimestamp {
		return a.HasTimestamp
	}
	if a.HasTimestamp {
		ma, mb := a.Timestamp.UnixMilli(), b.Timestamp.UnixMilli()
		if ma != mb {
			return ma > mb
		}
	}
	return a.SourceIndex < b.SourceIndex
}

// renderFactoryStream renders the pure Moving Cards / Event Stream lines within innerW x innerH.
// When innerH <= 0, all lines are returned without vertical clipping.
func renderFactoryStream(th Theme, stream FactoryEventStream, filter FactoryStreamFilter, innerW, innerH int) []string {
	if innerW <= 0 {
		return nil
	}
	arrow := th.G("→")
	sep := " " + th.G("·") + " "

	// 1. Compact canonical lifecycle summary line.
	stageParts := make([]string, 0, len(CanonicalFactoryStages))
	for _, st := range CanonicalFactoryStages {
		stageParts = append(stageParts, fmt.Sprintf("%s %d", st.Label(), stream.CountFor(st)))
	}
	pipeline := th.Text(KindMuted, strings.Join(stageParts, " "+arrow+" "))
	if stream.NeedsYouCount > 0 {
		pipeline += "  " + th.Badge(KindFail, fmt.Sprintf("Needs You %d", stream.NeedsYouCount))
	}
	lines := []string{th.Trunc(pipeline, innerW)}

	// 2. Active filter summary when narrowed.
	if filter.IsActive() {
		var fparts []string
		if h := strings.TrimSpace(core.Sanitize(filter.Host)); h != "" {
			fparts = append(fparts, "host: @"+h)
		}
		if q := strings.TrimSpace(core.Sanitize(filter.Query)); q != "" {
			fparts = append(fparts, fmt.Sprintf("filter: %q", q))
		}
		if filter.NeedsOnly {
			fparts = append(fparts, "needs you only")
		}
		lines = append(lines, th.Text(KindAccent, th.Trunc(strings.Join(fparts, sep), innerW)))
	}

	// 3. Empty states.
	if len(stream.Items) == 0 {
		msg := "no recent card transitions"
		if stream.TotalCount > 0 {
			msg = "no card transitions match filter"
		}
		lines = append(lines, th.Text(KindMuted, th.Trunc(msg, innerW)))
		return clipFactoryStreamLines(th, lines, innerW, innerH)
	}

	// 4. Pinned Needs You section (human-gated events emphasized at top).
	needsYou := stream.NeedsYouItems()
	if len(needsYou) > 0 {
		hdr := fmt.Sprintf("%s %s", th.Badge(KindFail, "Needs You"), th.Text(KindMuted, fmt.Sprintf("(%d)", len(needsYou))))
		lines = append(lines, th.Trunc(hdr, innerW))
		for _, it := range needsYou {
			kind := toneKind(it.Tone)
			row := fmt.Sprintf("%s %s  %s",
				th.BoldText(kind, th.G("●")),
				th.BoldText(kind, it.ID),
				th.Text(kind, it.TransitionLabel(arrow)),
			)
			if it.Host != "" {
				row += "  " + th.Text(KindMuted, "@"+it.Host)
			}
			if it.RelativeAt != "" {
				row += "  " + th.Text(KindMuted, it.RelativeAt)
			}
			if it.Detail != "" {
				row += "  " + th.Text(KindMuted, it.Detail)
			}
			lines = append(lines, th.Trunc(row, innerW))
		}
	}

	// 5. Canonical lifecycle / timeline events below.
	lifecycle := stream.LifecycleItems()
	if len(lifecycle) > 0 {
		if len(needsYou) > 0 {
			lines = append(lines, th.Text(KindMuted, th.Trunc(fmt.Sprintf("Timeline (%d)", len(lifecycle)), innerW)))
		}
		for _, it := range lifecycle {
			row := fmt.Sprintf("%s  %s", it.ID, th.Text(toneKind(it.Tone), it.TransitionLabel(arrow)))
			if it.Host != "" {
				row += "  " + th.Text(KindMuted, "@"+it.Host)
			}
			if it.RelativeAt != "" {
				row += "  " + th.Text(KindMuted, it.RelativeAt)
			}
			if it.Title != "" {
				row += "  " + th.Text(KindMuted, it.Title)
			}
			lines = append(lines, th.Trunc(row, innerW))
		}
	}

	return clipFactoryStreamLines(th, lines, innerW, innerH)
}

func clipFactoryStreamLines(th Theme, lines []string, innerW, innerH int) []string {
	if innerH <= 0 || len(lines) <= innerH {
		return lines
	}
	if innerH == 1 {
		return lines[:1]
	}
	vis, _, hidden := windowMore(lines, 0, innerH, 0)
	if hidden > 0 {
		vis = append(vis, th.Trunc(th.moreMarker(hidden), innerW))
	}
	return vis
}
