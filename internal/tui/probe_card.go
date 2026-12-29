package tui

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/probes"
)

const (
	probeCardPollEvery = 15 * time.Second
	probeCardMinCols   = 2
	probeCardGridMinW  = bpWide // 100 cols -> 2-column grid when >= 2 cards
)

var sparkGlyphs = [8]string{"▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}

// RenderProbeCard renders an abacus.card.v1 payload using the default theme at the given
// display width (in terminal cells). Every output line is guaranteed to fit within width.
func RenderProbeCard(card *probes.CardPayload, width int) string {
	return RenderProbeCardWithTheme(DefaultTheme(), card, width)
}

// RenderProbeCardWithTheme renders an abacus.card.v1 payload with the given Theme and display
// width. Supports all 8 constrained primitives (section, stat, progress, badge, kv_list, table,
// sparkline, action), NO_COLOR, ASCII mode, and guarantees zero horizontal line overflow.
func RenderProbeCardWithTheme(th Theme, card *probes.CardPayload, width int) string {
	if card == nil || width <= 0 {
		return ""
	}
	lines := renderProbeCardLines(th, card, width)
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}

// RenderProbeCards renders one or more custom probe cards at width. On wide terminals
// (width >= 100) with multiple cards, cards flow in a 2-column grid; narrower terminals
// stack cards vertically. Every output line is guaranteed to fit within width.
func RenderProbeCards(th Theme, cards []*probes.CardPayload, width int) string {
	lines := renderProbeCardDeckLines(th, cards, width)
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}

func renderProbeCardDeckLines(th Theme, cards []*probes.CardPayload, width int) []string {
	if width <= 0 {
		return nil
	}
	var valid []*probes.CardPayload
	for _, c := range cards {
		if c != nil {
			valid = append(valid, c)
		}
	}
	if len(valid) == 0 {
		return nil
	}

	// Side-by-side 2-column layout on wide viewports when each column gets comfortable room.
	if width >= probeCardGridMinW && len(valid) >= 2 {
		gap := 1
		colW := (width - gap) / 2
		rightW := width - gap - colW
		var out []string
		for i := 0; i < len(valid); i += 2 {
			left := renderProbeCardLines(th, valid[i], colW)
			if i+1 >= len(valid) {
				out = append(out, left...)
				continue
			}
			right := renderProbeCardLines(th, valid[i+1], rightW)
			rows := max(len(left), len(right))
			spacer := strings.Repeat(" ", gap)
			for r := 0; r < rows; r++ {
				var l, rr string
				if r < len(left) {
					l = th.fitTo(left[r], colW)
				} else {
					l = strings.Repeat(" ", colW)
				}
				if r < len(right) {
					rr = th.Trunc(right[r], rightW)
				}
				out = append(out, th.Trunc(l+spacer+rr, width))
			}
		}
		return out
	}

	var out []string
	for _, c := range valid {
		out = append(out, renderProbeCardLines(th, c, width)...)
	}
	return out
}

func renderProbeCardLines(th Theme, card *probes.CardPayload, width int) []string {
	inner := width - panelChromeW
	if width < panelMinW {
		inner = width
	}
	inner = max(inner, 1)

	title := san(card.Title)
	if title == "" {
		title = san(card.ID)
	}
	if card.Host != "" && inner >= 24 {
		title = title + " " + th.G("·") + " " + san(card.Host)
	}
	if card.Stale {
		title = title + " [stale]"
	}

	var body []string
	if sub := san(card.Subtitle); sub != "" {
		body = append(body, th.Text(KindMuted, th.Trunc(sub, inner)))
	}
	if errMsg := san(card.Error); errMsg != "" {
		body = append(body, th.Text(KindFail, th.Trunc("! "+errMsg, inner)))
	}

	body = append(body, renderCardBlocks(th, card.Blocks, inner, 0)...)

	if len(card.Actions) > 0 {
		if len(body) > 0 {
			body = append(body, th.Divider.Render(strings.Repeat(th.G("─"), inner)))
		}
		body = append(body, renderActionBar(th, card.Actions, inner)...)
	}

	if len(body) == 0 {
		body = []string{th.Text(KindMuted, th.Trunc("(empty card)", inner))}
	}

	out := panel(th, title, body, width, 0, false)
	for i, ln := range out {
		out[i] = th.Trunc(ln, width)
	}
	return out
}

func renderCardBlocks(th Theme, blocks []probes.CardBlock, width, depth int) []string {
	if width <= 0 || depth > probes.MaxCardDepth {
		return nil
	}
	var out []string
	for _, b := range blocks {
		lines := renderCardBlock(th, b, width, depth)
		out = append(out, lines...)
	}
	return out
}

func renderCardBlock(th Theme, b probes.CardBlock, width, depth int) []string {
	switch b.Type {
	case probes.BlockSection:
		return renderSectionBlock(th, b, width, depth)
	case probes.BlockStat:
		return renderStatBlock(th, b, width)
	case probes.BlockProgress:
		return renderProgressBlock(th, b, width)
	case probes.BlockBadge:
		return renderBadgeBlock(th, b, width)
	case probes.BlockKVList:
		return renderKVListBlock(th, b, width)
	case probes.BlockTable:
		return renderTableBlock(th, b, width)
	case probes.BlockSparkline:
		return renderSparklineBlock(th, b, width)
	case probes.BlockAction:
		if b.Action == nil {
			return nil
		}
		return renderActionBar(th, []probes.CardAction{*b.Action}, width)
	default:
		return []string{th.Text(KindMuted, th.Trunc("("+san(string(b.Type))+")", width))}
	}
}

func renderSectionBlock(th Theme, b probes.CardBlock, width, depth int) []string {
	title := san(b.Title)
	prefix := ""
	if b.Collapsible {
		if b.Collapsed {
			prefix = th.G("▸") + " "
		} else {
			prefix = th.G("▾") + " "
		}
	}
	var out []string
	out = append(out, th.Trunc(th.Section(prefix+title), width))
	if sub := san(b.Subtitle); sub != "" {
		out = append(out, th.Text(KindMuted, th.Trunc(sub, width)))
	}
	if b.Collapsible && b.Collapsed {
		summary := fmt.Sprintf("  (%d hidden)", len(b.Blocks))
		out = append(out, th.Text(KindMuted, th.Trunc(summary, width)))
		return out
	}
	if depth+1 > probes.MaxCardDepth {
		return out
	}
	indent := "  "
	childW := width - len(indent)
	if childW < 8 {
		indent = ""
		childW = width
	}
	for _, ln := range renderCardBlocks(th, b.Blocks, childW, depth+1) {
		out = append(out, th.Trunc(indent+ln, width))
	}
	return out
}

func renderStatBlock(th Theme, b probes.CardBlock, width int) []string {
	label := san(b.Label)
	val := san(b.Value)
	if unit := san(b.Unit); unit != "" {
		val += " " + unit
	}
	valStyled := th.BoldText(cardToneKindOrDefault(b.Tone, KindAccent), val)
	deltaStyled := ""
	if delta := san(b.Delta); delta != "" {
		dk := KindMuted
		switch {
		case strings.HasPrefix(delta, "+"):
			dk = KindOK
		case strings.HasPrefix(delta, "-"):
			dk = KindFail
		case b.Tone != "":
			dk = cardToneKind(b.Tone)
		}
		deltaStyled = " " + th.Text(dk, delta)
	}
	metric := valStyled + deltaStyled
	hint := san(b.Hint)

	var out []string
	if width >= 48 {
		labelW := min(max(lipgloss.Width(label), 10), width/3)
		left := th.Label.Render(th.fitTo(label, labelW))
		line := left + "  " + metric
		if hint != "" && lipgloss.Width(line)+3+lipgloss.Width(hint) <= width {
			line += " " + th.Text(KindMuted, th.G("·")+" "+hint)
			hint = ""
		}
		out = append(out, th.Trunc(line, width))
	} else {
		left := th.Label.Render(label + ":")
		out = append(out, th.Trunc(left+" "+metric, width))
	}
	if hint != "" {
		out = append(out, th.Text(KindMuted, th.Trunc("  "+hint, width)))
	}
	return out
}

func renderProgressBlock(th Theme, b probes.CardBlock, width int) []string {
	label := san(b.Label)
	val := 0.0
	if b.Progress != nil && isFiniteNum(*b.Progress) && *b.Progress > 0 {
		val = *b.Progress
	}
	maxVal := 100.0
	if b.Max != nil && isFiniteNum(*b.Max) && *b.Max > 0 {
		maxVal = *b.Max
	}
	pct := (val / maxVal) * 100
	display := san(b.Display)
	if display == "" {
		display = fmt.Sprintf("%.0f%%", pct)
	}

	kind := KindOK
	if b.Tone != "" {
		kind = cardToneKind(b.Tone)
	} else {
		switch {
		case pct >= 95:
			kind = KindFail
		case pct >= 75:
			kind = KindWarn
		}
	}

	barW := min(20, max(6, width/3))
	dispW := lipgloss.Width(display)
	// Ensure label + bar + display fit on one row; fall back to two rows if very narrow.
	var out []string
	if width >= barW+dispW+10 {
		labelW := width - barW - dispW - 2
		lbl := th.fitTo(label, labelW)
		bar := renderBar(th, pct, barW, kind)
		out = append(out, th.Trunc(th.Label.Render(lbl)+" "+bar+" "+th.Text(kind, display), width))
	} else {
		barW = max(4, width-dispW-1)
		out = append(out, th.Trunc(th.Label.Render(label), width))
		out = append(out, th.Trunc(renderBar(th, pct, barW, kind)+" "+th.Text(kind, display), width))
	}
	if hint := san(b.Hint); hint != "" {
		out = append(out, th.Text(KindMuted, th.Trunc("  "+hint, width)))
	}
	return out
}

func renderBar(th Theme, pct float64, w int, kind Kind) string {
	if w <= 0 {
		return ""
	}
	clamped := math.Max(0, math.Min(100, pct))
	filled := int(clamped/100*float64(w) + 0.5)
	filled = max(0, min(w, filled))
	return th.Text(kind, strings.Repeat(th.G("▰"), filled)) + th.Text(KindMuted, strings.Repeat(th.G("▱"), w-filled))
}

func renderBadgeBlock(th Theme, b probes.CardBlock, width int) []string {
	label := san(b.Label)
	kind := cardToneKindOrDefault(b.Tone, KindMuted)
	pill := th.Badge(kind, label)
	if text := san(b.Text); text != "" {
		return []string{th.Trunc(pill+" "+text, width)}
	}
	return []string{th.Trunc(pill, width)}
}

func renderKVListBlock(th Theme, b probes.CardBlock, width int) []string {
	if len(b.Items) == 0 {
		return nil
	}
	maxKey := 0
	for _, it := range b.Items {
		if kw := lipgloss.Width(san(it.Key)); kw > maxKey {
			maxKey = kw
		}
	}
	keyW := min(maxKey, max(8, width/3))
	valW := width - keyW - 2
	if valW < 6 {
		// Ultra-narrow fallback: "key: val"
		out := make([]string, 0, len(b.Items))
		for _, it := range b.Items {
			val := san(it.Value)
			if it.Tone != "" {
				val = th.Text(cardToneKind(it.Tone), val)
			}
			out = append(out, th.Trunc(th.Label.Render(san(it.Key)+":")+" "+val, width))
		}
		return out
	}

	out := make([]string, 0, len(b.Items))
	for _, it := range b.Items {
		k := th.Label.Render(th.fitTo(san(it.Key), keyW))
		v := san(it.Value)
		if it.Copyable && lipgloss.Width(v)+3 <= valW {
			v += " " + th.G("·") + "c"
		}
		v = th.Trunc(v, valW)
		if it.Tone != "" {
			v = th.Text(cardToneKind(it.Tone), v)
		}
		out = append(out, th.Trunc(k+"  "+v, width))
	}
	return out
}

func renderTableBlock(th Theme, b probes.CardBlock, width int) []string {
	n := len(b.Columns)
	if n == 0 || width <= 0 {
		return nil
	}
	colWidths := allocateTableWidths(b.Columns, b.Rows, width)
	visibleCols := len(colWidths)
	if visibleCols == 0 {
		return nil
	}

	sep := "  "
	if width < 44 {
		sep = " "
	}

	formatRow := func(cells []string, style func(string) string) string {
		parts := make([]string, visibleCols)
		for i := 0; i < visibleCols; i++ {
			cell := ""
			if i < len(cells) {
				cell = san(cells[i])
			}
			aligned := alignCell(th, cell, colWidths[i], b.Columns[i].Align)
			if style != nil {
				aligned = style(aligned)
			}
			parts[i] = aligned
		}
		return th.Trunc(strings.Join(parts, sep), width)
	}

	headers := make([]string, visibleCols)
	for i := 0; i < visibleCols; i++ {
		headers[i] = b.Columns[i].Label
	}

	out := make([]string, 0, len(b.Rows)+2)
	out = append(out, formatRow(headers, func(s string) string { return th.Header.Render(s) }))
	out = append(out, th.Divider.Render(strings.Repeat(th.G("─"), width)))
	for _, row := range b.Rows {
		out = append(out, formatRow(row, nil))
	}
	return out
}

func allocateTableWidths(cols []probes.TableColumn, rows [][]string, width int) []int {
	sepW := 2
	if width < 44 {
		sepW = 1
	}
	n := len(cols)
	// Cap visible columns if width cannot even fit 3 cells per column.
	maxCols := max(1, (width+sepW)/(probeCardMinCols+1+sepW))
	if n > maxCols {
		n = maxCols
	}

	desired := make([]int, n)
	for i := 0; i < n; i++ {
		desired[i] = max(probeCardMinCols, lipgloss.Width(san(cols[i].Label)))
	}
	for _, row := range rows {
		for i := 0; i < n && i < len(row); i++ {
			if w := lipgloss.Width(san(row[i])); w > desired[i] {
				desired[i] = w
			}
		}
	}

	avail := width - sepW*(n-1)
	if avail < n {
		out := make([]int, n)
		for i := range out {
			out[i] = 1
		}
		return out
	}

	total := 0
	for _, w := range desired {
		total += w
	}
	if total <= avail {
		return desired
	}

	// Shrink proportionally while preserving at least probeCardMinCols per column.
	out := make([]int, n)
	used := 0
	for i, d := range desired {
		w := max(probeCardMinCols, d*avail/total)
		out[i] = w
		used += w
	}
	// Trim any rounding overshoot from the widest column first.
	for used > avail {
		widest := 0
		for i := 1; i < n; i++ {
			if out[i] > out[widest] {
				widest = i
			}
		}
		if out[widest] <= 1 {
			break
		}
		out[widest]--
		used--
	}
	// Distribute remaining spare cells to columns still below desired width.
	for used < avail {
		grew := false
		for i := 0; i < n && used < avail; i++ {
			if out[i] < desired[i] {
				out[i]++
				used++
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	return out
}

func alignCell(th Theme, s string, w int, align probes.TableAlign) string {
	s = th.Trunc(s, w)
	gap := w - lipgloss.Width(s)
	if gap <= 0 {
		return s
	}
	switch align {
	case probes.AlignRight:
		return strings.Repeat(" ", gap) + s
	case probes.AlignCenter:
		left := gap / 2
		return strings.Repeat(" ", left) + s + strings.Repeat(" ", gap-left)
	default:
		return s + strings.Repeat(" ", gap)
	}
}

func renderSparklineBlock(th Theme, b probes.CardBlock, width int) []string {
	if len(b.Values) == 0 || width <= 0 {
		return nil
	}
	label := san(b.Label)
	latest := b.Values[len(b.Values)-1]
	suffix := formatCompactNumber(latest)
	if unit := san(b.Unit); unit != "" {
		suffix += unit
	}

	kind := cardToneKindOrDefault(b.Tone, KindAccent)
	plotAvail := width
	if label != "" {
		plotAvail -= lipgloss.Width(label) + 2
	}
	if suffix != "" {
		plotAvail -= lipgloss.Width(suffix) + 1
	}

	if plotAvail < 6 {
		// Narrow fallback: put label on row 1, sparkline + latest on row 2.
		plotW := max(4, width-lipgloss.Width(suffix)-1)
		plot := renderSparkPlot(th, b.Values, b.Min, b.Max, plotW, kind)
		var out []string
		if label != "" {
			out = append(out, th.Trunc(th.Label.Render(label), width))
		}
		out = append(out, th.Trunc(plot+" "+th.Text(KindMuted, suffix), width))
		return out
	}

	plotW := min(len(b.Values), plotAvail)
	plot := renderSparkPlot(th, b.Values, b.Min, b.Max, plotW, kind)
	var parts []string
	if label != "" {
		parts = append(parts, th.Label.Render(label))
	}
	parts = append(parts, plot)
	if suffix != "" {
		parts = append(parts, th.Text(KindMuted, suffix))
	}
	return []string{th.Trunc(strings.Join(parts, " "), width)}
}

func renderSparkPlot(th Theme, values []float64, minOpt, maxOpt *float64, plotW int, kind Kind) string {
	sampled := downsampleSeries(values, plotW)
	lo, hi := sampled[0], sampled[0]
	for _, v := range sampled[1:] {
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	if minOpt != nil && isFiniteNum(*minOpt) {
		lo = *minOpt
	}
	if maxOpt != nil && isFiniteNum(*maxOpt) {
		hi = *maxOpt
	}
	span := hi - lo
	var sb strings.Builder
	for _, v := range sampled {
		idx := 3 // middle bar for flat series
		if span > 0 {
			norm := (v - lo) / span
			norm = math.Max(0, math.Min(1, norm))
			idx = int(math.Round(norm * float64(len(sparkGlyphs)-1)))
		}
		sb.WriteString(th.G(sparkGlyphs[idx]))
	}
	return th.Text(kind, sb.String())
}

func downsampleSeries(values []float64, maxPoints int) []float64 {
	if maxPoints <= 0 || len(values) <= maxPoints {
		return values
	}
	out := make([]float64, maxPoints)
	n := len(values)
	for i := 0; i < maxPoints; i++ {
		start := i * n / maxPoints
		end := (i + 1) * n / maxPoints
		if end <= start {
			end = start + 1
		}
		sum := 0.0
		for j := start; j < end && j < n; j++ {
			sum += values[j]
		}
		out[i] = sum / float64(end-start)
	}
	return out
}

func renderActionBar(th Theme, actions []probes.CardAction, width int) []string {
	if len(actions) == 0 || width <= 0 {
		return nil
	}
	var lines []string
	cur := ""
	curW := 0
	for _, act := range actions {
		chip := renderActionChip(th, act, width)
		cw := lipgloss.Width(chip)
		if cur == "" {
			cur = chip
			curW = cw
			continue
		}
		if curW+1+cw <= width {
			cur += " " + chip
			curW += 1 + cw
		} else {
			lines = append(lines, th.Trunc(cur, width))
			cur = chip
			curW = cw
		}
	}
	if cur != "" {
		lines = append(lines, th.Trunc(cur, width))
	}
	return lines
}

func renderActionChip(th Theme, act probes.CardAction, maxW int) string {
	glyph := actionGlyph(th, act)
	label := san(act.Label)
	text := "[" + glyph + " " + label + "]"
	if glyph == "" {
		text = "[" + label + "]"
	}
	text = th.Trunc(text, maxW)
	kind := cardToneKindOrDefault(act.Tone, KindAccent)
	return th.Text(kind, text)
}

func actionGlyph(th Theme, act probes.CardAction) string {
	if act.Confirm {
		return "!"
	}
	switch act.Kind {
	case probes.ActionOpenURL:
		return th.G("→")
	case probes.ActionRefresh:
		return th.G("↻")
	case probes.ActionRexFocus:
		return th.G("▸")
	case probes.ActionPigeonCall:
		return th.G("●")
	case probes.ActionCopy:
		return th.G("·")
	default:
		return ""
	}
}

func cardToneKind(tone string) Kind {
	return cardToneKindOrDefault(tone, KindMuted)
}

func cardToneKindOrDefault(tone string, fallback Kind) Kind {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "ok", "success", "good":
		return KindOK
	case "warn", "warning":
		return KindWarn
	case "error", "fail", "danger", "critical":
		return KindFail
	case "info", "accent":
		return KindAccent
	case "neutral", "muted":
		return KindMuted
	default:
		return fallback
	}
}

func formatCompactNumber(v float64) string {
	if !isFiniteNum(v) {
		return "-"
	}
	if math.Abs(v-math.Round(v)) < 0.05 {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	return fmt.Sprintf("%.1f", v)
}

func isFiniteNum(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// --- Bubbletea section for custom abacus.card.v1 probe cards ---

type probeCardsMsg struct {
	cards   []*probes.CardPayload
	session uint64
}

type probeCardsTickMsg struct {
	gen     int
	session uint64
}

type probeCardsSection struct {
	linesSection
	read    func(context.Context) []*probes.CardPayload
	cards   []*probes.CardPayload
	loaded  bool
	visible bool
	busy    bool
	session uint64
	gen     int
}

func newProbeCardsSection(read func(context.Context) []*probes.CardPayload) *probeCardsSection {
	return &probeCardsSection{
		linesSection: linesSection{th: DefaultTheme()},
		read:         read,
	}
}

func (s *probeCardsSection) setSession(id uint64) { s.session = id }
func (s *probeCardsSection) setGen(gen int)       { s.gen = gen }
func (s *probeCardsSection) Init() tea.Cmd        { return nil }

func (s *probeCardsSection) activate() tea.Cmd {
	s.visible = true
	if !s.loaded {
		return tea.Batch(s.fetch(), s.tick())
	}
	return s.tick()
}

func (s *probeCardsSection) deactivate() { s.visible = false }

func (s *probeCardsSection) fetch() tea.Cmd {
	if s.read == nil {
		return nil
	}
	s.busy = true
	session := s.session
	read := s.read
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		return probeCardsMsg{cards: read(ctx), session: session}
	}
}

func (s *probeCardsSection) tick() tea.Cmd {
	gen, session := s.gen, s.session
	return tea.Tick(probeCardPollEvery, func(time.Time) tea.Msg {
		return probeCardsTickMsg{gen: gen, session: session}
	})
}

func (s *probeCardsSection) Bindings() []key.Binding {
	return append(moveBindings(), keyReload)
}

func (s *probeCardsSection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.resize(m)
	case probeCardsMsg:
		if m.session != s.session {
			return s, nil
		}
		s.cards = m.cards
		s.loaded = true
		s.busy = false
	case probeCardsTickMsg:
		if m.session != s.session || m.gen != s.gen || !s.visible {
			return s, nil
		}
		if s.busy {
			return s, s.tick()
		}
		return s, tea.Batch(s.fetch(), s.tick())
	case tea.KeyMsg:
		if key.Matches(m, keyReload) {
			return s, s.fetch()
		}
		s.scrollKey(m, len(s.renderedLines()))
	}
	return s, nil
}

func (s *probeCardsSection) renderedLines() []string {
	if !s.loaded && s.busy {
		return panel(s.th, "Probe Cards", []string{s.th.Text(KindMuted, "Loading probe cards...")}, s.width(), 0, true)
	}
	lines := renderProbeCardDeckLines(s.th, s.cards, s.width())
	if len(lines) == 0 {
		return panel(s.th, "Probe Cards", []string{s.th.Text(KindMuted, "No custom probe cards reported.")}, s.width(), 0, true)
	}
	return lines
}

func (s *probeCardsSection) View() string {
	return s.render(s.renderedLines())
}
