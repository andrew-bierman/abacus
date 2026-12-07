package tui

import "github.com/charmbracelet/lipgloss"

// spinFrames is the loading spinner; ASCII terminals get the classic bar.
var (
	spinFrames      = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	spinFramesASCII = []string{"|", "/", "-", `\`}
)

// spinner is the current frame, advancing every 100 ms of wall clock.
func (t Theme) spinner() string {
	f := spinFrames
	if t.ascii {
		f = spinFramesASCII
	}
	return f[int(nowFn().UnixMilli()/100)%len(f)]
}

// centerBody centers each line horizontally in iw cells and the block vertically in rows rows
// (rows <= 0: horizontally only).
func centerBody(lines []string, iw, rows int) []string {
	out := make([]string, 0, max(rows, len(lines)))
	for _, l := range lines {
		out = append(out, lipgloss.PlaceHorizontal(iw, lipgloss.Center, l))
	}
	if gap := rows - len(out); gap > 1 {
		out = append(make([]string, gap/2), out...)
	}
	return out
}

// stateBox is box for a state with nothing to list (loading, not connected, unavailable): the
// panel fills the body height and its text sits in the middle.
func stateBox(th Theme, title string, body []string, w, h int) []string {
	if h < panelMinH {
		return box(th, title, body, w, h)
	}
	iw := innerW(w)
	body = clipWrapped(th, body, h-panelChromeH, iw, th.moreMarker)
	return panel(th, title, padRows(centerBody(body, iw, h-panelChromeH), h-panelChromeH), w, h, true)
}

// loadingView is the one-panel placeholder before a tab's first read arrives.
func loadingView(th Theme, title string, w, h int) string {
	body := []string{th.Text(KindAccent, th.spinner()) + " " + th.Text(KindMuted, th.GS("loading…"))}
	return joinLines(stateBox(th, title, body, w, h))
}
