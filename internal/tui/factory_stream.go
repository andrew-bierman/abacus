package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// FactoryStreamStage identifies a normalized stage along the Factory card lifecycle
// (Backlog -> In progress -> PR -> Merged/Done) or an off-track human-gated/failure state.
type FactoryStreamStage string

const (
	StageBacklog    FactoryStreamStage = "backlog"
	StageInProgress FactoryStreamStage = "in_progress"
	StagePR         FactoryStreamStage = "pr"
	StageMergedDone FactoryStreamStage = "done"

	StageNeedsInput FactoryStreamStage = "needs_input"
	StageBlocked    FactoryStreamStage = "blocked"
	StageStalled    FactoryStreamStage = "stalled"
	StageFailed     FactoryStreamStage = "failed"
	StageCanceled   FactoryStreamStage = "canceled"
	StageUnknown    FactoryStreamStage = "unknown"
)

// FactoryPipelineStages lists the four primary lifecycle stages in order.
var FactoryPipelineStages = []FactoryStreamStage{
	StageBacklog,
	StageInProgress,
	StagePR,
	StageMergedDone,
}

// NormalizeFactoryStage maps raw stage labels from queues, runs, tasks, and history
// onto a canonical FactoryStreamStage.
func NormalizeFactoryStage(raw string) FactoryStreamStage {
	clean := strings.ToLower(strings.TrimSpace(san(raw)))
	switch clean {
	case "backlog", "queued", "queue", "open", "pending", "ready", "todo":
		return StageBacklog
	case "in progress", "in_progress", "in-progress", "active", "running", "working", "building", "build":
		return StageInProgress
	case "pr", "pr/review", "pr-review", "review", "in review", "in_review", "merge", "merging":
		return StagePR
	case "merged/done", "merged", "done", "completed", "complete", "closed", "settled", "ok":
		return StageMergedDone
	case "needs input", "needs-input", "needs_input", "needs you", "needs-you", "needs_you", "waiting", "approval", "human":
		return StageNeedsInput
	case "blocked", "deferred", "paused", "quota":
		return StageBlocked
	case "stalled", "stuck", "hung", "timeout":
		return StageStalled
	case "failed", "fail", "error", "errored", "crashed":
		return StageFailed
	case "canceled", "cancelled", "aborted", "skipped":
		return StageCanceled
	default:
		if strings.Contains(clean, "needs input") || strings.Contains(clean, "needs-input") || strings.Contains(clean, "needs you") {
			return StageNeedsInput
		}
		if strings.Contains(clean, "stall") {
			return StageStalled
		}
		if strings.Contains(clean, "block") {
			return StageBlocked
		}
		if strings.Contains(clean, "fail") || strings.Contains(clean, "error") {
			return StageFailed
		}
		if strings.Contains(clean, "pr") || strings.Contains(clean, "review") || strings.Contains(clean, "merge") {
			if strings.Contains(clean, "merged") {
				return StageMergedDone
			}
			return StagePR
		}
		return StageUnknown
	}
}

// Label returns the human-readable display name for a canonical stage.
func (s FactoryStreamStage) Label() string {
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
		return "Unknown"
	}
}

// IsPipeline reports whether s is one of the four primary lifecycle stages.
func (s FactoryStreamStage) IsPipeline() bool {
	return s.PipelineIndex() >= 0
}

// PipelineIndex returns 0..3 for Backlog..Merged/Done, or -1 for off-track/unknown stages.
func (s FactoryStreamStage) PipelineIndex() int {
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

// IsNeedsYou reports whether the stage requires human attention or intervention.
func (s FactoryStreamStage) IsNeedsYou() bool {
	switch s {
	case StageNeedsInput, StageBlocked, StageStalled, StageFailed:
		return true
	default:
		return false
	}
}

// Glyph returns a Unicode indicator glyph (mapped through Theme.G for ASCII terminals).
func (s FactoryStreamStage) Glyph() string {
	switch s {
	case StageBacklog:
		return "○"
	case StageInProgress:
		return "◐"
	case StagePR:
		return "◆"
	case StageMergedDone:
		return "■"
	case StageNeedsInput, StageStalled, StageFailed:
		return "⊘"
	case StageBlocked:
		return "●"
	case StageCanceled:
		return "◌"
	default:
		return "•"
	}
}

// DefaultKind maps the stage to a semantic Theme color role.
func (s FactoryStreamStage) DefaultKind() Kind {
	switch s {
	case StageBacklog:
		return KindMuted
	case StageInProgress, StagePR:
		return KindAccent
	case StageMergedDone:
		return KindOK
	case StageNeedsInput, StageStalled, StageFailed:
		return KindFail
	case StageBlocked:
		return KindWarn
	default:
		return KindMuted
	}
}

// FactoryStreamFilter constrains which moving-card transitions are shown and how they sort.
type FactoryStreamFilter struct {
	Host               string
	Stage              FactoryStreamStage
	NeedsYouOnly       bool
	Query              string
	DisablePinNeedsYou bool
}

// IsActive reports whether any narrowing filter (host, stage, attention-only, or text query) is set.
func (f FactoryStreamFilter) IsActive() bool {
	return strings.TrimSpace(f.Host) != "" ||
		f.Stage != "" ||
		f.NeedsYouOnly ||
		strings.TrimSpace(f.Query) != ""
}

// FactoryStreamEntry is a normalized, sanitized event row ready for TUI rendering and filtering.
type FactoryStreamEntry struct {
	Event           core.FactoryEvent
	ID              string
	Title           string
	FromStage       FactoryStreamStage
	ToStage         FactoryStreamStage
	FromLabel       string
	ToLabel         string
	Host            string
	Detail          string
	AttentionReason string
	NeedsYou        bool
	Urgency         int
	RawAt           string
	RelativeTime    string
	AgeSeconds      int64
	HasAge          bool
	Tone            core.Tone
	SourceIndex     int
}

// DisplayDetail returns the most helpful secondary note for an entry.
func (e FactoryStreamEntry) DisplayDetail() string {
	switch {
	case e.AttentionReason != "" && e.Detail != "" && !strings.EqualFold(e.AttentionReason, e.Detail):
		return e.AttentionReason + " · " + e.Detail
	case e.AttentionReason != "":
		return e.AttentionReason
	default:
		return e.Detail
	}
}

// FactoryStreamCounts summarizes lifecycle stage distribution across the stream.
type FactoryStreamCounts struct {
	Total      int
	Filtered   int
	NeedsYou   int
	Backlog    int
	InProgress int
	PR         int
	MergedDone int
	OffTrack   int
}

// CountFor returns the count for a canonical pipeline stage or Needs You bucket.
func (c FactoryStreamCounts) CountFor(stage FactoryStreamStage) int {
	switch stage {
	case StageBacklog:
		return c.Backlog
	case StageInProgress:
		return c.InProgress
	case StagePR:
		return c.PR
	case StageMergedDone:
		return c.MergedDone
	default:
		return c.OffTrack
	}
}

// FactoryEventStream manages normalized Factory card transitions, host/stage/attention
// filtering, Needs You prioritization, relative timestamps, selection, and rendering.
type FactoryEventStream struct {
	all     []FactoryStreamEntry
	entries []FactoryStreamEntry
	hosts   []string
	filter  FactoryStreamFilter
	counts  FactoryStreamCounts
	now     time.Time
	cursor  int
	top     int
}

// NewFactoryEventStream builds a stream from a FactorySnapshot at instant now.
func NewFactoryEventStream(snap core.FactorySnapshot, now time.Time) *FactoryEventStream {
	laneHosts := make([]string, 0, len(snap.Lanes))
	for _, lane := range snap.Lanes {
		laneHosts = append(laneHosts, lane.Host)
	}
	return NewFactoryEventStreamFromEvents(snap.Events, snap.Attention, laneHosts, now)
}

// NewFactoryEventStreamFromEvents builds a stream from raw events, optional attention items,
// and known host lanes.
func NewFactoryEventStreamFromEvents(
	events []core.FactoryEvent,
	attention []core.FactoryAttentionItem,
	laneHosts []string,
	now time.Time,
) *FactoryEventStream {
	if now.IsZero() {
		now = nowFn()
	}

	attnByID := make(map[string]core.FactoryAttentionItem, len(attention))
	for _, a := range attention {
		key := strings.ToLower(strings.TrimSpace(san(a.ID)))
		if key == "" {
			continue
		}
		if prev, exists := attnByID[key]; !exists || streamAttentionRank(a.Kind) < streamAttentionRank(prev.Kind) {
			attnByID[key] = a
		}
	}

	hostSet := make(map[string]string)
	addHost := func(raw string) string {
		clean := strings.TrimSpace(san(raw))
		if clean == "" {
			return ""
		}
		low := strings.ToLower(clean)
		if existing, ok := hostSet[low]; ok {
			return existing
		}
		hostSet[low] = clean
		return clean
	}
	for _, h := range laneHosts {
		addHost(h)
	}

	all := make([]FactoryStreamEntry, 0, len(events))
	for i, ev := range events {
		id := strings.TrimSpace(san(ev.ID))
		title := strings.TrimSpace(san(ev.Title))
		rawFrom := strings.TrimSpace(san(ev.FromStage))
		rawTo := strings.TrimSpace(san(ev.ToStage))
		fromStage := NormalizeFactoryStage(rawFrom)
		toStage := NormalizeFactoryStage(rawTo)

		fromLabel := fromStage.Label()
		if fromStage == StageUnknown && rawFrom != "" {
			fromLabel = rawFrom
		}
		toLabel := toStage.Label()
		if toStage == StageUnknown && rawTo != "" {
			toLabel = rawTo
		}

		host := addHost(ev.Host)
		detail := strings.TrimSpace(san(ev.Detail))
		rawAt := strings.TrimSpace(san(ev.At))

		var attnReason string
		linkedAttn := false
		if id != "" {
			if a, ok := attnByID[strings.ToLower(id)]; ok {
				linkedAttn = true
				attnReason = strings.TrimSpace(san(a.Reason))
				if host == "" {
					host = addHost(a.Host)
				}
				if rawAt == "" {
					rawAt = strings.TrimSpace(san(a.Since))
				}
			}
		}

		relTime, ageSec, hasAge := FormatRelativeTimestamp(rawAt, now)
		needsYou := toStage.IsNeedsYou() || ev.Tone == core.ToneFail || ev.Tone == core.ToneWarn || linkedAttn
		urgency := entryUrgency(toStage, ev.Tone, linkedAttn)

		tone := ev.Tone
		if tone == "" {
			tone = defaultToneForStage(toStage)
		}

		all = append(all, FactoryStreamEntry{
			Event:           ev,
			ID:              id,
			Title:           title,
			FromStage:       fromStage,
			ToStage:         toStage,
			FromLabel:       fromLabel,
			ToLabel:         toLabel,
			Host:            host,
			Detail:          detail,
			AttentionReason: attnReason,
			NeedsYou:        needsYou,
			Urgency:         urgency,
			RawAt:           rawAt,
			RelativeTime:    relTime,
			AgeSeconds:      ageSec,
			HasAge:          hasAge,
			Tone:            tone,
			SourceIndex:     i,
		})
	}

	hosts := make([]string, 0, len(hostSet))
	for _, h := range hostSet {
		hosts = append(hosts, h)
	}
	sort.Slice(hosts, func(i, j int) bool {
		li, lj := strings.ToLower(hosts[i]), strings.ToLower(hosts[j])
		if li != lj {
			return li < lj
		}
		return hosts[i] < hosts[j]
	})

	s := &FactoryEventStream{
		all:   all,
		hosts: hosts,
		now:   now,
	}
	s.apply()
	return s
}

// Filter returns the active filter configuration.
func (s *FactoryEventStream) Filter() FactoryStreamFilter { return s.filter }

// SetFilter replaces the filter and recomputes visible entries and counts.
func (s *FactoryEventStream) SetFilter(f FactoryStreamFilter) {
	s.filter = f
	s.apply()
}

// SetHost filters the stream to a single host lane (empty clears the host filter).
func (s *FactoryEventStream) SetHost(host string) {
	s.filter.Host = strings.TrimSpace(san(host))
	s.apply()
}

// CycleHost advances the host filter through All -> hosts[0] -> ... -> All.
func (s *FactoryEventStream) CycleHost() string {
	if len(s.hosts) == 0 {
		s.filter.Host = ""
		s.apply()
		return ""
	}
	cur := strings.ToLower(strings.TrimSpace(s.filter.Host))
	if cur == "" {
		s.filter.Host = s.hosts[0]
		s.apply()
		return s.filter.Host
	}
	for i, h := range s.hosts {
		if strings.ToLower(h) == cur {
			if i+1 < len(s.hosts) {
				s.filter.Host = s.hosts[i+1]
			} else {
				s.filter.Host = ""
			}
			s.apply()
			return s.filter.Host
		}
	}
	s.filter.Host = s.hosts[0]
	s.apply()
	return s.filter.Host
}

// SetStage filters the stream to one canonical stage (empty clears the stage filter).
func (s *FactoryEventStream) SetStage(stage FactoryStreamStage) {
	s.filter.Stage = stage
	s.apply()
}

// CycleStage advances the stage filter through All -> Backlog -> In progress -> PR -> Merged/Done -> Needs input -> All.
func (s *FactoryEventStream) CycleStage() FactoryStreamStage {
	order := []FactoryStreamStage{
		"",
		StageBacklog,
		StageInProgress,
		StagePR,
		StageMergedDone,
		StageNeedsInput,
	}
	for i, st := range order {
		if st == s.filter.Stage {
			s.filter.Stage = order[(i+1)%len(order)]
			s.apply()
			return s.filter.Stage
		}
	}
	s.filter.Stage = ""
	s.apply()
	return ""
}

// SetNeedsYouOnly restricts the stream to human-gated Needs You transitions when on is true.
func (s *FactoryEventStream) SetNeedsYouOnly(on bool) {
	s.filter.NeedsYouOnly = on
	s.apply()
}

// ToggleNeedsYouOnly flips the Needs You filter.
func (s *FactoryEventStream) ToggleNeedsYouOnly() bool {
	s.filter.NeedsYouOnly = !s.filter.NeedsYouOnly
	s.apply()
	return s.filter.NeedsYouOnly
}

// SetQuery sets the free-text filter string.
func (s *FactoryEventStream) SetQuery(q string) {
	s.filter.Query = strings.TrimSpace(san(q))
	s.apply()
}

// ResetFilters clears host, stage, Needs You, and query filters (preserving pin behavior).
func (s *FactoryEventStream) ResetFilters() {
	s.filter.Host = ""
	s.filter.Stage = ""
	s.filter.NeedsYouOnly = false
	s.filter.Query = ""
	s.apply()
}

// Hosts returns the sorted unique host lanes present in the stream.
func (s *FactoryEventStream) Hosts() []string {
	out := make([]string, len(s.hosts))
	copy(out, s.hosts)
	return out
}

// Entries returns the filtered, ordered entries ready for display.
func (s *FactoryEventStream) Entries() []FactoryStreamEntry {
	out := make([]FactoryStreamEntry, len(s.entries))
	copy(out, s.entries)
	return out
}

// Counts returns stage and attention counts computed for the stream.
func (s *FactoryEventStream) Counts() FactoryStreamCounts { return s.counts }

// Cursor returns the active selection index within Entries().
func (s *FactoryEventStream) Cursor() int { return s.cursor }

// Selected returns the currently highlighted stream entry, if any.
func (s *FactoryEventStream) Selected() (FactoryStreamEntry, bool) {
	if s.cursor < 0 || s.cursor >= len(s.entries) {
		return FactoryStreamEntry{}, false
	}
	return s.entries[s.cursor], true
}

// MoveUp moves selection up by one row, clamping at 0.
func (s *FactoryEventStream) MoveUp() {
	if s.cursor > 0 {
		s.cursor--
	}
}

// MoveDown moves selection down by one row, clamping at len(entries)-1.
func (s *FactoryEventStream) MoveDown() {
	if s.cursor+1 < len(s.entries) {
		s.cursor++
	}
}

// JumpNextNeedsYou moves selection to the next Needs You entry (wrapping around).
func (s *FactoryEventStream) JumpNextNeedsYou() bool {
	if len(s.entries) == 0 {
		return false
	}
	for off := 1; off <= len(s.entries); off++ {
		idx := (s.cursor + off) % len(s.entries)
		if s.entries[idx].NeedsYou {
			s.cursor = idx
			return true
		}
	}
	return false
}

func (s *FactoryEventStream) apply() {
	hostNeedle := strings.ToLower(strings.TrimSpace(s.filter.Host))
	queryNeedle := strings.ToLower(strings.TrimSpace(s.filter.Query))

	counts := FactoryStreamCounts{Total: len(s.all)}
	for _, e := range s.all {
		if e.NeedsYou {
			counts.NeedsYou++
		}
		switch e.ToStage {
		case StageBacklog:
			counts.Backlog++
		case StageInProgress:
			counts.InProgress++
		case StagePR:
			counts.PR++
		case StageMergedDone:
			counts.MergedDone++
		default:
			counts.OffTrack++
		}
	}

	filtered := make([]FactoryStreamEntry, 0, len(s.all))
	for _, e := range s.all {
		if hostNeedle != "" && strings.ToLower(e.Host) != hostNeedle {
			continue
		}
		if s.filter.Stage != "" && e.ToStage != s.filter.Stage {
			continue
		}
		if s.filter.NeedsYouOnly && !e.NeedsYou {
			continue
		}
		if queryNeedle != "" && !entryMatchesQuery(e, queryNeedle) {
			continue
		}
		filtered = append(filtered, e)
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if !s.filter.DisablePinNeedsYou {
			if a.NeedsYou != b.NeedsYou {
				return a.NeedsYou
			}
			if a.Urgency != b.Urgency {
				return a.Urgency < b.Urgency
			}
		}
		if a.HasAge && b.HasAge && a.AgeSeconds != b.AgeSeconds {
			return a.AgeSeconds < b.AgeSeconds
		}
		if a.HasAge != b.HasAge {
			return a.HasAge
		}
		return a.SourceIndex < b.SourceIndex
	})

	counts.Filtered = len(filtered)
	s.counts = counts
	s.entries = filtered
	if len(s.entries) == 0 {
		s.cursor = 0
		s.top = 0
	} else if s.cursor >= len(s.entries) {
		s.cursor = len(s.entries) - 1
	}
}

func entryMatchesQuery(e FactoryStreamEntry, needle string) bool {
	fields := []string{
		e.ID,
		e.Title,
		e.Event.FromStage,
		e.Event.ToStage,
		e.FromLabel,
		e.ToLabel,
		e.Host,
		e.Detail,
		e.AttentionReason,
		e.RelativeTime,
	}
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), needle) {
			return true
		}
	}
	return false
}

// RenderPipelineStrip renders the compact lifecycle summary:
// Backlog (N) → In progress (N) → PR (N) → Merged/Done (N) [· needs you M].
func (s *FactoryEventStream) RenderPipelineStrip(th Theme, width int) string {
	arrow := " " + th.Text(KindMuted, th.G("→")) + " "
	parts := make([]string, 0, len(FactoryPipelineStages))
	for _, st := range FactoryPipelineStages {
		n := s.counts.CountFor(st)
		seg := fmt.Sprintf("%s %s %d", th.G(st.Glyph()), st.Label(), n)
		kind := st.DefaultKind()
		if n == 0 {
			kind = KindMuted
		}
		if s.filter.Stage == st {
			seg = th.Badge(kind, fmt.Sprintf("%s %d", st.Label(), n))
		} else {
			seg = th.Text(kind, seg)
		}
		parts = append(parts, seg)
	}
	line := strings.Join(parts, arrow)
	if s.counts.NeedsYou > 0 {
		line += "  " + th.G("·") + "  " + th.Badge(KindFail, fmt.Sprintf("needs you %d", s.counts.NeedsYou))
	}
	if width > 0 {
		return th.Trunc(line, width)
	}
	return line
}

// RenderFilterBar renders active host/lane, stage, attention, and text filters.
// Returns an empty string when no filter is active and there is at most one host.
func (s *FactoryEventStream) RenderFilterBar(th Theme, width int) string {
	var chips []string
	if s.filter.Host != "" {
		chips = append(chips, th.Badge(KindAccent, "@"+s.filter.Host))
	} else if len(s.hosts) > 1 {
		chips = append(chips, th.Text(KindMuted, fmt.Sprintf("hosts: all (%d)", len(s.hosts))))
	}
	if s.filter.Stage != "" {
		chips = append(chips, th.Badge(s.filter.Stage.DefaultKind(), "stage:"+s.filter.Stage.Label()))
	}
	if s.filter.NeedsYouOnly {
		chips = append(chips, th.Badge(KindWarn, "needs you only"))
	}
	if s.filter.Query != "" {
		chips = append(chips, th.Text(KindAccent, "/"+s.filter.Query))
	}
	if len(chips) == 0 {
		return ""
	}
	line := strings.Join(chips, "  ")
	if width > 0 {
		return th.Trunc(line, width)
	}
	return line
}

// RenderLines renders the full Moving Cards / Event Stream body inside innerW x innerH.
func (s *FactoryEventStream) RenderLines(th Theme, innerW, innerH int) []string {
	if innerW <= 0 {
		return nil
	}
	var lines []string
	lines = append(lines, s.RenderPipelineStrip(th, innerW))
	if bar := s.RenderFilterBar(th, innerW); bar != "" {
		lines = append(lines, bar)
	}

	if len(s.entries) == 0 {
		msg := "no recent card transitions"
		if len(s.all) > 0 && s.filter.IsActive() {
			msg = "no transitions matching active filters"
		}
		lines = append(lines, th.Text(KindMuted, th.Trunc(msg, innerW)))
		if innerH > 0 && len(lines) > innerH {
			return lines[:innerH]
		}
		return lines
	}

	arrow := th.G("→")
	cursorLine := len(lines)
	emittedNeedsYouHdr := false
	emittedStreamHdr := false
	hasNeedsYou := false
	for _, e := range s.entries {
		if e.NeedsYou {
			hasNeedsYou = true
			break
		}
	}

	for i, e := range s.entries {
		if !s.filter.DisablePinNeedsYou && hasNeedsYou {
			if e.NeedsYou && !emittedNeedsYouHdr {
				lines = append(lines, th.BoldText(KindFail, th.Trunc("Needs You", innerW)))
				emittedNeedsYouHdr = true
			} else if !e.NeedsYou && !emittedStreamHdr {
				lines = append(lines, th.Header.Render(th.Trunc("Timeline", innerW)))
				emittedStreamHdr = true
			}
		}

		if i == s.cursor {
			cursorLine = len(lines)
		}
		row := renderStreamEntryRow(th, e, arrow, i == s.cursor, innerW)
		lines = append(lines, row)
	}

	if innerH > 0 && len(lines) > innerH {
		vis, newTop, hidden := windowMore(lines, cursorLine, innerH, s.top)
		s.top = newTop
		if hidden > 0 {
			vis = append(vis, th.moreMarker(hidden))
		}
		return vis
	}
	return lines
}

// RenderPanel draws the Moving Cards / Event Stream inside a framed panel.
func (s *FactoryEventStream) RenderPanel(th Theme, width, height int, focused bool) []string {
	title := fmt.Sprintf("Moving Cards %d", s.counts.Filtered)
	if s.counts.Filtered != s.counts.Total {
		title = fmt.Sprintf("Moving Cards %d/%d", s.counts.Filtered, s.counts.Total)
	}
	if s.counts.NeedsYou > 0 {
		title += fmt.Sprintf(" %s %d needs you", th.G("·"), s.counts.NeedsYou)
	}
	innerW := max(width-panelChromeW, 1)
	innerH := 0
	if height > 0 {
		innerH = max(height-panelChromeH, 1)
	}
	body := s.RenderLines(th, innerW, innerH)
	return panel(th, title, body, width, height, focused)
}

func renderStreamEntryRow(th Theme, e FactoryStreamEntry, arrow string, selected bool, innerW int) string {
	prefix := "  "
	if selected {
		prefix = th.G("▸") + " "
	}

	kind := toneKind(e.Tone)
	if e.Tone == "" {
		kind = e.ToStage.DefaultKind()
	}

	var lead string
	if e.NeedsYou {
		lead = th.Badge(kind, "needs you")
	} else {
		lead = th.Text(kind, th.G(e.ToStage.Glyph()))
	}

	stageText := fmt.Sprintf("%s %s %s", e.FromLabel, arrow, e.ToLabel)
	parts := []string{prefix + lead}
	if e.ID != "" {
		parts = append(parts, e.ID)
	}
	parts = append(parts, th.Text(kind, stageText))
	if detail := e.DisplayDetail(); detail != "" {
		parts = append(parts, th.Text(KindMuted, detail))
	} else if e.Title != "" {
		parts = append(parts, th.Text(KindMuted, e.Title))
	}
	if e.Host != "" {
		parts = append(parts, th.Tint(e.Host, "@"+e.Host))
	}
	if e.RelativeTime != "" {
		parts = append(parts, th.Text(KindMuted, e.RelativeTime))
	}

	row := strings.Join(parts, "  ")
	if selected {
		return th.Selected.Render(th.fitTo(row, innerW))
	}
	return th.Trunc(row, innerW)
}

// FormatRelativeTimestamp formats an RFC3339 timestamp or compact age ("4m", "1h 12m", "2d")
// as a human-friendly relative time ("just now", "5m ago", "1h 12m ago", "in 5m").
// Non-date/non-duration text is returned sanitized unchanged with hasAge=false.
func FormatRelativeTimestamp(raw string, now time.Time) (display string, ageSeconds int64, hasAge bool) {
	clean := strings.TrimSpace(san(raw))
	if clean == "" {
		return "", 0, false
	}

	if ts, ok := parseRFC3339(clean); ok {
		gap := ts.Sub(now)
		absGap := gap
		if absGap < 0 {
			absGap = -absGap
		}
		ageSec := int64(now.Sub(ts).Seconds())
		if absGap < 10*time.Second {
			return "just now", ageSec, true
		}
		span := FormatDurationSpan(absGap)
		if gap < 0 {
			return span + " ago", ageSec, true
		}
		return "in " + span, ageSec, true
	}

	if dur, ok := ParseCompactAge(clean); ok {
		ageSec := int64(dur.Seconds())
		if dur < 10*time.Second && dur == 0 {
			return "just now", 0, true
		}
		return FormatDurationSpan(dur) + " ago", ageSec, true
	}

	return clean, 0, false
}

// FormatDurationSpan formats a non-negative duration to match TimeText.span:
// "45s", "5m", "1h", "1h 12m", "3d".
func FormatDurationSpan(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	s := int64(d / time.Second)
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	m := s / 60
	if m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	h := m / 60
	if h < 48 {
		remM := m % 60
		if remM == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, remM)
	}
	return fmt.Sprintf("%dd", h/24)
}

// ParseCompactAge parses compact age strings like "4m", "18m", "2h", "1h 12m", "1h12m", "3d", or "5m ago".
func ParseCompactAge(raw string) (time.Duration, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	if s == "just now" || s == "now" {
		return 0, true
	}
	s = strings.TrimSpace(strings.TrimSuffix(s, "ago"))
	if s == "" {
		return 0, false
	}

	var total time.Duration
	tokens := strings.Fields(s)
	parsedAny := false
	for _, tok := range tokens {
		i := 0
		for i < len(tok) {
			numStart := i
			for i < len(tok) && tok[i] >= '0' && tok[i] <= '9' {
				i++
			}
			if i == numStart || i >= len(tok) {
				return 0, false
			}
			n, err := strconv.ParseInt(tok[numStart:i], 10, 64)
			if err != nil || n < 0 {
				return 0, false
			}
			unitStart := i
			for i < len(tok) && tok[i] >= 'a' && tok[i] <= 'z' {
				i++
			}
			unit := tok[unitStart:i]
			switch unit {
			case "s", "sec", "secs":
				total += time.Duration(n) * time.Second
			case "m", "min", "mins":
				total += time.Duration(n) * time.Minute
			case "h", "hr", "hrs":
				total += time.Duration(n) * time.Hour
			case "d", "day", "days":
				total += time.Duration(n) * 24 * time.Hour
			case "w", "wk", "wks":
				total += time.Duration(n) * 7 * 24 * time.Hour
			default:
				return 0, false
			}
			parsedAny = true
		}
	}
	return total, parsedAny
}

func parseRFC3339(s string) (time.Time, bool) {
	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts, true
	}
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		return ts, true
	}
	return time.Time{}, false
}

func streamAttentionRank(kind string) int {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "needs-input", "needs_input":
		return 0
	case "stalled":
		return 1
	case "failed":
		return 2
	case "blocked":
		return 3
	case "quota":
		return 4
	default:
		return 5
	}
}

func entryUrgency(toStage FactoryStreamStage, tone core.Tone, linkedAttn bool) int {
	switch toStage {
	case StageNeedsInput:
		return 0
	case StageStalled:
		return 1
	case StageFailed:
		return 2
	case StageBlocked:
		return 3
	}
	if tone == core.ToneFail {
		return 2
	}
	if tone == core.ToneWarn || linkedAttn {
		return 3
	}
	return 4
}

func defaultToneForStage(stage FactoryStreamStage) core.Tone {
	switch stage {
	case StageMergedDone:
		return core.ToneOK
	case StageInProgress, StagePR:
		return core.ToneInfo
	case StageBlocked:
		return core.ToneWarn
	case StageNeedsInput, StageStalled, StageFailed:
		return core.ToneFail
	default:
		return core.ToneMuted
	}
}
