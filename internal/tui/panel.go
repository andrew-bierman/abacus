package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Panel geometry: a frame needs at least panelMinW x panelMinH cells, and costs panelChromeW
// columns (two borders and two pad spaces) and panelChromeH rows (top and bottom edge).
const (
	panelMinW    = 4
	panelMinH    = 3
	panelChromeW = 4
	panelChromeH = 2
)

// panel draws body inside a rounded frame with the title set into the top edge, w cells wide and
// at most h tall (h <= 0: as tall as the body). Body lines are cut to the inner width and
// clipped to the inner height; the caller owns any "more" marker. The focused panel is marked
// with a title glyph as well as color, so focus survives NO_COLOR. A panel too small to hold a
// frame (under 4 wide or 3 tall) is drawn as plain lines instead of overflowing.
func panel(th Theme, title string, body []string, w, h int, focused bool) []string {
	if w <= 0 {
		return nil
	}
	if w < panelMinW || (h > 0 && h < panelMinH) {
		lines := body
		if title != "" {
			lines = append([]string{title}, body...)
		}
		if h > 0 && len(lines) > h {
			lines = lines[:h]
		}
		out := make([]string, len(lines))
		for i, l := range lines {
			out[i] = th.Trunc(l, w)
		}
		return out
	}
	border, titleStyle := th.Border, th.Header
	if focused {
		border, titleStyle = th.BorderFocus, th.Title
		if title != "" {
			title = th.G("▸") + " " + title
		}
	}
	inner := w - panelChromeW
	if h > 0 && len(body) > h-panelChromeH {
		body = body[:h-panelChromeH]
	}

	span := w - 2 // between the corners
	var top string
	if title != "" && span >= 5 {
		t := th.Trunc(title, span-4)           // "─ " + title + " " + at least one "─"
		dashes := span - 3 - lipgloss.Width(t) // "─", two spaces and the title are already placed
		top = border.Render(th.G("─")) + " " + titleStyle.Render(t) + " " + border.Render(strings.Repeat(th.G("─"), max(dashes, 0)))
	} else {
		top = border.Render(strings.Repeat(th.G("─"), span))
	}
	out := make([]string, 0, len(body)+2)
	out = append(out, border.Render(th.G("╭"))+top+border.Render(th.G("╮")))
	side := border.Render(th.G("│"))
	for _, l := range body {
		out = append(out, side+" "+padTo(th.Trunc(l, inner), inner)+" "+side)
	}
	return append(out, border.Render(th.G("╰")+strings.Repeat(th.G("─"), span)+th.G("╯")))
}
