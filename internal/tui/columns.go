package tui

import (
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// column describes one table column. prio orders importance: 0 is dropped last. A zero max
// means the column may grow without limit and takes the slack left after bounded ones.
type column struct {
	min, max int
	prio     int
	right    bool
}

// table is a set of columns and the gap between them. Keeping the two together means a caller
// cannot lay a row out with a different gap than the one the widths were fitted for.
type table struct {
	cols []column
	gap  int
}

// fit returns a width per column for a table w cells wide with gap cells between kept
// columns; 0 means the column is dropped. Columns drop in reverse priority (ties: rightmost
// first) until the minimums fit; the last column left is squeezed rather than dropped. The
// slack then goes to bounded columns in priority order, and what is left to the unbounded ones.
// Kept widths plus gaps never exceed w.
func (t table) fit(w int) []int {
	cols, gap := t.cols, t.gap
	out := make([]int, len(cols))
	if w <= 0 || len(cols) == 0 {
		return out
	}
	gap = max(gap, 0)
	mins := make([]int, len(cols))
	order := make([]int, len(cols))
	for i, c := range cols {
		mins[i] = max(c.min, 1)
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return cols[order[a]].prio < cols[order[b]].prio })

	n := len(order)
	need := func() int {
		t := gap * (n - 1)
		for _, i := range order[:n] {
			t += mins[i]
		}
		return t
	}
	for n > 1 && need() > w {
		n--
	}
	if n == 1 && mins[order[0]] > w { // even the most important column does not fit: squeeze it
		out[order[0]] = w
		return out
	}
	extra := w - need()
	for _, i := range order[:n] {
		out[i] = mins[i]
	}
	for _, i := range order[:n] {
		if cols[i].max > 0 && extra > 0 {
			add := min(extra, max(cols[i].max, mins[i])-mins[i])
			out[i] += add
			extra -= add
		}
	}
	var open []int
	for _, i := range order[:n] {
		if cols[i].max <= 0 {
			open = append(open, i)
		}
	}
	for k, i := range open {
		share := extra / len(open)
		if k < extra%len(open) {
			share++
		}
		out[i] += share
	}
	return out
}

// favor returns the table with column i given up to want cells before any column with a prio above keep gets
// room. The columns up to keep have the width of their widest cell; when that leaves i less than its own
// minimum, the table is returned as it was. Without it a list beside its detail squeezes the text people read
// to keep columns the detail repeats.
func (t table) favor(i, keep, want, w int, rows [][]string) table {
	cols := append([]column(nil), t.cols...)
	room := w
	for j := range cols {
		if j == i || cols[j].prio > keep {
			continue
		}
		widest := 1
		for _, r := range rows {
			if j < len(r) {
				widest = max(widest, lipgloss.Width(r[j]))
			}
		}
		cols[j].min = max(cols[j].min, min(cols[j].max, widest))
		room -= min(cols[j].min, widest) + t.gap
	}
	if room < cols[i].min {
		return t
	}
	cols[i].min = max(cols[i].min, min(want, room))
	return table{cols: cols, gap: t.gap}
}

// row lays cells out in the widths fit chose. Each cell is cut to its column (cells
// measure by display width, so styled and wide text is safe) and padded, right-aligned where the
// column asks. Cells must already be sanitized.
func (t table) row(widths []int, cells []string) string { return t.rowT(Theme{}, widths, cells) }

// rowT is row with th's ellipsis, so an ASCII theme cuts a cell with a one-cell ASCII mark.
func (t table) rowT(th Theme, widths []int, cells []string) string {
	cols, gap := t.cols, t.gap
	var parts []string
	for i, c := range cols {
		if i >= len(widths) || widths[i] <= 0 {
			continue
		}
		cell := ""
		if i < len(cells) {
			cell = cells[i]
		}
		cell = th.Trunc(cell, widths[i])
		if c.right {
			cell = strings.Repeat(" ", max(widths[i]-lipgloss.Width(cell), 0)) + cell
		} else {
			cell = padTo(cell, widths[i])
		}
		parts = append(parts, cell)
	}
	return strings.Join(parts, strings.Repeat(" ", max(gap, 0)))
}

// fitRows is fit for a table whose rows are known: a column never gets more room than its widest
// cell, and its minimum shrinks to that, so short content neither wastes width nor forces a column
// to be dropped. Unbounded columns still take the slack.
func (t table) fitRows(w int, rows [][]string) []int {
	cols := append([]column(nil), t.cols...)
	for i := range cols {
		widest := 1
		for _, r := range rows {
			if i < len(r) {
				widest = max(widest, lipgloss.Width(r[i]))
			}
		}
		cols[i].min = min(max(cols[i].min, 1), widest)
		if cols[i].max > 0 {
			cols[i].max = max(min(cols[i].max, widest), cols[i].min)
		}
	}
	return table{cols: cols, gap: t.gap}.fit(w)
}
