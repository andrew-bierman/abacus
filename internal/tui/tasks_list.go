package tui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// nowFn is the clock of the Tasks views (ages, staleness); tests replace it so goldens are stable.
var nowFn = time.Now

var (
	keySort   = key.NewBinding(key.WithKeys("s", "S"), key.WithHelp("s/S", "sort"))
	keyPreset = key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "quick filter"))
	keyView   = key.NewBinding(key.WithKeys("v", "V"), key.WithHelp("v", "view"))
)

// taskSnapshotMsg is the answer to a snapshot read of the whole tracker.
type taskSnapshotMsg struct {
	snap    core.TaskSnapshot
	err     error
	fp      string // the tracker's change fingerprint just before the read ("" when it has none)
	gen     int    // the tracker generation the read was started for
	session uint64 // the cockpit session the read was started in
}

// tasksList is the state of the Tasks list view: the snapshot and what is derived from it, the
// query being edited, the quick filter and sort, and the detail pane's scroll. All filtering,
// sorting and deriving is taskview's; this holds state and draws.
type tasksList struct {
	view     *taskview.View
	readAt   time.Time
	fallback bool // the list is the recent-changes summary, not the whole tracker
	// depsUnknown: no dependency data (recent changes), so nothing is ready or blocked.
	depsUnknown bool
	snapErr     error
	slow        bool      // the last read timed out or was too large: back off
	slowUntil   time.Time // no timed read before this
	behind      bool      // a read that may predate the user's last write is on screen; a fresh one is out
	warnings    []string

	preset    taskview.Preset
	presetSet bool // the user chose a quick filter, so a new snapshot leaves it alone
	sort      taskview.Sort
	tasksQuery
	typing bool
	rep    core.TaskListReport

	detailFocus bool // wide layout: j/k scroll the detail pane
	dOff        int
	cur         taskViewID
	tree        taskTree // the tree mode of this view (tasks_tree.go)
}

type tasksQuery struct {
	text string
	q    query.Query
	qerr *query.Error
}

func (s *tasksSection) currentQuery() *tasksQuery {
	if s.list.cur == viewKanban && s.kb.startupQuery != nil {
		return s.kb.startupQuery
	}
	return &s.list.tasksQuery
}

func newTasksList() tasksList {
	return tasksList{preset: taskview.PresetOpen, sort: taskview.DefaultSort()}
}

// setSnapshot builds the views from a new snapshot and refreshes the list, keeping the cursor on
// the same task by id.
func (s *tasksSection) setSnapshot(snap core.TaskSnapshot) {
	l := &s.list
	l.view = taskview.Build(snap, nowFn())
	s.loadTree(snap)
	defer s.pruneMarks() // after the view is built: a task the tracker no longer has cannot stay marked
	l.readAt, l.fallback, l.depsUnknown, l.warnings = snap.ReadAt, snap.DepsUnknown, snap.DepsUnknown, snap.Warnings
	if !l.presetSet { // until the user picks one: all for a recent-changes list, else open
		l.preset = taskview.DefaultPreset(snap)
	}
	s.recompute()
}

// recompute refilters and resorts, then puts the cursor back on the selected task.
func (s *tasksSection) recompute() {
	l := &s.list
	if l.view == nil {
		l.rep = core.TaskListReport{}
		return
	}
	was := s.selected
	l.rep = l.view.List(taskview.ListOptions{Query: l.q, Preset: l.preset, Sort: l.sort})
	s.recomputeTree()
	s.climbToListed()
	rows := s.rows()
	s.reanchorFunc(len(rows), func(i int) string { return rows[i].ID }, true)
	if s.kb.detail {
		if _, ok := l.view.Row(s.kb.sel); !ok { // the open card is gone: back to the board, never on to another card
			s.kb.detail = false
			s.moved()
		}
	} else if s.selected != was { // another task's text is read from its top
		s.moved()
	}
	s.settle(len(l.rep.Rows))
	if len(l.rep.Rows) == 0 {
		l.detailFocus = false
	}
}

// rowTask is a list row as the write forms know a task.
func rowTask(r core.TaskRow) core.Task {
	return core.Task{ID: r.ID, Title: r.Title, Status: r.Status, Priority: r.Priority, Type: r.Type, Assignee: r.Assignee, UpdatedAt: r.UpdatedAt}
}

func (s *tasksSection) rows() []core.TaskRow {
	if s.treeOn() {
		return s.list.tree.rows
	}
	return s.list.rep.Rows
}

// detail is the selected task's detail report.
func (s *tasksSection) detail() (core.TaskDetailReport, bool) {
	if s.list.view == nil || s.cursor >= len(s.rows()) {
		return core.TaskDetailReport{}, false
	}
	return s.list.view.Detail(s.rows()[s.cursor].ID)
}

// inDetail is whether j and k scroll the detail pane instead of moving the cursor.
func (s *tasksSection) inDetail() bool {
	return s.list.cur == viewList && (s.drilled || s.list.detailFocus)
}

func (s *tasksSection) moved() { s.list.dOff = 0 }

// listChromeH is the most rows of the body that are not the list's: the view strip, the query line, the
// frame, the heading, the legend and one row kept from the last page.
const listChromeH = 9

// stepRow moves the cursor d rows; the detail then shows another task, from its top.
func (s *tasksSection) stepRow(d int) {
	rows := s.rows()
	s.step(d, len(rows), func(i int) string { return rows[i].ID })
	s.moved()
}

// moveOrScroll is an arrow or a page key: it scrolls the detail when that has the keys, else moves the cursor.
func (s *tasksSection) moveOrScroll(d int) {
	if s.inDetail() {
		s.list.dOff = max(0, s.list.dOff+d) // the draw clamps it to the text
		return
	}
	s.stepRow(d)
}

// selectRow takes a click on a row of the list, which also takes the keys back from the detail beside it.
func (s *tasksSection) selectRow(d int) {
	rows := s.rows()
	if s.listNav.selectRow(d, len(rows), func(i int) string { return rows[i].ID }) {
		s.list.detailFocus = false
		s.moved()
	}
}

// listKey handles the keys of the task views; it reports whether the key was one of them.
func (s *tasksSection) listKey(k tea.KeyMsg) (tea.Cmd, bool) {
	l := &s.list
	if l.typing {
		s.typeKey(k)
		return nil, true
	}
	switch {
	case l.cur == viewList && !s.inDetail() && key.Matches(k, keyMark, keyMarkRange, keyMarkFlip, keyUnmark):
		return nil, s.markKey(k)
	case key.Matches(k, keyView):
		views := s.shownViews()
		n := len(views)
		at := slices.IndexFunc(views, func(v struct {
			id   taskViewID
			name string
		}) bool {
			return v.id == l.cur
		})
		if n < 2 || at < 0 {
			return nil, true
		}
		d := 1
		if k.String() == "V" {
			d = n - 1
		}
		return s.showView(views[(at+d)%n].id), true
	}
	if l.cur == viewKanban {
		if cmd, ok := s.kanbanKey(k); ok {
			return cmd, true
		}
	}
	if l.cur == viewGraph {
		if cmd, ok := s.graphKeys(k); ok {
			return cmd, true
		}
	}
	if l.cur == viewInsights {
		if cmd, ok := s.insKey(k); ok {
			return cmd, true
		}
	}
	if l.cur != viewList {
		// e, x and the workspace jump act on the list's current task, which this view does not show.
		if key.Matches(k, keyEdit, keyClose, keyWorkspace, keyTag, keyUntag, keyAssign, keyPrio, keyBlock, keyUnblock, keyComment) {
			s.notice = "switch to the List view (v) to change or open a task"
			return nil, true
		}
		return nil, false
	}
	switch {
	case key.Matches(k, keyTree) || (s.treeOn() && key.Matches(k, keyFold, keyFoldAll)):
		s.treeKey(k.String())
	case key.Matches(k, keyFilter):
		l.typing = true
	case key.Matches(k, keySort):
		if k.String() == "S" {
			l.sort = l.sort.Flip()
		} else {
			l.sort = l.sort.Next()
		}
		s.recompute()
		s.moved()
	case key.Matches(k, keyGraph):
		s.openGraph()
		return s.graphRefresh(), true
	case key.Matches(k, keyPreset):
		l.preset, l.presetSet = l.preset.Next(l.depsUnknown), true
		if l.depsUnknown {
			s.notice = "ready and blocked need the whole tracker: not available in recent changes"
		}
		s.recompute()
		s.moved()
	case key.Matches(k, keyEnter):
		switch {
		case len(s.rows()) == 0:
		case isStacked(s.width()):
			s.enter(s.width(), len(s.rows()))
		default:
			l.detailFocus = true
		}
		s.moved()
	case key.Matches(k, keyBack):
		switch {
		case s.drilled || l.detailFocus:
			s.back()
			l.detailFocus = false
		case l.text != "":
			s.applyFilter("", query.Query{})
		default:
			return nil, false
		}
		s.moved()
	case key.Matches(k, keyUp):
		s.moveOrScroll(-1)
	case key.Matches(k, keyDown):
		s.moveOrScroll(1)
	case key.Matches(k, keyPage):
		s.moveOrScroll(pageStep(k, s.h-listChromeH))
	default:
		return nil, false
	}
	return nil, true
}

// showView switches the Tasks tab to a view: the one entry both `v` and the `:` prompt use, so a view
// is initialized the same way however it is reached (the drill closes, the board's selected card
// carries to the list, the graph opens on the selected task or card).
func (s *tasksSection) showView(next taskViewID) tea.Cmd {
	if s.viewHidden(next) {
		return nil
	}
	l := &s.list
	prev := l.cur
	l.cur = next
	if next == viewKanban {
		s.restoreKanbanStartup()
	}
	s.drilled, l.detailFocus, s.kb.detail = false, false, false
	s.carrySelection(prev, next)
	if next == viewGraph && prev != viewGraph { // the graph is about the task selected now, not the one it last showed
		if prev == viewKanban && s.kb.sel != "" { // ...and on the board that is the selected card
			s.openGraphOn(s.kb.sel)
		} else {
			s.openGraph()
		}
		return s.graphRefresh()
	}
	return nil
}

// typeKey edits the query: every change filters live, enter keeps the query, esc clears it.
func (s *tasksSection) typeKey(k tea.KeyMsg) {
	l, current := &s.list, s.currentQuery()
	switch k.Type {
	case tea.KeyEsc:
		l.typing = false
		s.applyFilter("", query.Query{})
		return
	case tea.KeyEnter:
		l.typing = false
		return
	case tea.KeyUp:
		s.stepRow(-1)
		return
	case tea.KeyDown:
		s.stepRow(1)
		return
	case tea.KeyBackspace:
		current.text = dropLast(current.text)
	case tea.KeyCtrlU:
		current.text = ""
	case tea.KeyRunes, tea.KeySpace:
		current.text = typedQuery(current.text, k)
	default:
		return
	}
	s.reparse()
}

// reparse parses the query text: a good query filters, a bad one keeps the last good filter and
// shows what is wrong under the cursor's column.
func (s *tasksSection) reparse() {
	current := s.currentQuery()
	q, err := query.Parse(current.text)
	if err != nil {
		if qe, ok := err.(*query.Error); ok {
			current.qerr = qe
		}
		return
	}
	s.applyFilter(current.text, q)
}

func (s *tasksSection) listBindings() []key.Binding {
	enter, back := keyEnter, keyBack
	l := s.list
	inDetail := s.drilled || l.detailFocus
	enter.SetEnabled(!inDetail && len(s.rows()) > 0)
	back.SetEnabled(inDetail || l.text != "")
	if l.typing {
		return []key.Binding{key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "keep")), key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "clear"))}
	}
	if l.cur == viewGraph {
		return s.graphBindings()
	}
	if l.cur == viewKanban {
		return s.kanbanBindings()
	}
	if l.cur == viewInsights {
		return s.insBindings()
	}
	if l.cur != viewList {
		return []key.Binding{keyView}
	}
	if inDetail {
		return []key.Binding{key.NewBinding(key.WithKeys("up", "k", "down", "j"), key.WithHelp("↑/↓", "scroll")), back}
	}
	// The filter, view and sort keys lead: a narrow footer is cut from the right, and these are
	// the ones a new user has to find.
	bs := append([]key.Binding{keyFilter}, s.treeLead()...)
	bs = append(bs, keyView, keySort, enter, back)
	bs = append(bs, s.treeBindings()...)
	return append(bs, keyPreset, keyGraph, moveBindings()[0])
}

// emptyFilterHint is the body of a view that a filter has emptied: it names the key that undoes
// the filter, so the user is not left with an empty panel.
func emptyFilterHint(th Theme, what, undo string, iw int) []string {
	return wrap(th.Text(KindMuted, "No "+what+" match this filter. Press "+undo), iw)
}

// ---- drawing ----

func (s *tasksSection) typeLabel(t string) string {
	if t == "feature" {
		return "feat"
	}
	return t
}

// depCell is the blocked-by and blocks marks of a row: ⊘N held by N unfinished tasks, →N holds N.
func depCell(th Theme, r core.TaskRow) string {
	var p string
	switch {
	case r.BlockedBy > 0:
		p = th.G("⊘") + fmt.Sprint(r.BlockedBy)
	case r.HeldBy != "":
		p = th.G("⊘") + th.G("↑")
	}
	if r.Blocks > 0 {
		p += th.G("→") + fmt.Sprint(r.Blocks)
	}
	return p
}

// task list columns: id, title, status glyph and priority stay (the title takes the slack); the
// dependency marks, then the type and age, then the assignee, then labels go as the width shrinks.
var listTable = table{cols: []column{
	{min: 5, max: 12, prio: 0}, {min: 14, prio: 0}, {min: 2, max: 2, prio: 0}, {min: 2, max: 2, prio: 0},
	{min: 4, max: 4, prio: 1}, {min: 5, max: 5, prio: 2}, {min: 3, max: 4, prio: 2}, {min: 6, max: 6, prio: 3},
}, gap: 1}

// listTitleWant is the room a title gets, when titles are that long, before the type, age, assignee and labels:
// beside the detail, which repeats those, and also alone, where the detail is one enter away.
const listTitleWant = 30

var listHeader = []string{"id", "title", "st", "P", "dep", "type", "age", "who"}

// labelsCol is the last column, drawn from bpUltra columns only (the detail always shows labels).
var labelsCol = column{min: 6, max: 24, prio: 4}

// plainCells appends a row's cells without styling to buf: the columns of listHeader, then the labels from
// bpUltra columns.
func (s *tasksSection) plainCells(buf []string, r core.TaskRow) []string {
	title := san(r.Title)
	if r.ChildTotal > 0 {
		title += fmt.Sprintf(" %d/%d", r.ChildDone, r.ChildTotal)
	}
	buf = append(buf, san(r.ID), title, s.th.G1(taskGlyph(r.Status)), "P"+strconv.Itoa(r.Priority), depCell(s.th, r), s.typeLabel(orDash(r.Type)), orDash(r.Age), orDash(r.Assignee))
	if s.width() >= bpUltra {
		labels := make([]string, len(r.Labels))
		for i, l := range r.Labels {
			labels[i] = san(l)
		}
		buf = append(buf, strings.Join(labels, ","))
	}
	return buf
}

// plainWidths appends to dst the display width of each cell plainCells would make for r, in the same
// order, without building the cells: measuring every row is what a filter keystroke over 20,000 tasks
// costs, and the cells themselves (child counts, priority, dependency marks, joined labels) were
// allocated only to be measured and dropped.
func (s *tasksSection) plainWidths(dst []int, r core.TaskRow) []int {
	title := cellWidth(san(r.Title))
	if r.ChildTotal > 0 {
		title += 2 + intWidth(r.ChildDone) + intWidth(r.ChildTotal) // " done/total"
	}
	// The status glyph (G1(taskGlyph)) and dep glyphs (⊘, ↑, →) are all one display cell in both
	// Unicode and ASCII modes, so counting them directly avoids calling lipgloss.Width on non-ASCII
	// runes once per task.
	dep := 0
	switch {
	case r.BlockedBy > 0:
		dep = 1 + intWidth(r.BlockedBy)
	case r.HeldBy != "":
		dep = 2
	}
	if r.Blocks > 0 {
		dep += 1 + intWidth(r.Blocks)
	}
	dst = append(dst, cellWidth(san(r.ID)), title, 1, 1+intWidth(r.Priority), dep,
		cellWidth(s.typeLabel(orDash(r.Type))), cellWidth(orDash(r.Age)), cellWidth(orDash(r.Assignee)))
	if s.width() >= bpUltra {
		labels := 0
		for i, l := range r.Labels {
			if i > 0 {
				labels++ // the comma
			}
			labels += cellWidth(san(l))
		}
		dst = append(dst, labels)
	}
	return dst
}

// intWidth is len(strconv.Itoa(n)) without making the string.
func intWidth(n int) int {
	w := 1
	if n < 0 {
		w++
		if n == math.MinInt {
			return len(strconv.Itoa(n))
		}
		n = -n
	}
	for n >= 10 {
		n /= 10
		w++
	}
	return w
}

// listCells are one row's cells, styled and plain (the selected row is drawn from the plain ones).
func (s *tasksSection) listCells(r core.TaskRow) (styled, plain []string) {
	th := s.th
	plain = s.plainCells(nil, r)
	styled = slices.Clone(plain)
	styled[2] = s.glyph(r.Status)
	if k, ok := taskPriorityKind(r.Priority); ok {
		styled[3] = th.Text(k, plain[3])
	}
	if r.Blocked {
		styled[4] = th.Text(KindFail, plain[4])
	} else if plain[4] != "" {
		styled[4] = th.Text(KindMuted, plain[4])
	}
	if r.Status == "closed" {
		styled[1] = th.Text(KindMuted, plain[1])
	}
	return styled, plain
}

// listLayout is what drawing one row needs to know about all of them: the columns and the widest cell of
// each. Measuring 20,000 rows is the costly part of a frame, so it is kept until something it was measured
// from changes.
type listLayout struct {
	key    listLayoutKey
	rows   []core.TaskRow // held so the address in key cannot be reused by other rows
	tb     table
	hdr    []string
	widest []int // per column of tb, the heading included
	where  bool  // the last column is the workspace's
}

// listLayoutKey is everything the layout depends on. The rows are made anew by every recompute (snapshot,
// filter, sort, fold, clock-derived ages), never edited, so the first one's address stands for them all; so
// does the workspace report's. The theme counts for its glyphs. The hidden columns and the marks are not
// here: they are applied when a frame is drawn.
type listLayoutKey struct {
	row       *core.TaskRow
	n         int
	tree      bool
	theme     int
	width, iw int
	global    bool
	places    *core.WorkspaceReport
}

// layoutFor is the layout of the current rows (there is at least one) in a panel iw cells wide.
func (s *tasksSection) layoutFor(iw int) *listLayout {
	rows := s.rows()
	k := listLayoutKey{row: &rows[0], n: len(rows), tree: s.treeOn(), theme: s.thGen, width: s.width(), iw: iw, global: s.sc.global}
	if s.ws.has() {
		k.places = s.ws.rep
	}
	if s.layout.key != k {
		s.layout = s.measureRows(k, rows)
	}
	return &s.layout
}

func (s *tasksSection) measureRows(k listLayoutKey, rows []core.TaskRow) listLayout {
	tb, hdr := table{cols: slices.Clone(listTable.cols), gap: listTable.gap}, slices.Clone(listHeader)
	if k.global { // ids read workspace:id
		tb.cols[0].max = 28
	}
	if k.width >= bpUltra {
		tb.cols, hdr = append(tb.cols, labelsCol), append(hdr, "labels")
	}
	if k.tree {
		tb, hdr = s.treeTable(k.iw, tb, hdr)
	}
	widest := make([]int, len(hdr))
	if k.tree { // the tree's guides reshape the cells: measure what treePlain makes
		buf := make([]string, 0, len(hdr))
		for i, r := range rows {
			buf = s.treePlain(tb, s.list.tree.rep.Rows[i], s.plainCells(buf[:0], r))
			for c, cell := range buf {
				widest[c] = max(widest[c], cellWidth(cell))
			}
		}
	} else {
		ws := make([]int, 0, len(hdr))
		for _, r := range rows {
			ws = s.plainWidths(ws[:0], r)
			for c, w := range ws {
				widest[c] = max(widest[c], w)
			}
		}
	}
	for c, h := range hdr {
		widest[c] = max(widest[c], cellWidth(h))
	}
	ly := listLayout{key: k, rows: rows, tb: tb, hdr: hdr, widest: widest}
	if k.places != nil && k.width >= bpUltra {
		w := cellWidth("where")
		for _, r := range rows {
			w = max(w, cellWidth(s.placeCell(r, true)))
		}
		with := table{cols: append(slices.Clone(tb.cols), whereColumn), gap: tb.gap}
		if wide := append(slices.Clone(widest), w); whereFits(listWidths(tb, k.iw, widest), listWidths(with, k.iw, wide), widest[1]) {
			ly.tb, ly.hdr, ly.widest, ly.where = with, append(hdr, "where"), wide, true
		}
	}
	return ly
}

// listWidths is the width of each column of tb in a panel iw cells wide: titles first (table.favor).
func listWidths(tb table, iw int, widest []int) []int {
	inner := max(iw-2, 1) // two cells for the selection marker
	return tb.favor(1, 1, listTitleWant, inner, widest).fitWidest(inner, widest)
}

// whereFits is whether the workspace column, the last of after, may join a list drawn at the widths before:
// every column stays, and the title keeps the room it needs, up to listTitleWant.
func whereFits(before, after []int, widestTitle int) bool {
	for i, n := range before {
		if n > 0 && after[i] == 0 {
			return false
		}
	}
	return after[len(before)] > 0 && after[1] >= min(before[1], widestTitle, listTitleWant)
}

// placeCell is a row's cell in the "where" column.
func (s *tasksSection) placeCell(r core.TaskRow, plain bool) string {
	it, ok := taskItem(rowTask(r))
	return s.ws.place(s.th, it, ok, plain)
}

// rowCells are the cells of row i in ly's columns, styled and plain.
func (s *tasksSection) rowCells(ly *listLayout, i int) (styled, plain []string) {
	r := ly.rows[i]
	styled, plain = s.listCells(r)
	if ly.key.tree {
		styled, plain = s.treeCells(ly.tb, s.list.tree.rep.Rows[i], styled, plain)
	}
	if ly.where {
		styled, plain = append(styled, s.placeCell(r, false)), append(plain, s.placeCell(r, true))
	}
	return styled, plain
}

// listLines is the list panel's content (there is at least one row): a heading, then the rows with the
// cursor row drawn on the selection style, scrolled to the cursor, and the "+N more" marker when some are
// left out. h is the room the list has; h <= 0 draws every row. It keeps the scroll position in s.top.
//
// Only the rows on screen are made and drawn. The column widths come from every row, so they are measured
// once and kept (layoutFor): a frame or a cursor move costs the same for 20,000 tasks as for 40
// (docs/scale.md).
func (s *tasksSection) listLines(iw, h int) []string {
	th := s.th
	ly := s.layoutFor(iw)
	keep := shownCols(ly.hdr, s.ui.Columns["tasks"])
	tb := table{cols: pick(ly.tb.cols, keep), gap: ly.tb.gap}
	widest := pick(ly.widest, keep)
	widths := listWidths(tb, iw, widest)
	n := 1 + len(ly.rows)
	lo, hi := windowSpan(n, s.cursor+1, h, s.top)
	s.top = lo
	lines := make([]string, 0, hi-lo+1)
	for at := lo; at < hi; at++ {
		if at == 0 {
			lines = append(lines, "  "+th.Text(KindMuted, tb.rowT(th, widths, pick(ly.hdr, keep))))
			continue
		}
		i := at - 1
		styled, plain := s.rowCells(ly, i)
		marked := s.mk.set[ly.rows[i].ID]
		if i == s.cursor {
			lead := th.G("▸") + " "
			if marked {
				lead = th.G("▸") + "+"
			}
			lines = append(lines, th.Selected.Render(padTo(th.Trunc(lead+tb.rowT(th, widths, pick(plain, keep)), iw), iw)))
			continue
		}
		lead := "  "
		if marked {
			lead = th.Text(KindAccent, "+") + " "
		}
		lines = append(lines, lead+tb.rowT(th, widths, pick(styled, keep)))
	}
	if hidden := n - (hi - lo); hidden > 0 && h >= 2 {
		lines = append(lines, th.moreMarker(hidden))
	}
	return lines
}

// shownCols are the indexes of the columns whose heading is not in hide (the user's ui.columns setting).
func shownCols(hdr, hide []string) []int {
	keep := make([]int, 0, len(hdr))
	for i, h := range hdr {
		if !slices.Contains(hide, h) {
			keep = append(keep, i)
		}
	}
	return keep
}

// pick is the elements of in at the indexes at.
func pick[T any](in []T, at []int) []T {
	out := make([]T, len(at))
	for i, j := range at {
		out[i] = in[j]
	}
	return out
}

// queryLine is the row under the view strip: the quick filter and the query on the left, how
// many tasks match and the sort on the right, or what is wrong with the query.
func (s *tasksSection) queryLine(w int) string {
	th, l := s.th, s.list
	left := th.Text(KindAccent, "["+string(l.preset)+"]") + " "
	switch {
	case l.text == "" && !l.typing:
		left += th.Text(KindMuted, "/ to filter")
	default:
		left += th.Text(KindAccent, "/") + san(l.text)
		if l.typing {
			left += th.G("▏")
		}
	}
	dir := th.G("↑")
	if l.sort.Desc {
		dir = th.G("↓")
	}
	right := th.Text(KindMuted, fmt.Sprintf("%d of %d %s sort: %s %s", l.rep.Matched, l.rep.Total, th.G("·"), l.sort.Key, dir))
	if l.qerr != nil {
		right = th.Text(KindFail, san(l.qerr.Msg)+fmt.Sprintf(" (col %d)", l.qerr.Col))
	}
	if lipgloss.Width(left)+1+lipgloss.Width(right) > w {
		if l.qerr != nil { // the error outranks the query text
			return s.th.Trunc(right, w)
		}
		left = s.th.Trunc(left, max(w-lipgloss.Width(right)-1, 12))
	}
	gap := max(w-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return s.th.Trunc(left+strings.Repeat(" ", gap)+right, w)
}

// listView is the Tasks list: the view strip, the query line, and the list beside the detail
// (stacked below bpWide, where enter opens the detail full width).
func (s *tasksSection) listView() string {
	th, w := s.th, s.width()
	l := &s.list
	h := s.bodyH(s.noticeText())
	panelH := h
	if h > 0 {
		panelH = max(h-2, 1)
	}
	g := duoLayout(w, panelH)
	title := "Tasks"
	dot := " " + th.G("·") + " "
	if t := san(l.rep.Tracker); t != "" {
		title += dot + t
	}
	if l.fallback {
		title += dot + "recent only"
	}
	if seen := s.seenAt(); !seen.IsZero() && !taskview.Fresh(seen, nowFn(), s.pollEvery()) {
		title += dot + th.Text(KindWarn, "stale "+taskview.Age(seen, nowFn()))
	}
	if m := s.changedMarker(); m != "" {
		title += dot + th.Text(KindAccent, th.GS(m))
	}
	if m := s.marksTitle(); m != "" {
		title += dot + th.Text(KindAccent, m)
	}
	iw := g.listInner()
	rows := g.inner
	if rows <= 0 && h > 0 {
		rows = max(h-4, 1)
	}
	legend := s.legend(iw, rows)
	listRoom := rows - len(legend)
	var list []string
	switch {
	case l.rep.Total == 0:
		list = windowLines(th, wrap(th.Text(KindMuted, s.emptyTasksHint()), iw), 0, listRoom, &s.top)
	case len(l.rep.Rows) == 0:
		undo := "f to change it" // esc clears the query only; the quick filter is f's
		if l.text != "" {
			undo = "esc to clear it"
		}
		list = windowLines(th, emptyFilterHint(th, "tasks", undo, iw), 0, listRoom, &s.top)
	default:
		list = s.listLines(iw, listRoom)
	}
	if len(legend) > 0 { // the legend sits on the last rows of the panel, under the list
		list = append(padRows(list, listRoom), legend...)
	}

	detailTitle, detail := "Task", []string(nil)
	if d, ok := s.detail(); ok {
		detailTitle = san(d.Row.ID)
		if l.detailFocus && g.wide {
			detailTitle += " " + th.G("·") + " scrolling"
		}
		var off int
		dl := s.detailLines(d, max(g.detail-panelChromeW, 1))
		if hl := s.historyLines(d.Row.ID, max(g.detail-panelChromeW, 1)); len(hl) > 0 {
			if s.hist.reveal && s.histLoaded(d.Row.ID) { // H just opened it: put the History heading at the top of the pane, once its lines are in
				l.dOff, s.hist.reveal = len(dl)+1, false
			}
			dl = append(dl, hl...)
		}
		if it, ok := s.selectedItem(); s.ws.has() { // where the task lives, from the optional workspace layer
			if det := s.ws.detail(th, it, ok, 8); len(det) > 1 {
				dl = append(append(dl, "", th.Section("Workspace")), det[1:]...)
			}
		}
		detail, off = scrollWindow(th, dl, l.dOff, rows)
		l.dOff = off
	}
	body := []string{s.strip(w), s.queryLine(w)}
	body = append(body, g.draw(th, title, list, detailTitle, detail, s.drilled)...)
	if n := s.noticeText(); n != "" {
		body = append(body, noticeLine(th, w, n)...)
	}
	return joinLines(body)
}

// legend explains the marks of the list in two muted rows at the foot of the panel, when the panel
// is tall enough to spare them.
func (s *tasksSection) legend(iw, rows int) []string {
	if rows < 10 || s.list.rep.Total == 0 || len(s.rows()) == 0 {
		return nil
	}
	th := s.th
	status := s.th.Trunc(th.Text(KindMuted, th.G("○")+" open "+th.G("◐")+" active "+th.G("●")+" blocked "+th.G("■")+" closed "+th.G("◇")+" deferred"), iw)
	dep := th.G("⊘") + "N held by N " + th.G("·") + " " + th.G("→") + "N holds N " + th.G("·") + " " + th.G("⊘") + th.G("↑") + " held by parent"
	if s.list.depsUnknown {
		return []string{status}
	}
	if s.treeOn() && s.treeLegendWanted(rows) {
		return []string{s.treeLegend(iw), s.th.Trunc(th.Text(KindMuted, dep), iw), status}
	}
	return []string{s.th.Trunc(th.Text(KindMuted, dep), iw), status}
}

// noticeText is the row under the panels: what just happened, else a read problem.
func (s *tasksSection) noticeText() string {
	behind := "this list may not show your last change yet: reading again"
	switch {
	case s.notice != "" && s.list.behind:
		return s.notice + " " + s.th.G("·") + " " + behind
	case s.notice != "":
		return s.notice
	case s.list.behind:
		return behind
	case s.list.slow:
		return "tracker too large to load quickly: showing recent changes only, trying again every 5 minutes (r tries now)"
	case s.list.snapErr != nil && !s.list.fallback:
		return "refresh failed: " + core.Sanitize(s.list.snapErr.Error()) + " (showing the last read)"
	case s.list.snapErr != nil:
		return "the full list could not be read: " + core.Sanitize(s.list.snapErr.Error())
	case len(s.list.warnings) > 0:
		return "the read looks incomplete: " + core.Sanitize(s.list.warnings[0])
	}
	return ""
}

// headingSorts maps a list column heading to the sort it picks.
var headingSorts = map[string]taskview.SortKey{
	"title": taskview.SortTitle, "st": taskview.SortStatus, "P": taskview.SortPriority,
	"dep": taskview.SortDeps, "type": taskview.SortType, "age": taskview.SortCreated,
}

// headingClick sorts the list by the heading at column col of the clicked line, like s: a new key
// starts in its natural direction, the key already in use flips. Only the list's heading row counts.
func (s *tasksSection) headingClick(plain string, col int) bool {
	l := &s.list
	if l.cur != viewList || l.typing || s.inDetail() || s.treeOn() {
		return false
	}
	fields := strings.Fields(strings.NewReplacer("│", " ", "|", " ").Replace(plain)) // the ASCII theme's border is |
	if len(fields) < 2 || fields[0] != "id" || fields[1] != "title" {
		return false
	}
	off := 0
	for _, f := range strings.Fields(plain) {
		at := off + strings.Index(plain[off:], f)
		off = at + len(f)
		if c := lipgloss.Width(plain[:at]); col >= c && col < c+lipgloss.Width(f) {
			k, ok := headingSorts[f]
			if !ok {
				return false
			}
			if k == l.sort.Key {
				l.sort = l.sort.Flip()
			} else {
				l.sort = taskview.Sort{Key: k, Desc: k.DefaultDesc()}
			}
			s.recompute()
			s.moved()
			return true
		}
	}
	return false
}
