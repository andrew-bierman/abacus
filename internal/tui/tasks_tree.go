package tui

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/key"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// The tree is a mode of the List view: the same rows, filters and sort, drawn as epics and their
// children. It is the default when the tracker has parent-child links and `T` switches to the flat
// list and back. All building (parents, orphans, cycles, which rows a filter keeps, folds) is
// taskview's; this file keeps the fold choices, saves them and draws.

var (
	keyTree    = key.NewBinding(key.WithKeys("T"), key.WithHelp("T", "tree/flat"))
	keyFold    = key.NewBinding(key.WithKeys("h", "l"), key.WithHelp("h/l", "fold"))
	keyFoldAll = key.NewBinding(key.WithKeys("+", "-"), key.WithHelp("+/-", "all"))
)

// treeBarW is the width of the progress bar of an epic row.
const treeBarW = 4

// The cells the list's other columns and the title are guaranteed beside the tree's branch lines
// and the id: the status and priority cells with the gaps between four columns, the narrowest id,
// and the least title worth showing.
const (
	treeFixed      = 2 + 2 + 3
	treeIDFloor    = 5
	treeTitleFloor = 14
)

// treeIDMax is the widest an id column grows for the dotted ids of nested children.
const treeIDMax = 18

// taskTree is the tree mode's state: the fold choices of the open tracker (kept in abacus's state
// directory, never in the tracker), the user's tree-or-flat choice, and the tree of the current
// snapshot, query and sort.
type taskTree struct {
	store  *core.TreeState // nil keeps nothing across runs
	key    string          // the tracker the folds belong to
	mode   string          // "", "tree" or "flat": the saved choice
	folded map[string]bool
	hier   bool // the snapshot has at least one parent-child link
	rep    core.TaskTreeReport
	rows   []core.TaskRow // rep's rows as the list sees them

	// Cached max guide and id widths for treeTable so cursor moves and redraws are O(1).
	rev       uint64
	statValid bool
	statRev   uint64
	statASCII bool
	statCount int
	guideMax  int
	idMax     int
}

// treeOn is whether the List view is drawn as a tree.
func (s *tasksSection) treeOn() bool {
	l := &s.list
	return l.view != nil && !l.depsUnknown && l.tree.hier && l.tree.mode != "flat"
}

// treeKeyFor names the tracker whose fold state this is: the absolute directory of the project the
// snapshot was read from, never its folder name (two projects can both be called api). Without a
// root (a provider that cannot say) the name is a last resort and is namespaced apart from roots.
func (s *tasksSection) treeKeyFor(snap core.TaskSnapshot) string {
	switch {
	case snap.Root != "":
		return snap.Root
	case s.writer != nil && s.writer.TrackerDir() != "":
		return s.writer.TrackerDir()
	}
	return "unrooted:" + snap.Tracker
}

// loadTree takes the saved choices when a snapshot of another tracker arrives (and the first one).
func (s *tasksSection) loadTree(snap core.TaskSnapshot) {
	t := &s.list.tree
	k := s.treeKeyFor(snap)
	if t.key == k && t.folded != nil {
		return
	}
	saved := t.store.Load(k)
	t.key, t.mode, t.folded = k, saved.View, map[string]bool{}
	for _, id := range saved.Folded {
		t.folded[id] = true
	}
}

// recomputeTree rebuilds the tree from the snapshot under the list's preset, query and sort.
func (s *tasksSection) recomputeTree() {
	l := &s.list
	t := &l.tree
	t.rep, t.rows = core.TaskTreeReport{}, nil
	t.rev++
	t.statValid = false
	t.hier = l.view != nil && l.view.HasHierarchy()
	if !s.treeOn() {
		return
	}
	t.rep = l.view.Tree(taskview.TreeOptions{ListOptions: taskview.ListOptions{Query: l.q, Preset: l.preset, Sort: l.sort}, Folded: t.folded, GuideLevels: s.treeGuideLevels()})
	t.rows = make([]core.TaskRow, len(t.rep.Rows))
	for i := range t.rep.Rows {
		t.rows[i] = t.rep.Rows[i].TaskRow
	}
}

// saveTree keeps the fold choices of this tracker (only folds of tasks that exist).
func (s *tasksSection) saveTree() {
	t := &s.list.tree
	// A task that is gone loses its fold, but only judged against a complete, fresh snapshot: a
	// fallback list, a failed read or a read that looks incomplete would drop folds of tasks it merely lacks.
	l := &s.list
	prune := !l.fallback && l.snapErr == nil && len(l.warnings) == 0
	var ids []string
	for id := range t.folded {
		if _, ok := l.view.Row(id); ok || !prune {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	if err := t.store.Save(t.key, core.TreeLayout{Folded: ids, View: t.mode}); err != nil {
		s.notice = "could not keep the fold state: " + core.Sanitize(err.Error())
	}
}

// selectID moves the cursor onto a task if it is listed.
func (s *tasksSection) selectID(id string) bool {
	rows := s.rows()
	for i := range rows {
		if rows[i].ID == id {
			s.cursor = i
			s.selected = id
			s.moved()
			return true
		}
	}
	return false
}

// refold rebuilds after a fold change and saves it. The selection stays on the same task, or climbs to
// its nearest listed ancestor if its branch was folded away (recompute does that for every path).
func (s *tasksSection) refold() {
	s.recompute()
	s.saveTree()
}

// climbToListed moves the selection to its nearest listed ancestor when the selected task is not
// in the tree (it sits inside a folded parent, or a filter or refresh just hid it), so a recompute
// never leaves the cursor on an unrelated row. It walks the parent links of the snapshot, bounded.
func (s *tasksSection) climbToListed() {
	l := &s.list
	if !s.treeOn() || s.selected == "" {
		return
	}
	rows := l.tree.rows
	if s.cursor >= 0 && s.cursor < len(rows) && rows[s.cursor].ID == s.selected {
		return
	}
	for i := range rows {
		if rows[i].ID == s.selected {
			return
		}
	}
	var anc []string
	want := s.selected
	for n := 0; n < 1000; n++ {
		r, ok := l.view.Row(want)
		if !ok || r.Parent == "" {
			break
		}
		want = r.Parent
		anc = append(anc, want)
	}
	if len(anc) == 0 {
		return
	}
	ancRank := make(map[string]int, len(anc))
	for i, id := range anc {
		if _, exists := ancRank[id]; !exists {
			ancRank[id] = i
		}
	}
	best := len(anc)
	for i := range rows {
		if rank, ok := ancRank[rows[i].ID]; ok && rank < best {
			best = rank
			if best == 0 {
				break
			}
		}
	}
	if best < len(anc) {
		s.selected = anc[best]
	}
}

// idCell fits an id into w cells. A cut id keeps its end, which tells siblings apart, behind an
// ellipsis led by the task's depth ("4…1.1"), which tells the levels of a first-child chain apart:
// ids like tr-x.1.1.1.1 differ only in length, so neither end alone is enough. The root is cut
// plainly ("…bcd").
func idCell(th Theme, id string, depth, w int) string {
	if cellWidth(id) <= w {
		return id
	}
	prefix := th.G1("…")
	if depth > 0 && w >= 4 {
		prefix = strconv.Itoa(depth) + th.G1("…")
	}
	pw := displayWidth(prefix)
	r := []rune(id)
	for len(r) > 0 && pw+cellWidth(string(r)) > w {
		r = r[1:]
	}
	return prefix + string(r)
}

// treeGuideLevels is how many ancestor levels the branch lines may draw at this width: as many as
// leave the title its floor beside an id and the other columns, so deep nesting at 40 columns does
// not turn the title into branch lines.
func (s *tasksSection) treeGuideLevels() int {
	avail := max(duoLayout(s.width(), 0).listInner()-2, 1)
	budget := avail - treeFixed - treeIDFloor - treeTitleFloor
	return min(max((budget-6)/2, 1), taskview.MaxGuideLevels)
}

// treeKey handles T, h, l, + and - on the List view.
func (s *tasksSection) treeKey(k string) {
	l := &s.list
	t := &l.tree
	if s.inDetail() {
		return
	}
	if k == "T" {
		switch {
		case !t.hier:
			s.notice = "no parent-child links in this tracker: nothing to fold"
			return
		case s.treeOn():
			t.mode = "flat"
		default:
			t.mode = "tree"
		}
		s.recompute()
		s.saveTree()
		s.moved()
		return
	}
	rows := t.rep.Rows
	if len(rows) == 0 || s.cursor >= len(rows) {
		return
	}
	r := rows[s.cursor]
	paused := t.rep.FoldsPaused
	switch k {
	case "h":
		switch {
		case r.HasChildren && !r.Folded && !paused:
			t.folded[r.ID] = true
			s.refold()
		case r.Depth > 0:
			s.selectID(r.Parent)
		case r.HasChildren && paused:
			s.notice = "folds are paused while a query is active (esc clears it)"
		}
	case "l":
		switch {
		case r.Folded:
			delete(t.folded, r.ID)
			s.refold()
		case r.HasChildren && s.cursor+1 < len(rows):
			s.selectID(rows[s.cursor+1].ID)
		}
	case "+":
		if paused {
			s.notice = "folds are paused while a query is active (esc clears it)"
			return
		}
		if len(t.folded) > 0 {
			clear(t.folded)
			s.refold()
		}
	case "-":
		if paused {
			s.notice = "folds are paused while a query is active (esc clears it)"
			return
		}
		for _, id := range l.view.Foldable() {
			t.folded[id] = true
		}
		s.refold()
	}
}

// treeLead is the fold key: it comes right after the filter key in the footer, because a narrow
// footer is cut from the right and h/l is what tells a tree from a list.
func (s *tasksSection) treeLead() []key.Binding {
	if s.treeOn() {
		return []key.Binding{keyFold}
	}
	return nil
}

// treeBindings are the other tree keys shown in the footer and the help.
func (s *tasksSection) treeBindings() []key.Binding {
	switch {
	case s.treeOn():
		return []key.Binding{keyTree, keyFoldAll}
	case s.list.tree.hier && s.list.view != nil && !s.list.depsUnknown:
		return []key.Binding{keyTree}
	}
	return nil
}

// treeGuide is a row's branch lines and fold mark in this theme: a one-cell ellipsis keeps the guide's width.
func treeGuide(th Theme, r core.TaskTreeRow) string {
	return th.GS(strings.ReplaceAll(r.Guide, "…", th.G1("…")))
}

// treeGuideWidth returns cellWidth(treeGuide(th, r)) without allocating on standard guide runes.
func treeGuideWidth(th Theme, guide string) int {
	n := 0
	for i := 0; i < len(guide); {
		if guide[i] >= ' ' && guide[i] <= '~' {
			n++
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(guide[i:])
		if !oneCellStrict(r) {
			return cellWidth(treeGuide(th, core.TaskTreeRow{Guide: guide}))
		}
		if th.ascii && r != '…' {
			if a, ok := asciiGlyphs[string(r)]; ok {
				n += len(a)
				i += sz
				continue
			}
		}
		n++
		i += sz
	}
	return n
}

func (s *tasksSection) treeWidthStats() (guideMax, idMax int) {
	t := &s.list.tree
	rows := t.rep.Rows
	if t.statValid && t.statRev == t.rev && t.statASCII == s.th.ascii && t.statCount == len(rows) {
		return t.guideMax, t.idMax
	}
	guide, idw := 0, 0
	for i := range rows {
		r := &rows[i]
		guide = max(guide, treeGuideWidth(s.th, r.Guide))
		idw = max(idw, cellWidth(san(r.ID)))
	}
	t.statValid, t.statRev, t.statASCII, t.statCount = true, t.rev, s.th.ascii, len(rows)
	t.guideMax, t.idMax = guide, idw
	return guide, idw
}

// treeTable turns the list's columns into the tree's: room for the branch lines beside the title, an id as
// wide as the rows need, and a progress bar column after the title (dropped first when narrow; the count
// stays in the title).
func (s *tasksSection) treeTable(iw int, tb table, hdr []string) (table, []string) {
	guide, idw := s.treeWidthStats()
	cols := slices.Clone(tb.cols)
	// Reserve room for the branch lines beside the title, and give the id what is left of a whole
	// id (cut from the left if need be), but never at the title's expense.
	avail := max(iw-2, 1)
	idW := min(idw, treeIDMax, avail-treeFixed-treeTitleFloor-guide)
	idW = max(idW, min(treeIDFloor, idw))
	if idW+treeTitleFloor+guide+treeFixed <= avail {
		cols[0].min, cols[0].max = idW, max(cols[0].max, idW)
		cols[1].min = treeTitleFloor + guide
	}
	cols = slices.Insert(cols, 2, column{min: treeBarW, max: treeBarW, prio: 4}) // the title already ends in the count
	return table{cols: cols, gap: tb.gap}, slices.Insert(slices.Clone(hdr), 2, "done")
}

// treePlain turns a list row's plain cells into the tree's, in the columns of treeTable: the id cut to its
// column, the branch lines before the title and the progress bar after it.
func (s *tasksSection) treePlain(tb table, r core.TaskTreeRow, plain []string) []string {
	plain[0] = idCell(s.th, plain[0], r.Depth, max(tb.cols[0].min, 1))
	plain[1] = treeGuide(s.th, r) + plain[1]
	done, open := s.treeBar(r)
	return slices.Insert(plain, 2, done+open)
}

// treeCells is treePlain for a drawn row: context rows are dimmed, the bar is colored.
func (s *tasksSection) treeCells(tb table, r core.TaskTreeRow, styled, plain []string) (st, pl []string) {
	th := s.th
	title := plain[1]
	plain = s.treePlain(tb, r, plain)
	styled[0] = plain[0]
	if r.Context {
		styled[0] = th.Text(KindMuted, plain[0])
	}
	if r.Context || r.Status == "closed" {
		title = th.Text(KindMuted, title)
	}
	styled[1] = th.Text(KindMuted, treeGuide(th, r)) + title
	bar := ""
	if r.ChildTotal > 0 {
		done, open := s.treeBar(r)
		bar = th.Text(KindOK, done) + th.Text(KindMuted, open)
	}
	return slices.Insert(styled, 2, bar), plain
}

func barStrings(glyph string) (out [treeBarW + 1]string) {
	for i := 1; i <= treeBarW; i++ {
		out[i] = out[i-1] + glyph
	}
	return out
}

var (
	treeBarDoneUni   = barStrings("▰")
	treeBarOpenUni   = barStrings("▱")
	treeBarDoneASCII = barStrings(asciiGlyphs["▰"])
	treeBarOpenASCII = barStrings(asciiGlyphs["▱"])
)

// treeBar is the filled and the empty part of an epic row's progress bar, both empty for other rows.
func (s *tasksSection) treeBar(r core.TaskTreeRow) (done, open string) {
	if r.ChildTotal <= 0 {
		return "", ""
	}
	n := min(max(taskview.Progress(r.ChildDone, r.ChildTotal, treeBarW), 0), treeBarW)
	if s.th.ascii {
		return treeBarDoneASCII[n], treeBarOpenASCII[treeBarW-n]
	}
	return treeBarDoneUni[n], treeBarOpenUni[treeBarW-n]
}

// treeLegendWanted is whether the legend spends a row on the tree's own marks: always when the rows
// are not all matches (dim context rows and paused folds need their words, since a dim row means
// nothing without color), otherwise only when the panel is tall enough to spare it.
func (s *tasksSection) treeLegendWanted(rows int) bool {
	t := s.list.tree
	return t.rep.FoldsPaused || t.rep.Shown > t.rep.Matched || rows >= 18
}

// treeLegend explains the marks only the tree has.
func (s *tasksSection) treeLegend(iw int) string {
	t := s.list.tree
	line := s.th.GS("▾ open ▹ folded")
	if t.rep.FoldsPaused {
		line += s.th.GS(" · folds paused")
	}
	if t.rep.Shown > t.rep.Matched {
		line += s.th.GS(" · dim: context")
	}
	return s.th.Trunc(s.th.Text(KindMuted, line), iw)
}
