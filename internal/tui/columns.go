package tui

import (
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
	var minsArr, orderArr, openArr [12]int
	var mins, order, open []int
	if len(cols) <= len(minsArr) {
		mins = minsArr[:len(cols)]
		order = orderArr[:len(cols)]
		open = openArr[:0]
	} else {
		mins = make([]int, len(cols))
		order = make([]int, len(cols))
	}
	for i, c := range cols {
		mins[i] = max(c.min, 1)
		order[i] = i
	}
	// Stable insertion sort by priority (tables have 2-10 columns; avoids sort.SliceStable closure allocs).
	for i := 1; i < len(order); i++ {
		idx := order[i]
		p := cols[idx].prio
		j := i - 1
		for j >= 0 && cols[order[j]].prio > p {
			order[j+1] = order[j]
			j--
		}
		order[j+1] = idx
	}

	n := len(order)
	needSum := gap * (n - 1)
	for _, i := range order {
		needSum += mins[i]
	}
	for n > 1 && needSum > w {
		n--
		needSum -= mins[order[n]] + gap
	}
	if n == 1 && mins[order[0]] > w { // even the most important column does not fit: squeeze it
		out[order[0]] = w
		return out
	}
	extra := w - needSum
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
// to keep columns the detail repeats. widest is the width of each column's widest cell (widestCells).
func (t table) favor(i, keep, want, w int, widest []int) table {
	cols := append([]column(nil), t.cols...)
	room := w
	for j := range cols {
		if j == i || cols[j].prio > keep {
			continue
		}
		most := max(widest[j], 1)
		cols[j].min = max(cols[j].min, min(cols[j].max, most))
		room -= min(cols[j].min, most) + t.gap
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
	cols, gap := t.cols, max(t.gap, 0)
	total := 0
	kept := 0
	for i := range cols {
		if i < len(widths) && widths[i] > 0 {
			if i < len(cells) {
				total += max(len(cells[i]), widths[i])
			} else {
				total += widths[i]
			}
			kept++
		}
	}
	if kept == 0 {
		return ""
	}
	if kept > 1 && gap > 0 {
		total += gap * (kept - 1)
	}
	var b strings.Builder
	b.Grow(total)
	first := true
	for i, c := range cols {
		if i >= len(widths) || widths[i] <= 0 {
			continue
		}
		if !first && gap > 0 {
			writeSpaces(&b, gap)
		}
		first = false
		cell := ""
		if i < len(cells) {
			cell = cells[i]
		}
		cell = th.Trunc(cell, widths[i])
		pad := widths[i] - displayWidth(cell)
		if c.right {
			if pad > 0 {
				writeSpaces(&b, pad)
			}
			b.WriteString(cell)
		} else {
			b.WriteString(cell)
			if pad > 0 {
				writeSpaces(&b, pad)
			}
		}
	}
	return b.String()
}

// cellWidth is lipgloss.Width of one cell. Text of plain ASCII, which is most of what a list measures, is
// counted without parsing it.
func cellWidth(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] > '~' {
			return lipgloss.Width(s)
		}
	}
	return len(s)
}

// fitRows is fit for a table whose rows are known: a column never gets more room than its widest
// cell, and its minimum shrinks to that, so short content neither wastes width nor forces a column
// to be dropped. Unbounded columns still take the slack.
func (t table) fitRows(w int, rows [][]string) []int { return t.fitWidest(w, t.widestCells(rows)) }

// widestCells is the width of the widest cell of each column.
func (t table) widestCells(rows [][]string) []int {
	widest := make([]int, len(t.cols))
	for _, r := range rows {
		for i := 0; i < len(r) && i < len(widest); i++ {
			widest[i] = max(widest[i], cellWidth(r[i]))
		}
	}
	return widest
}

// fitWidest is fitRows for rows already measured: widest is the width of each column's widest cell.
func (t table) fitWidest(w int, widest []int) []int {
	cols := append([]column(nil), t.cols...)
	for i := range cols {
		most := max(widest[i], 1)
		cols[i].min = min(max(cols[i].min, 1), most)
		if cols[i].max > 0 {
			cols[i].max = max(min(cols[i].max, most), cols[i].min)
		}
	}
	return table{cols: cols, gap: t.gap}.fit(w)
}
