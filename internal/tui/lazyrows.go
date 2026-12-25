package tui

import "github.com/charmbracelet/lipgloss"

// lazyRows is renderRows for a list that may be thousands of rows long: the column widths still come
// from every row, but only the rows on screen are built, styled and laid out.
type lazyRows struct {
	tb     table
	cursor int
	// raw is a cell's text before san, and how many cells of fixed text (a glyph, a marker) sit beside
	// it. It is asked for every row until the column cannot get wider, so it must be cheap.
	raw func(row, col int) (text string, extra int)
	// cells are a row's finished cells: the plain ones when it is selected, else the styled ones.
	cells func(row int, selected bool) []string
}

// draw fills dst, one line per row, for the rows in [lo, hi); the others are off screen and stay blank.
func (r lazyRows) draw(th Theme, iw int, dst []string, lo, hi int) {
	lo, hi = max(lo, 0), min(hi, len(dst))
	if lo >= hi {
		return
	}
	widths := r.fit(max(iw-2, 1), len(dst))
	for i := lo; i < hi; i++ {
		if i == r.cursor {
			dst[i] = th.Selected.Render(padTo(th.Trunc(th.GS("▸ ")+r.tb.rowT(th, widths, r.cells(i, true)), iw), iw))
			continue
		}
		dst[i] = "  " + r.tb.rowT(th, widths, r.cells(i, false))
	}
}

// fit is table.fitRows for n rows. A column stops being measured once it is as wide as it may get, and
// a cell with no more bytes than the widest so far is never measured: text is at most a cell per byte.
func (r lazyRows) fit(w, n int) []int {
	cols := append([]column(nil), r.tb.cols...)
	for c := range cols {
		least := max(cols[c].min, 1)
		most := max(cols[c].max, least)
		widest := 1
		for i := 0; i < n && widest < most; i++ {
			if s, extra := r.raw(i, c); len(s)+extra > widest {
				widest = max(widest, lipgloss.Width(san(s))+extra)
			}
		}
		cols[c].min = min(least, widest)
		if cols[c].max > 0 {
			cols[c].max = max(min(cols[c].max, widest), cols[c].min)
		}
	}
	return table{cols: cols, gap: r.tb.gap}.fit(w)
}
