package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// The kanban view renders core's typed board (taskview.Board) and plans card moves with
// taskview.PlanMove; it holds only the cursor and what to show. A move is a write, so it goes the
// one way every Tasks write goes: plan, re-read, confirm screen, single-use apply, audit.

var (
	keyColumn  = key.NewBinding(key.WithKeys("h", "l"), key.WithHelp("h/l", "column"))
	keyMove    = key.NewBinding(key.WithKeys("H", "L"), key.WithHelp("H/L", "move card"))
	keyGroup   = key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "group"))
	keyClosedC = key.NewBinding(key.WithKeys("Z"), key.WithHelp("Z", "closed"))
)

// kbSideMinW is the narrowest a column may be for the columns to sit side by side.
const kbSideMinW = 20

// kanban is the board's view state. The selection is a task id, never an index, so a refresh that
// moves cards between columns keeps the cursor on the same card; col and row only say where to
// land when that card is gone.
type kanban struct {
	sel        string
	col, row   int
	started    bool // the first draw picks the first column that holds a card
	group      string
	showClosed bool
	detail     bool // the selected card in full, instead of the columns
	top        int  // scroll of the active column
	cache      boardCache

	startupChecked bool
	startupQuery   *tasksQuery // local to Kanban until a manual edit or apply
}

func (s *tasksSection) restoreKanbanStartup() {
	if s.kb.startupChecked {
		return
	}
	s.kb.startupChecked = true
	if s.list.text != "" {
		return
	}
	if saved, ok := s.fil.store.Startup(); ok {
		if q, err := query.Parse(saved.Query); err == nil {
			s.kb.startupQuery = &tasksQuery{text: saved.Query, q: q}
		}
	}
}

// boardCache is the last board built. Its key is everything View.Board reads: the snapshot's view (which
// is never changed after it is built, and whose clock is fixed then) and the options. Nothing drawn is
// kept, so the theme and the size are not part of it.
type boardCache struct {
	view  *taskview.View
	opts  taskview.BoardOptions
	rep   core.KanbanReport
	shown []core.KanbanColumn
	byID  map[string][2]int // card ID -> [colIdx, rowIdx] in shown
}

func queryEqual(a, b query.Query) bool {
	if len(a.Words) != len(b.Words) || len(a.Preds) != len(b.Preds) {
		return false
	}
	for i := range a.Words {
		if a.Words[i] != b.Words[i] {
			return false
		}
	}
	for i := range a.Preds {
		ap, bp := a.Preds[i], b.Preds[i]
		if ap.Field != bp.Field || ap.Neg != bp.Neg || ap.Op != bp.Op || ap.Col != bp.Col || !slices.Equal(ap.Values, bp.Values) {
			return false
		}
	}
	return true
}

func boardOptsEqual(a, b taskview.BoardOptions) bool {
	return a.Group == b.Group && a.ShowClosed == b.ShowClosed && queryEqual(a.Query, b.Query)
}

func (s *tasksSection) ensureBoardCache() *boardCache {
	c := &s.kb.cache
	o := taskview.BoardOptions{Query: s.currentQuery().q, Group: s.kb.group, ShowClosed: s.kb.showClosed}
	if c.view == nil || c.view != s.list.view || !boardOptsEqual(c.opts, o) {
		rep := s.list.view.Board(o)
		shown := shownColumns(rep)
		totalCards := 0
		for _, col := range shown {
			totalCards += len(col.Cards)
		}
		byID := make(map[string][2]int, totalCards)
		for ci, col := range shown {
			for ri := range col.Cards {
				byID[col.Cards[ri].ID] = [2]int{ci, ri}
			}
		}
		*c = boardCache{view: s.list.view, opts: o, rep: rep, shown: shown, byID: byID}
	}
	return c
}

// board is the board as it now stands. The footer, the view and every key ask for it, so it is built once
// per snapshot and set of options; callers must not change it.
func (s *tasksSection) board() core.KanbanReport {
	return s.ensureBoardCache().rep
}

// shownColumns are the columns drawn: folded ones (closed, until Z) are a count in the query line.
func shownColumns(rep core.KanbanReport) []core.KanbanColumn {
	var out []core.KanbanColumn
	for _, c := range rep.Columns {
		if !c.Folded {
			out = append(out, c)
		}
	}
	return out
}

// place puts the selection on a card of the report: the selected id when it is still there,
// otherwise the card now at the remembered position, otherwise nothing (an empty column).
func (s *tasksSection) place(cols []core.KanbanColumn) (ci, ri int, card core.KanbanCard, ok bool) {
	k := &s.kb
	if len(cols) == 0 {
		return 0, 0, core.KanbanCard{}, false
	}
	if k.sel != "" {
		// O(1) fast path: selection is still at its remembered (col, row).
		if k.col >= 0 && k.col < len(cols) && k.row >= 0 && k.row < len(cols[k.col].Cards) && cols[k.col].Cards[k.row].ID == k.sel {
			return k.col, k.row, cols[k.col].Cards[k.row], true
		}
		// O(1) cache lookup when cols comes from the cached board.
		if loc, found := k.cache.byID[k.sel]; found && loc[0] < len(cols) && loc[1] < len(cols[loc[0]].Cards) && cols[loc[0]].Cards[loc[1]].ID == k.sel {
			k.col, k.row = loc[0], loc[1]
			return loc[0], loc[1], cols[loc[0]].Cards[loc[1]], true
		}
		// If cols is the exact cached slice and the ID wasn't in byID, it isn't present.
		sameCached := len(cols) == len(k.cache.shown) && len(cols) > 0 && &cols[0] == &k.cache.shown[0]
		if !sameCached {
			for i, c := range cols {
				for j := range c.Cards {
					if c.Cards[j].ID == k.sel {
						k.col, k.row = i, j
						return i, j, c.Cards[j], true
					}
				}
			}
		}
	}
	if !k.started {
		k.started = true
		for i, c := range cols {
			if len(c.Cards) > 0 {
				k.col, k.row = i, 0
				break
			}
		}
	}
	k.col = max(0, min(k.col, len(cols)-1))
	cards := cols[k.col].Cards
	if len(cards) == 0 {
		k.sel = ""
		return k.col, 0, core.KanbanCard{}, false
	}
	k.row = max(0, min(k.row, len(cards)-1))
	k.sel = cards[k.row].ID
	return k.col, k.row, cards[k.row], true
}

// kanbanKey handles the board's keys; false means the key is not the board's.
func (s *tasksSection) kanbanKey(k tea.KeyMsg) (tea.Cmd, bool) {
	l := &s.list
	cols := s.ensureBoardCache().shown
	ci, ri, card, has := s.place(cols)
	kb := &s.kb
	switch {
	case kb.detail:
		switch {
		case key.Matches(k, keyBack):
			kb.detail = false
		case key.Matches(k, keyUp):
			l.dOff = max(0, l.dOff-1)
		case key.Matches(k, keyDown):
			l.dOff++
		case key.Matches(k, keyPage): // the draw clamps it to the text
			l.dOff = max(0, l.dOff+pageStep(k, s.h/2))
		default:
			return nil, false
		}
	case key.Matches(k, keyFilter):
		l.typing = true
	case key.Matches(k, keyColumn):
		d := 1
		if k.String() == "h" {
			d = -1
		}
		kb.col, kb.row, kb.sel, kb.top = max(0, min(ci+d, len(cols)-1)), ri, "", 0
	case key.Matches(k, keyUp):
		if has && ri > 0 {
			kb.sel, kb.row = cols[ci].Cards[ri-1].ID, ri-1
		}
	case key.Matches(k, keyDown):
		if has && ri < len(cols[ci].Cards)-1 {
			kb.sel, kb.row = cols[ci].Cards[ri+1].ID, ri+1
		}
	case key.Matches(k, keyPage): // a card is a few lines tall
		if has {
			kb.row = max(0, min(ri+pageStep(k, s.h/4), len(cols[ci].Cards)-1))
			kb.sel = cols[ci].Cards[kb.row].ID
		}
	case key.Matches(k, keyGroup):
		kb.group = taskview.NextGroup(orStatus(kb.group))
		if kb.group == taskview.GroupStatus {
			kb.group = ""
		}
		kb.col, kb.row, kb.top, kb.started = 0, 0, 0, false
	case key.Matches(k, keyClosedC):
		if orStatus(kb.group) != taskview.GroupStatus {
			s.notice = "closed cards fold into a count only in the status grouping; s cycles the grouping"
			return nil, true
		}
		kb.showClosed = !kb.showClosed
	case key.Matches(k, keyGraph):
		if !has {
			return nil, true
		}
		s.openGraphOn(card.ID)
		return s.graphRefresh(), true
	case key.Matches(k, keyEnter):
		if has {
			kb.detail, l.dOff = true, 0
		}
	case key.Matches(k, keyBack):
		if s.currentQuery().text == "" {
			return nil, false
		}
		s.applyFilter("", query.Query{})
	case key.Matches(k, keyMove):
		d := 1
		if k.String() == "H" {
			d = -1
		}
		return s.kbMove(cols, ci, card, has, d), true
	default:
		return nil, false
	}
	return nil, true
}

// carrySelection keeps the task you were looking at when you leave the board: the List's cursor goes
// to the selected card. (The board itself opens on its first card, whatever the list had selected.)
func (s *tasksSection) carrySelection(from, to taskViewID) {
	switch {
	case from == viewKanban && to != viewKanban && s.kb.sel != "":
		if to == viewList {
			s.selected = s.kb.sel
			s.reanchor(s.ids(), false)
		}
	}
}

// openGraphOn shows the neighborhood of a task chosen on the board (the Graph's own openGraph reads
// the list's cursor).
func (s *tasksSection) openGraphOn(id string) {
	gs := &s.graph
	gs.focus, gs.sel, gs.whole, gs.top = id, id, false, 0
	s.list.cur, s.drilled, s.list.detailFocus = viewGraph, false, false
}

// enterable is whether a card can be moved into the column: the four working statuses and closed.
func enterable(key string) bool { return key == "closed" || slices.Contains(core.TaskStatuses, key) }

func orStatus(g string) string {
	if g == "" {
		return taskview.GroupStatus
	}
	return g
}

// kbMove plans moving the selected card one column over. Nothing is written here: the plan goes to
// the same re-read and confirm screen every Tasks write uses.
func (s *tasksSection) kbMove(cols []core.KanbanColumn, ci int, card core.KanbanCard, has bool, d int) tea.Cmd {
	switch {
	case orStatus(s.kb.group) != taskview.GroupStatus:
		s.notice = "cards move between status columns only: press s until the grouping is status"
		return nil
	case s.applier == nil:
		s.notice = s.noWriteNotice()
		return nil
	case !has:
		s.notice = "no card selected"
		return nil
	}
	to := ci + d
	if card.Status == "closed" && d < 0 { // out of closed there is one place to go: open
		to = -1
		for i, c := range cols {
			if c.Key == "open" {
				to = i
			}
		}
	}
	if card.Status != "closed" || d > 0 { // stepping skips columns a card cannot enter (a custom status is move-out-only)
		for to >= 0 && to < len(cols) && !enterable(cols[to].Key) {
			to += d
		}
	}
	if to < 0 || to >= len(cols) {
		s.notice = "no column that way"
		return nil
	}
	row, ok := s.list.view.Row(card.ID)
	if !ok {
		s.notice = "that card is no longer in the tracker: refresh with r"
		return nil
	}
	ch, err := taskview.PlanMove(row, cols[to].Key)
	if err == nil {
		_, err = core.PlanTaskChange(s.writer, ch)
	}
	if err != nil {
		s.notice = core.Sanitize(err.Error())
		return nil
	}
	s.op, s.target, s.plan, s.formErr = ch.Op, rowTask(row), core.WritePlan{}, ""
	return s.beginConfirm(ch)
}

func (s *tasksSection) kanbanBindings() []key.Binding {
	enter, back := keyEnter, keyBack
	enter.SetEnabled(len(s.board().Columns) > 0)
	back.SetEnabled(s.kb.detail || s.currentQuery().text != "")
	if s.kb.detail {
		return []key.Binding{key.NewBinding(key.WithKeys("up", "k", "down", "j"), key.WithHelp("↑/↓", "scroll")), back}
	}
	return []key.Binding{keyMove, keyColumn, moveBindings()[0], enter, keyGroup, keyClosedC, keyGraph, keyFilter, keyView, back}
}

// ---- drawing ----

// cardMarks are the dependency marks of a card: ⊘N held by N unfinished tasks, →N holds N.
func cardMarks(th Theme, k core.KanbanCard) string {
	var p string
	switch {
	case k.BlockedBy > 0:
		p = th.G("⊘") + strconv.Itoa(k.BlockedBy)
	case k.Blocked:
		p = th.G("⊘") + th.G("↑")
	}
	if k.Blocks > 0 {
		p += th.G("→") + strconv.Itoa(k.Blocks)
	}
	return p
}

var kbPrioTags = [10]string{"P0", "P1", "P2", "P3", "P4", "P5", "P6", "P7", "P8", "P9"}

// cardLines are a card's two lines, styled (and plain, which the selected card is drawn from).
func (s *tasksSection) cardLines(k core.KanbanCard, byStatus bool) (styled1, plain1, title string) {
	th := s.th
	head := san(k.ID) + " "
	if !byStatus {
		head = th.G1(taskGlyph(k.Status)) + " " + head
	}
	var prio string
	if k.Priority >= 0 && k.Priority < len(kbPrioTags) {
		prio = kbPrioTags[k.Priority]
	} else {
		prio = "P" + strconv.Itoa(k.Priority)
	}
	marks := cardMarks(th, k)
	plain1, styled1 = head+prio, head+prio
	if pk, ok := taskPriorityKind(k.Priority); ok {
		styled1 = head + th.Text(pk, prio)
	}
	if marks != "" {
		plain1 += " " + marks
		if k.Blocked {
			styled1 += " " + th.Text(KindFail, marks)
		} else {
			styled1 += " " + th.Text(KindMuted, marks)
		}
	}
	if k.Assignee != "" {
		plain1 += " " + san(k.Assignee)
		styled1 += " " + th.Text(KindMuted, san(k.Assignee))
	}
	return styled1, plain1, san(k.Title)
}

// columnBody is one column's content: its counts, then three rows per card (two lines and a gap),
// windowed around the selected card when it is the active column. Only the visible window is
// allocated and drawn, even when a column holds tens of thousands of cards.
func (s *tasksSection) columnBody(c core.KanbanColumn, byStatus, active bool, iw, rows int) []string {
	th := s.th
	summaryLine := ""
	first := 0
	if sum := columnSummary(th, c); sum != "" {
		summaryLine = th.Text(KindMuted, s.th.Trunc(sum, iw))
		first = 1
	}
	if len(c.Cards) == 0 {
		var lines []string
		if first == 1 {
			lines = append(lines, summaryLine)
		}
		if s.currentQuery().text != "" { // the query is the only filter the board takes: esc clears it
			lines = append(lines, emptyFilterHint(th, "cards", "esc to clear it", iw)...)
		} else {
			lines = append(lines, th.Text(KindMuted, "no cards"))
		}
		return clipLines(th, lines, rows)
	}
	const cardRows = 3
	cursor, top := 0, 0
	if active {
		top = s.kb.top
		if s.kb.row >= 0 && s.kb.row < len(c.Cards) && c.Cards[s.kb.row].ID == s.kb.sel {
			cursor = first + cardRows*s.kb.row + 1
		} else {
			for i := range c.Cards {
				if c.Cards[i].ID == s.kb.sel {
					cursor = first + cardRows*i + 1
					break
				}
			}
		}
	}
	totalLines := first + cardRows*len(c.Cards)
	lo, hi := windowSpan(totalLines, cursor, rows, top)
	if active {
		s.kb.top = lo
	}
	vis := make([]string, hi-lo, hi-lo+1)
	if first == 1 && lo == 0 && hi > 0 {
		vis[0] = summaryLine
	}
	for i := max(lo-first, 0) / cardRows; i < len(c.Cards) && first+cardRows*i < hi; i++ {
		k := c.Cards[i]
		y0 := first + cardRows*i
		st, pl, title := s.cardLines(k, byStatus)
		var r0, r1 string
		if active && k.ID == s.kb.sel {
			r0 = th.Selected.Render(padTo(s.th.Trunc(s.th.GS("▸ ")+pl, iw), iw))
			r1 = th.Selected.Render(padTo(s.th.Trunc("  "+title, iw), iw))
		} else {
			t := "  " + title
			if k.Status == "closed" {
				t = th.Text(KindMuted, t)
			}
			r0, r1 = "  "+st, t
		}
		if y0 >= lo && y0 < hi {
			vis[y0-lo] = r0
		}
		if y1 := y0 + 1; y1 >= lo && y1 < hi {
			vis[y1-lo] = r1
		}
	}
	if hidden := totalLines - (hi - lo); hidden > 0 && rows >= 2 {
		vis = append(vis, th.moreMarker(hidden))
	}
	return vis
}

// columnSummary is the WIP counts of a column: urgent (P0 and P1) and held by a dependency.
func columnSummary(th Theme, c core.KanbanColumn) string {
	var p []string
	if c.P0P1 > 0 {
		p = append(p, fmt.Sprintf("%d urgent", c.P0P1))
	}
	if c.Blocked > 0 {
		p = append(p, fmt.Sprintf("%d held", c.Blocked))
	}
	return strings.Join(p, " "+th.G("·")+" ")
}

// kbQueryLine is the row under the view strip: the grouping, the folded closed count and the
// query on the left, how many tasks match on the right (or what is wrong with the query).
func (s *tasksSection) kbQueryLine(rep core.KanbanReport, w int) string {
	th, current := s.th, s.currentQuery()
	left := th.Text(KindMuted, "group: "+rep.Group)
	switch {
	case rep.ClosedHidden > 0:
		left += th.Text(KindMuted, fmt.Sprintf(" %s closed %d hidden (Z)", th.G("·"), rep.ClosedHidden))
	case s.kb.showClosed && rep.Group == taskview.GroupStatus:
		left += th.Text(KindMuted, " "+th.G("·")+" closed shown (Z)")
	}
	left += " " + th.G("·") + " "
	if current.text == "" && !s.list.typing {
		left += th.Text(KindMuted, "/ to filter")
	} else {
		left += th.Text(KindAccent, "/") + san(current.text)
		if s.list.typing {
			left += th.G("▏")
		}
	}
	right := th.Text(KindMuted, fmt.Sprintf("%d of %d", rep.Shown+rep.ClosedHidden, rep.Total))
	if current.qerr != nil {
		right = th.Text(KindFail, san(current.qerr.Msg)+fmt.Sprintf(" (col %d)", current.qerr.Col))
	}
	if lipgloss.Width(left)+1+lipgloss.Width(right) > w {
		if current.qerr != nil {
			return s.th.Trunc(right, w)
		}
		left = s.th.Trunc(left, max(w-lipgloss.Width(right)-1, 12))
	}
	gap := max(w-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return s.th.Trunc(left+strings.Repeat(" ", gap)+right, w)
}

// tabStrip is the narrow layout's row of columns, the active one in brackets so it reads without
// color; when they do not all fit it keeps a window around the active one with ‹ and › marks.
func (s *tasksSection) tabStrip(cols []core.KanbanColumn, active, w int) string {
	th := s.th
	item := func(i int) (string, int) {
		name := fmt.Sprintf("%s %d", san(cols[i].Title), cols[i].Count)
		if i == active {
			return th.Title.Render("[" + name + "]"), lipgloss.Width(name) + 2
		}
		return " " + name + " ", lipgloss.Width(name) + 2
	}
	build := func(lo, hi int) (string, int) {
		var b strings.Builder
		width := 0
		if lo > 0 {
			b.WriteString(th.G("‹"))
			width++
		}
		for i := lo; i <= hi; i++ {
			it, iw := item(i)
			if i > lo {
				b.WriteString(th.G("│"))
				width++
			}
			b.WriteString(it)
			width += iw
		}
		if hi < len(cols)-1 {
			b.WriteString(th.G("›"))
			width++
		}
		return b.String(), width
	}
	lo, hi := 0, len(cols)-1
	for {
		out, width := build(lo, hi)
		if width <= w || lo == hi {
			return s.th.Trunc(out, w)
		}
		if active-lo > hi-active { // drop the far end
			lo++
		} else {
			hi--
		}
	}
}

// kanbanView is the board: the view strip, the query line, then the columns side by side from
// bpWide columns (when each gets kbSideMinW), else a tab strip with one column at a time.
func (s *tasksSection) kanbanView() (out string) {
	// A board that cannot be drawn must not take the whole TUI down: say so and keep the keys alive.
	defer func() {
		if recover() != nil {
			out = joinLines([]string{s.th.Trunc(s.th.Text(KindWarn, "the board could not be drawn: press v for another view or r to refresh"), s.width())})
		}
	}()
	th, w := s.th, s.width()
	l := &s.list
	bc := s.ensureBoardCache()
	rep := bc.rep
	h := s.bodyH(s.noticeText())
	panelH := h
	if h > 0 {
		panelH = max(h-2, 1)
	}
	body := []string{s.strip(w), s.kbQueryLine(rep, w)}
	cols := bc.shown
	ci, _, card, has := s.place(cols)
	byStatus := rep.Group == taskview.GroupStatus
	rowsOf := func(ph int) int { // content rows of a panel panelH tall
		if ph > 0 {
			return max(ph-panelChromeH, 1)
		}
		return 12
	}
	switch {
	case rep.Total == 0:
		body = append(body, panel(th, "Kanban", padRows(wrap(th.Text(KindMuted, s.emptyTasksHint()), innerW(w)), rowsOf(panelH)), w, panelH, true)...)
	case len(cols) == 0:
		hint := "no cards in this grouping: press s for another grouping, or esc to clear the filter"
		body = append(body, panel(th, "Kanban", padRows(wrap(th.Text(KindMuted, hint), max(w-panelChromeW, 1)), rowsOf(panelH)), w, panelH, true)...)
	case s.kb.detail && has:
		d, _ := s.list.view.Detail(card.ID)
		rows := rowsOf(panelH)
		dl, off := scrollWindow(th, s.detailLines(d, max(w-panelChromeW, 1)), l.dOff, rows)
		l.dOff = off
		body = append(body, panel(th, san(card.ID), padRows(dl, rows), w, panelH, true)...)
	case w >= bpWide && w/len(cols) >= kbSideMinW:
		// side by side: no gap, the panels share the width, the last takes the remainder
		ph := panelH
		var panels [][]string
		for i, c := range cols {
			cw := w / len(cols)
			if i < w%len(cols) {
				cw++
			}
			rows := rowsOf(ph)
			title := fmt.Sprintf("%s %d", san(c.Title), c.Count)
			panels = append(panels, panel(th, title, padRows(s.columnBody(c, byStatus, i == ci, max(cw-panelChromeW, 1), rows), rows), cw, ph, i == ci))
		}
		body = append(body, joinPanels(panels)...)
	default:
		body = append(body, s.tabStrip(cols, ci, w))
		ph := panelH
		if ph > 0 {
			ph = max(ph-1, 1)
		}
		rows := rowsOf(ph)
		c := cols[ci]
		title := fmt.Sprintf("%s  %d", san(c.Title), c.Count)
		body = append(body, panel(th, title, padRows(s.columnBody(c, byStatus, true, max(w-panelChromeW, 1), rows), rows), w, ph, true)...)
	}
	if n := s.noticeText(); n != "" {
		body = append(body, noticeLine(th, w, n)...)
	}
	return joinLines(body)
}

// joinPanels puts equally tall panels side by side, row by row.
func joinPanels(ps [][]string) []string {
	if len(ps) == 0 {
		return nil
	}
	if len(ps) == 1 {
		return ps[0]
	}
	out := make([]string, len(ps[0]))
	var b strings.Builder
	for i := range out {
		total := 0
		for _, p := range ps {
			if i < len(p) {
				total += len(p[i])
			}
		}
		b.Reset()
		b.Grow(total)
		for _, p := range ps {
			if i < len(p) {
				b.WriteString(p[i])
			}
		}
		out[i] = b.String()
	}
	return out
}

// opVerb is the past tense the notice after a write uses.
func opVerb(op core.TaskOp) string {
	switch op {
	case core.TaskCreate:
		return "created"
	case core.TaskUpdate:
		return "updated"
	case core.TaskClose:
		return "closed"
	case core.TaskReopen:
		return "reopened"
	case core.TaskLabelAdd:
		return "labeled"
	case core.TaskLabelRemove:
		return "unlabeled"
	case core.TaskPriority:
		return "reprioritized"
	case core.TaskAssign:
		return "assigned"
	case core.TaskDepAdd:
		return "linked"
	case core.TaskDepRemove:
		return "unlinked"
	case core.TaskAddComment:
		return "commented on"
	}
	return string(op) + "d"
}
