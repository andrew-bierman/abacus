package tui

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

const (
	probeCardPollEvery  = 15 * time.Second
	probeCardMinCols    = 2
	probeCardGridMinW   = bpWide // 100 cols -> 2-column grid when >= 2 cards
	probeCardStatGrid2W = 52     // >= 52 inner cols -> 2-column stat tile grid
	probeCardStatGrid3W = 84     // >= 84 inner cols -> 3-column stat tile grid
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

// RenderProbeCardsFor renders cards styled for w: no color when w is not a terminal, ASCII glyphs on request.
func RenderProbeCardsFor(w io.Writer, cards []*probes.CardPayload, width int, ascii bool) string {
	th := NewTheme(lipgloss.NewRenderer(w))
	if ascii {
		th = th.WithASCII(true)
	}
	return RenderProbeCards(th, cards, width)
}

type cardRenderState struct {
	focusedKey  string
	focusedLine int // -1 when focus is not inside this subtree/render
	collapsed   map[string]bool
}

func newChildCardState(st *cardRenderState) *cardRenderState {
	if st == nil {
		return nil
	}
	return &cardRenderState{
		focusedKey:  st.focusedKey,
		focusedLine: -1,
		collapsed:   st.collapsed,
	}
}

func cardScopeKey(card *probes.CardPayload) string {
	if card == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(card.Host)) + "\x00" + strings.TrimSpace(card.ID)
}

func renderProbeCardDeckLines(th Theme, cards []*probes.CardPayload, width int) []string {
	return renderProbeCardDeckLinesWithState(th, cards, width, nil)
}

func renderProbeCardDeckLinesWithState(th Theme, cards []*probes.CardPayload, width int, st *cardRenderState) []string {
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
			leftSt := newChildCardState(st)
			left := renderProbeCardLinesWithState(th, valid[i], colW, leftSt)
			if i+1 >= len(valid) {
				if leftSt != nil && leftSt.focusedLine >= 0 && st.focusedLine < 0 {
					st.focusedLine = len(out) + leftSt.focusedLine
				}
				out = append(out, left...)
				continue
			}
			rightSt := newChildCardState(st)
			right := renderProbeCardLinesWithState(th, valid[i+1], rightW, rightSt)
			if leftSt != nil && leftSt.focusedLine >= 0 && st.focusedLine < 0 {
				st.focusedLine = len(out) + leftSt.focusedLine
			}
			if rightSt != nil && rightSt.focusedLine >= 0 && st.focusedLine < 0 {
				st.focusedLine = len(out) + rightSt.focusedLine
			}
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
		subSt := newChildCardState(st)
		lines := renderProbeCardLinesWithState(th, c, width, subSt)
		if subSt != nil && subSt.focusedLine >= 0 && st.focusedLine < 0 {
			st.focusedLine = len(out) + subSt.focusedLine
		}
		out = append(out, lines...)
	}
	return out
}

func renderProbeCardLines(th Theme, card *probes.CardPayload, width int) []string {
	return renderProbeCardLinesWithState(th, card, width, nil)
}

func renderProbeCardLinesWithState(th Theme, card *probes.CardPayload, width int, st *cardRenderState) []string {
	inner := width - panelChromeW
	if width < panelMinW {
		inner = width
	}
	inner = max(inner, 1)

	title := san(card.Title)
	if title == "" {
		title = san(card.ID)
	}
	hostInTitle := card.Host != "" && inner >= 24
	if hostInTitle {
		title = title + " " + th.G("·") + " " + san(card.Host)
	}
	if card.Stale {
		title = title + " [stale]"
	}

	var body []string
	if sub := san(card.Subtitle); sub != "" {
		body = append(body, th.Text(KindMuted, th.Trunc(sub, inner)))
	}
	if meta := probeCardMetadataLine(th, card, !hostInTitle); meta != "" {
		body = append(body, th.Text(KindMuted, th.Trunc(meta, inner)))
	}
	if errMsg := san(card.Error); errMsg != "" {
		body = append(body, th.Text(KindFail, th.Trunc("! "+errMsg, inner)))
	}

	scope := cardScopeKey(card)
	bodyFocused := -1
	blkSt := newChildCardState(st)
	blkLines := renderCardBlocksWithState(th, card.Blocks, inner, 0, scope, "", blkSt)
	if blkSt != nil && blkSt.focusedLine >= 0 {
		bodyFocused = len(body) + blkSt.focusedLine
	}
	body = append(body, blkLines...)

	if len(card.Actions) > 0 {
		if len(body) > 0 {
			body = append(body, th.Divider.Render(strings.Repeat(th.G("─"), inner)))
		}
		actSt := newChildCardState(st)
		actLines := renderActionBarWithState(th, card.Actions, inner, scope+"\x00act:footer:", actSt)
		if actSt != nil && actSt.focusedLine >= 0 && bodyFocused < 0 {
			bodyFocused = len(body) + actSt.focusedLine
		}
		body = append(body, actLines...)
	}

	if len(body) == 0 {
		body = []string{th.Text(KindMuted, th.Trunc("(empty card)", inner))}
	}

	if st != nil && bodyFocused >= 0 && st.focusedLine < 0 {
		topChrome := 0
		if width >= panelMinW || title != "" {
			topChrome = 1
		}
		st.focusedLine = topChrome + bodyFocused
	}

	out := panel(th, title, body, width, 0, false)
	for i, ln := range out {
		out[i] = th.Trunc(ln, width)
	}
	return out
}

func probeCardMetadataLine(th Theme, card *probes.CardPayload, includeHost bool) string {
	if card == nil {
		return ""
	}
	var parts []string
	if includeHost {
		if h := strings.TrimSpace(san(card.Host)); h != "" {
			parts = append(parts, h)
		}
	}
	if p := strings.TrimSpace(san(card.Probe)); p != "" {
		parts = append(parts, p)
	}
	if src := strings.TrimSpace(san(card.Source)); src != "" {
		parts = append(parts, src)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " "+th.G("·")+" ")
}

func renderCardBlocksWithState(th Theme, blocks []probes.CardBlock, width, depth int, scope, prefix string, st *cardRenderState) []string {
	if width <= 0 || depth > probes.MaxCardDepth {
		return nil
	}
	var out []string
	for i := 0; i < len(blocks); {
		if blocks[i].Type == probes.BlockStat && width >= probeCardStatGrid2W {
			j := i + 1
			for j < len(blocks) && blocks[j].Type == probes.BlockStat {
				j++
			}
			if j-i >= 2 {
				out = append(out, renderStatGrid(th, blocks[i:j], width)...)
				i = j
				continue
			}
		}
		path := fmt.Sprintf("%s%d", prefix, i)
		subSt := newChildCardState(st)
		lines := renderCardBlockWithState(th, blocks[i], width, depth, scope, path, subSt)
		if subSt != nil && subSt.focusedLine >= 0 && st.focusedLine < 0 {
			st.focusedLine = len(out) + subSt.focusedLine
		}
		out = append(out, lines...)
		i++
	}
	return out
}

func renderCardBlockWithState(th Theme, b probes.CardBlock, width, depth int, scope, path string, st *cardRenderState) []string {
	switch b.Type {
	case probes.BlockSection:
		return renderSectionBlockWithState(th, b, width, depth, scope, path, st)
	case probes.BlockStat:
		return renderStatBlock(th, b, width)
	case probes.BlockProgress:
		return renderProgressBlock(th, b, width)
	case probes.BlockBadge:
		return renderBadgeBlock(th, b, width)
	case probes.BlockKVList:
		return renderKVListBlockWithState(th, b, width, scope, path, st)
	case probes.BlockTable:
		return renderTableBlock(th, b, width)
	case probes.BlockSparkline:
		return renderSparklineBlock(th, b, width)
	case probes.BlockAction:
		if b.Action == nil {
			return nil
		}
		return renderActionBarWithState(th, []probes.CardAction{*b.Action}, width, scope+"\x00act:block:"+path+":", st)
	default:
		return []string{th.Text(KindMuted, th.Trunc("("+san(string(b.Type))+")", width))}
	}
}

func renderSectionBlockWithState(th Theme, b probes.CardBlock, width, depth int, scope, path string, st *cardRenderState) []string {
	title := san(b.Title)
	secKey := scope + "\x00sec:" + path
	collapsed := b.Collapsed
	if b.Collapsible && st != nil && st.collapsed != nil {
		if ov, ok := st.collapsed[secKey]; ok {
			collapsed = ov
		}
	}
	prefix := ""
	if b.Collapsible {
		if collapsed {
			prefix = th.G("▸") + " "
		} else {
			prefix = th.G("▾") + " "
		}
	}
	var out []string
	hdr := th.Trunc(th.Section(prefix+title), width)
	if st != nil && st.focusedKey == secKey {
		hdr = th.Trunc(th.Selected.Render(prefix+title), width)
		if st.focusedLine < 0 {
			st.focusedLine = len(out)
		}
	}
	out = append(out, hdr)
	if sub := san(b.Subtitle); sub != "" {
		out = append(out, th.Text(KindMuted, th.Trunc(sub, width)))
	}
	if b.Collapsible && collapsed {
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
	childSt := newChildCardState(st)
	childLines := renderCardBlocksWithState(th, b.Blocks, childW, depth+1, scope, path+".", childSt)
	if childSt != nil && childSt.focusedLine >= 0 && st.focusedLine < 0 {
		st.focusedLine = len(out) + childSt.focusedLine
	}
	for _, ln := range childLines {
		out = append(out, th.Trunc(indent+ln, width))
	}
	return out
}

func renderStatMetric(th Theme, b probes.CardBlock) string {
	val := san(b.Value)
	if unit := san(b.Unit); unit != "" {
		val += " " + unit
	}
	valStyled := th.BoldText(cardToneKindOrDefault(b.Tone, KindAccent), val)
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
		return valStyled + " " + th.Text(dk, delta)
	}
	return valStyled
}

// renderStatGrid groups consecutive stat blocks into a compact 2- or 3-column KPI grid,
// matching SwiftUI ProbeCardStatGrid while guaranteeing zero horizontal line overflow.
func renderStatGrid(th Theme, stats []probes.CardBlock, width int) []string {
	cols := 2
	if len(stats) >= 3 && width >= probeCardStatGrid3W {
		cols = 3
	}
	sep := " " + th.Divider.Render(th.G("│")) + " "
	sepW := 3
	colW := (width - sepW*(cols-1)) / cols
	if colW < 14 {
		var out []string
		for _, b := range stats {
			out = append(out, renderStatBlock(th, b, width)...)
		}
		return out
	}

	var out []string
	for start := 0; start < len(stats); start += cols {
		end := min(start+cols, len(stats))
		rowBlocks := stats[start:end]
		hasHint := false
		for _, b := range rowBlocks {
			if san(b.Hint) != "" {
				hasHint = true
				break
			}
		}
		labelCells := make([]string, len(rowBlocks))
		valueCells := make([]string, len(rowBlocks))
		hintCells := make([]string, len(rowBlocks))
		for i, b := range rowBlocks {
			labelCells[i] = th.fitTo(th.Label.Render(th.Trunc(san(b.Label), colW)), colW)
			valueCells[i] = th.fitTo(th.Trunc(renderStatMetric(th, b), colW), colW)
			if hasHint {
				if hint := san(b.Hint); hint != "" {
					hintCells[i] = th.fitTo(th.Text(KindMuted, th.Trunc(hint, colW)), colW)
				} else {
					hintCells[i] = strings.Repeat(" ", colW)
				}
			}
		}
		out = append(out, th.Trunc(strings.Join(labelCells, sep), width))
		out = append(out, th.Trunc(strings.Join(valueCells, sep), width))
		if hasHint {
			out = append(out, th.Trunc(strings.Join(hintCells, sep), width))
		}
	}
	return out
}

func renderStatBlock(th Theme, b probes.CardBlock, width int) []string {
	label := san(b.Label)
	metric := renderStatMetric(th, b)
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

func renderKVListBlockWithState(th Theme, b probes.CardBlock, width int, scope, path string, st *cardRenderState) []string {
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
		for idx, it := range b.Items {
			focused := isKVItemFocused(scope, path, idx, it, st)
			val := san(it.Value)
			if focused {
				if st.focusedLine < 0 {
					st.focusedLine = len(out)
				}
				plain := san(it.Key) + ": " + val
				if it.Copyable {
					plain += " " + th.G("·") + "c"
				}
				out = append(out, th.Trunc(th.Selected.Render(th.Trunc(plain, width)), width))
				continue
			}
			if it.Tone != "" {
				val = th.Text(cardToneKind(it.Tone), val)
			}
			out = append(out, th.Trunc(th.Label.Render(san(it.Key)+":")+" "+val, width))
		}
		return out
	}

	out := make([]string, 0, len(b.Items))
	for idx, it := range b.Items {
		focused := isKVItemFocused(scope, path, idx, it, st)
		kRaw := th.fitTo(san(it.Key), keyW)
		vRaw := san(it.Value)
		if it.Copyable && lipgloss.Width(vRaw)+3 <= valW {
			vRaw += " " + th.G("·") + "c"
		}
		vRaw = th.Trunc(vRaw, valW)
		if focused {
			if st.focusedLine < 0 {
				st.focusedLine = len(out)
			}
			out = append(out, th.Trunc(th.Selected.Render(kRaw+"  "+vRaw), width))
			continue
		}
		k := th.Label.Render(kRaw)
		v := vRaw
		if it.Tone != "" {
			v = th.Text(cardToneKind(it.Tone), v)
		}
		out = append(out, th.Trunc(k+"  "+v, width))
	}
	return out
}

func kvItemFocusKey(scope, path string, idx int) string {
	return fmt.Sprintf("%s\x00kv:%s:%d", scope, path, idx)
}

func isKVItemFocused(scope, path string, idx int, it probes.KVItem, st *cardRenderState) bool {
	return it.Copyable && it.Value != "" && st != nil && st.focusedKey != "" && st.focusedKey == kvItemFocusKey(scope, path, idx)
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

	var out []string
	if plotAvail < 6 {
		// Narrow fallback: put label on row 1, sparkline + latest on row 2.
		plotW := max(4, width-lipgloss.Width(suffix)-1)
		plot := renderSparkPlot(th, b.Values, b.Min, b.Max, plotW, kind)
		if label != "" {
			out = append(out, th.Trunc(th.Label.Render(label), width))
		}
		out = append(out, th.Trunc(plot+" "+th.Text(KindMuted, suffix), width))
	} else {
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
		out = append(out, th.Trunc(strings.Join(parts, " "), width))
	}
	if hint := san(b.Hint); hint != "" {
		out = append(out, th.Text(KindMuted, th.Trunc("  "+hint, width)))
	}
	return out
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

func renderActionBarWithState(th Theme, actions []probes.CardAction, width int, keyPrefix string, st *cardRenderState) []string {
	if len(actions) == 0 || width <= 0 {
		return nil
	}
	var lines []string
	cur := ""
	curW := 0
	for i, act := range actions {
		focused := st != nil && st.focusedKey != "" && st.focusedKey == fmt.Sprintf("%s%d", keyPrefix, i)
		chip := renderActionChipWithFocus(th, act, width, focused)
		cw := lipgloss.Width(chip)
		if cur == "" {
			if focused && st.focusedLine < 0 {
				st.focusedLine = len(lines)
			}
			cur = chip
			curW = cw
			continue
		}
		if curW+1+cw <= width {
			if focused && st.focusedLine < 0 {
				st.focusedLine = len(lines)
			}
			cur += " " + chip
			curW += 1 + cw
		} else {
			lines = append(lines, th.Trunc(cur, width))
			if focused && st.focusedLine < 0 {
				st.focusedLine = len(lines)
			}
			cur = chip
			curW = cw
		}
	}
	if cur != "" {
		lines = append(lines, th.Trunc(cur, width))
	}
	return lines
}

func renderActionChipWithFocus(th Theme, act probes.CardAction, maxW int, focused bool) string {
	glyph := actionGlyph(th, act)
	label := san(act.Label)
	text := "[" + glyph + " " + label + "]"
	if glyph == "" {
		text = "[" + label + "]"
	}
	text = th.Trunc(text, maxW)
	if focused {
		return th.Selected.Render(text)
	}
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
	case "info", "accent", "active":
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

var (
	keyCardNextFocus = key.NewBinding(key.WithKeys("]", "n"), key.WithHelp("]/n", "next action"))
	keyCardPrevFocus = key.NewBinding(key.WithKeys("[", "p"), key.WithHelp("[/p", "prev action"))
	keyCardActivate  = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "run / toggle"))
	keyCardHost      = key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "host"))
)

type probeCardsMsg struct {
	cards   []*probes.CardPayload
	session uint64
}

type probeCardsTickMsg struct {
	gen     int
	session uint64
}

type cardActionDoneMsg struct {
	notice string
}

type cardInteractiveKind int

const (
	cardTargetSection cardInteractiveKind = iota
	cardTargetAction
	cardTargetKVItem
)

type cardInteractiveTarget struct {
	kind         cardInteractiveKind
	key          string
	sectionTitle string
	action       *probes.CardAction
}

type probeCardsSection struct {
	linesSection
	read      func(context.Context) []*probes.CardPayload
	handoff   func([]string) tea.Cmd
	copyFn    func(string) error
	openURLFn func(string) error
	demo      bool

	cards   []*probes.CardPayload
	loaded  bool
	visible bool
	busy    bool
	session uint64
	gen     int

	filter         string
	hostFilter     string
	typing         bool
	focusKey       string
	collapsed      map[string]bool
	pendingConfirm *probes.CardAction
	notice         string

	dataRev      uint64
	indexCache   probeCardsIndexCache
	renderCache  probeCardsRenderCache
	deckRenderCt int
}

type probeCardsIndexKey struct {
	dataRev uint64
	filter  string
	host    string
}

type probeCardsIndexCache struct {
	valid    bool
	key      probeCardsIndexKey
	hosts    []string
	active   string
	filtered []*probes.CardPayload
	targets  []cardInteractiveTarget
}

type probeCardsRenderKey struct {
	dataRev uint64
	width   int
	filter  string
	host    string
	focus   string
}

type probeCardsRenderCache struct {
	valid       bool
	key         probeCardsRenderKey
	lines       []string
	focusedLine int
}

func newProbeCardsSection(read func(context.Context) []*probes.CardPayload) *probeCardsSection {
	return &probeCardsSection{
		linesSection: linesSection{th: DefaultTheme()},
		read:         read,
		copyFn:       osc52Copy,
		openURLFn:    openValidatedBrowserURL,
		collapsed:    make(map[string]bool),
	}
}

func (s *probeCardsSection) SetTheme(t Theme) {
	s.th = t
	s.dataRev++
}
func (s *probeCardsSection) setSession(id uint64) { s.session = id }
func (s *probeCardsSection) setGen(gen int)       { s.gen = gen }
func (s *probeCardsSection) Capturing() bool      { return s.typing || s.pendingConfirm != nil }
func (s *probeCardsSection) typesText() bool      { return s.typing }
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
	if s.pendingConfirm != nil {
		return []key.Binding{keyYes, keyNo}
	}
	idx := s.index()
	out := append(moveBindings(), keyFilter, keyReload)
	if len(idx.hosts) > 1 {
		out = append(out, keyCardHost)
	}
	if len(idx.targets) > 0 {
		out = append(out, keyCardNextFocus, keyCardPrevFocus, keyCardActivate)
	}
	if s.filter != "" || idx.active != "" {
		out = append(out, keyBack)
	}
	return out
}

// probeCardHosts returns the deduplicated, case-insensitively sorted host names
// present across cards, matching SwiftUI ProbeCardDeckView.hosts(in:).
func probeCardHosts(cards []*probes.CardPayload) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, c := range cards {
		if c == nil {
			continue
		}
		raw := strings.TrimSpace(san(c.Host))
		if raw == "" {
			continue
		}
		k := strings.ToLower(raw)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, raw)
	}
	sort.Slice(out, func(i, j int) bool {
		li, lj := strings.ToLower(out[i]), strings.ToLower(out[j])
		if li != lj {
			return li < lj
		}
		return out[i] < out[j]
	})
	return out
}

func (s *probeCardsSection) index() *probeCardsIndexCache {
	k := probeCardsIndexKey{dataRev: s.dataRev, filter: s.filter, host: s.hostFilter}
	if s.indexCache.valid && s.indexCache.key == k {
		return &s.indexCache
	}
	hosts := probeCardHosts(s.cards)
	activeHost := ""
	if s.hostFilter != "" {
		for _, h := range hosts {
			if strings.EqualFold(h, s.hostFilter) {
				activeHost = h
				break
			}
		}
	}
	needle := strings.ToLower(strings.TrimSpace(s.filter))
	filtered := make([]*probes.CardPayload, 0, len(s.cards))
	for _, c := range s.cards {
		if c == nil {
			continue
		}
		if activeHost != "" && !strings.EqualFold(strings.TrimSpace(san(c.Host)), activeHost) {
			continue
		}
		if needle != "" && !probeCardMatchesQuery(c, needle) {
			continue
		}
		filtered = append(filtered, c)
	}
	var targets []cardInteractiveTarget
	for _, c := range filtered {
		scope := cardScopeKey(c)
		s.collectBlockTargets(c.Blocks, 0, scope, "", &targets)
		for i := range c.Actions {
			act := c.Actions[i]
			targets = append(targets, cardInteractiveTarget{
				kind:   cardTargetAction,
				key:    fmt.Sprintf("%s\x00act:footer:%d", scope, i),
				action: &act,
			})
		}
	}
	s.indexCache = probeCardsIndexCache{
		valid:    true,
		key:      k,
		hosts:    hosts,
		active:   activeHost,
		filtered: filtered,
		targets:  targets,
	}
	return &s.indexCache
}

func (s *probeCardsSection) hosts() []string { return s.index().hosts }

func containsFoldProbe(hay, needleLower string) bool {
	if needleLower == "" {
		return true
	}
	if len(hay) == 0 {
		return false
	}
	// Fast path: pure ASCII hay and needle avoids allocating strings.ToLower(hay).
	ascii := true
	for i := 0; i < len(needleLower); i++ {
		if needleLower[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		for i := 0; i < len(hay); i++ {
			if hay[i] >= 0x80 {
				ascii = false
				break
			}
		}
	}
	if ascii {
		nLen := len(needleLower)
		if nLen > len(hay) {
			return false
		}
		c0 := needleLower[0]
		c0U := c0
		if c0 >= 'a' && c0 <= 'z' {
			c0U = c0 - ('a' - 'A')
		}
		last := len(hay) - nLen
		for i := 0; i <= last; i++ {
			b := hay[i]
			if b != c0 && b != c0U {
				continue
			}
			j := 1
			for ; j < nLen; j++ {
				hb := hay[i+j]
				if hb >= 'A' && hb <= 'Z' {
					hb += 'a' - 'A'
				}
				if hb != needleLower[j] {
					break
				}
			}
			if j == nLen {
				return true
			}
		}
		return false
	}
	return strings.Contains(strings.ToLower(hay), needleLower)
}

func probeCardMatchesQuery(c *probes.CardPayload, needleLower string) bool {
	for _, field := range [7]string{c.ID, c.Title, c.Subtitle, c.Host, c.Probe, c.Source, c.Error} {
		if field != "" && containsFoldProbe(field, needleLower) {
			return true
		}
	}
	for _, act := range c.Actions {
		if act.Label != "" && containsFoldProbe(act.Label, needleLower) {
			return true
		}
	}
	return probeBlocksMatchQuery(c.Blocks, 0, needleLower)
}

func probeBlocksMatchQuery(blocks []probes.CardBlock, depth int, needleLower string) bool {
	if depth > probes.MaxCardDepth {
		return false
	}
	for _, b := range blocks {
		for _, field := range [9]string{b.Title, b.Subtitle, b.Label, b.Value, b.Text, b.Unit, b.Delta, b.Display, b.Hint} {
			if field != "" && containsFoldProbe(field, needleLower) {
				return true
			}
		}
		for _, it := range b.Items {
			if (it.Key != "" && containsFoldProbe(it.Key, needleLower)) ||
				(it.Value != "" && containsFoldProbe(it.Value, needleLower)) {
				return true
			}
		}
		for _, col := range b.Columns {
			if col.Label != "" && containsFoldProbe(col.Label, needleLower) {
				return true
			}
		}
		for _, row := range b.Rows {
			for _, cell := range row {
				if cell != "" && containsFoldProbe(cell, needleLower) {
					return true
				}
			}
		}
		if b.Action != nil && b.Action.Label != "" && containsFoldProbe(b.Action.Label, needleLower) {
			return true
		}
		if len(b.Blocks) > 0 && probeBlocksMatchQuery(b.Blocks, depth+1, needleLower) {
			return true
		}
	}
	return false
}

func (s *probeCardsSection) activeHostFilter() string { return s.index().active }

func (s *probeCardsSection) cycleHostFilter() {
	hosts := s.hosts()
	if len(hosts) <= 1 {
		s.hostFilter = ""
		return
	}
	cur := s.activeHostFilter()
	if cur == "" {
		s.hostFilter = hosts[0]
		s.ensureFocus()
		return
	}
	for i, h := range hosts {
		if strings.EqualFold(h, cur) {
			if i+1 < len(hosts) {
				s.hostFilter = hosts[i+1]
			} else {
				s.hostFilter = ""
			}
			s.ensureFocus()
			return
		}
	}
	s.hostFilter = ""
	s.ensureFocus()
}

func (s *probeCardsSection) filteredCards() []*probes.CardPayload {
	return s.index().filtered
}

func (s *probeCardsSection) interactiveTargets() []cardInteractiveTarget {
	return s.index().targets
}

func (s *probeCardsSection) collectBlockTargets(blocks []probes.CardBlock, depth int, scope, prefix string, out *[]cardInteractiveTarget) {
	if depth > probes.MaxCardDepth {
		return
	}
	for i, b := range blocks {
		path := fmt.Sprintf("%s%d", prefix, i)
		switch b.Type {
		case probes.BlockSection:
			secKey := scope + "\x00sec:" + path
			collapsed := b.Collapsed
			if b.Collapsible {
				if ov, ok := s.collapsed[secKey]; ok {
					collapsed = ov
				}
				*out = append(*out, cardInteractiveTarget{
					kind:         cardTargetSection,
					key:          secKey,
					sectionTitle: san(b.Title),
				})
			}
			if !(b.Collapsible && collapsed) {
				s.collectBlockTargets(b.Blocks, depth+1, scope, path+".", out)
			}
		case probes.BlockKVList:
			for idx, it := range b.Items {
				if !it.Copyable || it.Value == "" {
					continue
				}
				act := probes.CardAction{
					Kind:  probes.ActionCopy,
					Label: it.Key,
					Value: it.Value,
				}
				*out = append(*out, cardInteractiveTarget{
					kind:   cardTargetKVItem,
					key:    kvItemFocusKey(scope, path, idx),
					action: &act,
				})
			}
		case probes.BlockAction:
			if b.Action != nil {
				act := *b.Action
				*out = append(*out, cardInteractiveTarget{
					kind:   cardTargetAction,
					key:    fmt.Sprintf("%s\x00act:block:%s:0", scope, path),
					action: &act,
				})
			}
		}
	}
}

func (s *probeCardsSection) ensureFocus() {
	targets := s.interactiveTargets()
	if len(targets) == 0 {
		s.focusKey = ""
		return
	}
	for _, t := range targets {
		if t.key == s.focusKey {
			return
		}
	}
	s.focusKey = targets[0].key
}

func (s *probeCardsSection) moveFocus(delta int) {
	targets := s.interactiveTargets()
	if len(targets) == 0 {
		s.focusKey = ""
		return
	}
	idx := 0
	found := false
	for i, t := range targets {
		if t.key == s.focusKey {
			idx = i
			found = true
			break
		}
	}
	if !found {
		if delta < 0 {
			s.focusKey = targets[len(targets)-1].key
		} else {
			s.focusKey = targets[0].key
		}
		return
	}
	next := (idx + delta) % len(targets)
	if next < 0 {
		next += len(targets)
	}
	s.focusKey = targets[next].key
}

func (s *probeCardsSection) focusedTarget() *cardInteractiveTarget {
	targets := s.interactiveTargets()
	for i := range targets {
		if targets[i].key == s.focusKey {
			return &targets[i]
		}
	}
	return nil
}

func (s *probeCardsSection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.resize(m)
	case probeCardsMsg:
		if m.session != 0 && m.session != s.session {
			return s, nil
		}
		s.cards = m.cards
		s.loaded = true
		s.busy = false
		s.dataRev++
		s.hostFilter = s.activeHostFilter()
		s.ensureFocus()
	case cardActionDoneMsg:
		s.notice = san(m.notice)
	case probeCardsTickMsg:
		if m.session != s.session || m.gen != s.gen || !s.visible {
			return s, nil
		}
		if s.busy {
			return s, s.tick()
		}
		return s, tea.Batch(s.fetch(), s.tick())
	case tea.KeyMsg:
		if s.pendingConfirm != nil {
			switch {
			case key.Matches(m, keyYes), m.Type == tea.KeyEnter:
				act := *s.pendingConfirm
				s.pendingConfirm = nil
				return s, s.dispatchAction(act)
			case key.Matches(m, keyNo):
				s.pendingConfirm = nil
				s.notice = "canceled"
			}
			return s, nil
		}
		if s.typing {
			s.typeKey(m)
			return s, nil
		}
		s.notice = ""
		switch {
		case key.Matches(m, keyFilter):
			s.typing = true
		case key.Matches(m, keyCardHost):
			s.cycleHostFilter()
		case key.Matches(m, keyBack):
			if s.filter != "" {
				s.filter = ""
				s.ensureFocus()
			} else if s.hostFilter != "" {
				s.hostFilter = ""
				s.ensureFocus()
			}
		case key.Matches(m, keyReload):
			return s, s.fetch()
		case key.Matches(m, keyCardNextFocus):
			s.moveFocus(1)
			s.scrollToFocus()
		case key.Matches(m, keyCardPrevFocus):
			s.moveFocus(-1)
			s.scrollToFocus()
		case key.Matches(m, keyCardActivate):
			return s, s.activateFocused()
		case key.Matches(m, keyPage):
			total := len(s.renderedLines())
			s.scroll.move(pageStep(m, max(s.h-1, 1)), total, s.h)
		default:
			s.scrollKey(m, len(s.renderedLines()))
		}
	}
	return s, nil
}

func (s *probeCardsSection) typeKey(msg tea.KeyMsg) {
	switch msg.Type {
	case tea.KeyEnter:
		s.typing = false
	case tea.KeyEsc:
		s.typing, s.filter = false, ""
	case tea.KeyCtrlU:
		s.filter = ""
	case tea.KeyCtrlW:
		r := []rune(s.filter)
		n := len(r)
		for n > 0 && (r[n-1] == ' ' || r[n-1] == '\t') {
			n--
		}
		for n > 0 && r[n-1] != ' ' && r[n-1] != '\t' {
			n--
		}
		s.filter = string(r[:n])
	case tea.KeyBackspace:
		s.filter = dropLast(s.filter)
	case tea.KeyRunes, tea.KeySpace:
		s.filter = typedQuery(s.filter, msg)
	}
	s.ensureFocus()
}

func (s *probeCardsSection) activateFocused() tea.Cmd {
	t := s.focusedTarget()
	if t == nil {
		return nil
	}
	if t.kind == cardTargetSection {
		cur := s.isSectionCollapsed(t.key)
		if s.collapsed == nil {
			s.collapsed = make(map[string]bool)
		}
		s.collapsed[t.key] = !cur
		s.dataRev++
		state := "expanded"
		if !cur {
			state = "collapsed"
		}
		if t.sectionTitle != "" {
			s.notice = t.sectionTitle + " " + state
		}
		s.ensureFocus()
		return nil
	}
	if t.action == nil {
		return nil
	}
	if t.action.Confirm {
		cp := *t.action
		s.pendingConfirm = &cp
		return nil
	}
	return s.dispatchAction(*t.action)
}

func (s *probeCardsSection) isSectionCollapsed(secKey string) bool {
	if ov, ok := s.collapsed[secKey]; ok {
		return ov
	}
	for _, c := range s.filteredCards() {
		scope := cardScopeKey(c)
		if found, val := findSectionCollapsed(c.Blocks, 0, scope, "", secKey); found {
			return val
		}
	}
	return false
}

func findSectionCollapsed(blocks []probes.CardBlock, depth int, scope, prefix, target string) (bool, bool) {
	if depth > probes.MaxCardDepth {
		return false, false
	}
	for i, b := range blocks {
		path := fmt.Sprintf("%s%d", prefix, i)
		if b.Type == probes.BlockSection {
			secKey := scope + "\x00sec:" + path
			if secKey == target {
				return true, b.Collapsed
			}
			if found, val := findSectionCollapsed(b.Blocks, depth+1, scope, path+".", target); found {
				return true, val
			}
		}
	}
	return false, false
}

func (s *probeCardsSection) dispatchAction(act probes.CardAction) tea.Cmd {
	switch act.Kind {
	case probes.ActionRefresh:
		s.notice = "Refreshing cards..."
		return s.fetch()
	case probes.ActionCopy:
		val := act.Value
		if val == "" {
			s.notice = "nothing to copy"
			return nil
		}
		copyFn := s.copyFn
		if copyFn == nil {
			copyFn = osc52Copy
		}
		label := san(act.Label)
		return func() tea.Msg {
			if err := copyFn(val); err != nil {
				return cardActionDoneMsg{notice: "copy failed: " + err.Error()}
			}
			return cardActionDoneMsg{notice: "Copied " + label}
		}
	case probes.ActionOpenURL:
		raw := strings.TrimSpace(act.URL)
		if !isSafeHTTPURL(raw) {
			s.notice = "blocked unsafe URL"
			return nil
		}
		if s.demo {
			s.notice = "Demo: open " + san(raw)
			return nil
		}
		openFn := s.openURLFn
		if openFn == nil {
			openFn = openValidatedBrowserURL
		}
		return func() tea.Msg {
			if err := openFn(raw); err != nil {
				return cardActionDoneMsg{notice: "open URL failed: " + err.Error()}
			}
			return cardActionDoneMsg{notice: "Opened " + san(raw)}
		}
	case probes.ActionRexFocus:
		target := strings.TrimSpace(act.Target)
		if !core.ValidHandoffHost(target) && !isSafeRexTarget(target) {
			s.notice = "unsafe rex target"
			return nil
		}
		argv := []string{"rex", "focus", target}
		if s.demo {
			s.notice = "Demo: " + strings.Join(argv, " ")
			return nil
		}
		if s.handoff != nil {
			return s.handoff(argv)
		}
		s.notice = "no handoff available for " + strings.Join(argv, " ")
		return nil
	case probes.ActionPigeonCall:
		if s.demo {
			s.notice = fmt.Sprintf("Demo: pigeon %s %s", san(act.Machine), san(act.Action))
			return nil
		}
		s.notice = fmt.Sprintf("pigeon_call %s:%s queued", san(act.Machine), san(act.Action))
		return nil
	default:
		s.notice = "unsupported action: " + san(string(act.Kind))
		return nil
	}
}

func isSafeHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	return u.Host != "" && u.User == nil
}

func isSafeRexTarget(s string) bool {
	if s == "" || len(s) > probes.MaxActionTargetLen || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}

func osc52Copy(val string) error {
	encoded := base64.StdEncoding.EncodeToString([]byte(val))
	_, err := fmt.Fprintf(os.Stdout, "\x1b]52;c;%s\x07", encoded)
	return err
}

func openValidatedBrowserURL(raw string) error {
	if !isSafeHTTPURL(raw) {
		return fmt.Errorf("unsafe URL")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", raw)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", raw)
	default:
		cmd = exec.Command("xdg-open", raw)
	}
	return cmd.Start()
}

func renderHostPills(th Theme, hosts []string, activeHost string, width int) string {
	if len(hosts) <= 1 || width <= 0 {
		return ""
	}
	pill := func(label string, active bool) string {
		text := "[" + label + "]"
		if active {
			return th.Selected.Render(text)
		}
		return th.Text(KindMuted, text)
	}
	parts := make([]string, 0, len(hosts)+2)
	parts = append(parts, th.Label.Render("host:"))
	parts = append(parts, pill("All", activeHost == ""))
	for _, h := range hosts {
		parts = append(parts, pill(h, strings.EqualFold(h, activeHost)))
	}
	return th.Trunc(strings.Join(parts, " "), width)
}

func (s *probeCardsSection) scrollToFocus() {
	if s.focusKey == "" || s.h <= 0 {
		return
	}
	lines, headerLen, focusedLine := s.renderedLinesWithFocus()
	if focusedLine < 0 {
		return
	}
	target := headerLen + focusedLine
	visRows := rows(len(lines), s.h)
	if visRows <= 0 {
		return
	}
	if target < s.scroll.off {
		s.scroll.off = target
	} else if target >= s.scroll.off+visRows {
		s.scroll.off = target - visRows + 1
	}
	s.scroll.off = max(0, min(s.scroll.off, max(len(lines)-visRows, 0)))
}

func (s *probeCardsSection) renderedLines() []string {
	lines, _, _ := s.renderedLinesWithFocus()
	return lines
}

func (s *probeCardsSection) renderedLinesWithFocus() (all []string, headerLen int, focusedLine int) {
	w := s.width()
	if !s.loaded && s.busy {
		return panel(s.th, "Probe Cards", []string{s.th.Text(KindMuted, "Loading probe cards...")}, w, 0, true), 0, -1
	}
	idx := s.index()
	var header []string
	if len(idx.hosts) > 1 {
		if pills := renderHostPills(s.th, idx.hosts, idx.active, w); pills != "" {
			header = append(header, pills)
		}
	}
	if s.typing || s.filter != "" {
		prompt := "/" + s.filter
		if s.typing {
			prompt += "_"
		}
		header = append(header, s.th.Text(KindAccent, s.th.Trunc("filter: "+prompt, w)))
	}
	if s.pendingConfirm != nil {
		msg := fmt.Sprintf("Confirm %q? [y] apply  [n/esc] cancel", san(s.pendingConfirm.Label))
		header = append(header, s.th.BoldText(KindWarn, s.th.Trunc(msg, w)))
	} else if s.notice != "" {
		header = append(header, s.th.Text(KindOK, s.th.Trunc(s.notice, w)))
	}

	key := probeCardsRenderKey{
		dataRev: s.dataRev,
		width:   w,
		filter:  s.filter,
		host:    idx.active,
		focus:   s.focusKey,
	}
	var lines []string
	focusedLine = -1
	if s.renderCache.valid && s.renderCache.key == key {
		lines = s.renderCache.lines
		focusedLine = s.renderCache.focusedLine
	} else {
		cards := idx.filtered
		st := &cardRenderState{focusedKey: s.focusKey, focusedLine: -1, collapsed: s.collapsed}
		lines = renderProbeCardDeckLinesWithState(s.th, cards, w, st)
		focusedLine = st.focusedLine
		if len(lines) == 0 {
			msg := "No custom probe cards reported."
			switch {
			case idx.active != "" && s.filter != "":
				msg = fmt.Sprintf("No probe cards on %q match %q.", san(idx.active), san(s.filter))
			case idx.active != "":
				msg = fmt.Sprintf("No probe cards reported for host %q.", san(idx.active))
			case s.filter != "":
				msg = fmt.Sprintf("No probe cards match %q.", san(s.filter))
			}
			lines = panel(s.th, "Probe Cards", []string{s.th.Text(KindMuted, msg)}, w, 0, true)
		}
		s.renderCache = probeCardsRenderCache{valid: true, key: key, lines: lines, focusedLine: focusedLine}
		s.deckRenderCt++
	}
	if len(header) == 0 {
		return lines, 0, focusedLine
	}
	out := make([]string, 0, len(header)+len(lines))
	out = append(out, header...)
	out = append(out, lines...)
	return out, len(header), focusedLine
}

func (s *probeCardsSection) View() string {
	return s.render(s.renderedLines())
}
