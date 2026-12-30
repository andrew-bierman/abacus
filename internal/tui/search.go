package tui

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

// Global search: ctrl+k opens an overlay over the active tab. It searches the reports each
// section already holds through core.SearchIndex (the CLI's `search` uses the same core), so
// opening it runs no tool beyond the one lazy first read of a domain that never loaded. All the
// matching is core's; this file holds the query line, the cursor and the drawing.

var (
	keySearch      = key.NewBinding(key.WithKeys("ctrl+k"), key.WithHelp("ctrl+k", "search everything"))
	keySearchClose = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "close"))
	keySearchJump  = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "jump"))
	keySearchMove  = key.NewBinding(key.WithKeys("up", "down"), key.WithHelp("↑/↓", "move"))
	keySearchGroup = key.NewBinding(key.WithKeys("tab", "shift+tab"), key.WithHelp("tab", "next group"))
	keySearchHist  = key.NewBinding(key.WithKeys("ctrl+p", "ctrl+n"), key.WithHelp("ctrl+p/n", "history"))
)

// searchBindings are the overlay's keys for the footer, most important first.
func searchBindings() []key.Binding {
	return []key.Binding{keySearchClose, keySearchJump, keySearchMove, keySearchGroup, keySearchHist}
}

// WithSearchHistory sets where search history is kept (tests inject a temp path; a demo session
// keeps none).
func WithSearchHistory(h core.SearchHistory) Option {
	return func(c *config) { c.history, c.historySet = h, true }
}

// target is one selectable row of the overlay: a result to jump to, or a recent query to reuse.
type target struct {
	res  core.SearchResult
	hist string
	doc  bool // the "Doctor" row: Doctor is a panel, not a tab, so it is not a search result
}

// key identifies a row across a refresh. The kind is part of it: a run and an attention item of
// one issue share an id, and so can a task and a board thread.
func (t target) key() string {
	return string(t.res.Domain) + "\x00" + string(t.res.Kind) + "\x00" + t.res.ID + "\x00" + t.hist + strconv.FormatBool(t.doc)
}

type searchRegionCache struct {
	valid  bool
	rev    uint64
	iw     int
	text   string
	failed string
	hasErr bool
	lines  []string
	at     []int
}

type searchOverlay struct {
	th     Theme
	text   []rune
	draft  []rune // what was typed before history recall began
	hist   core.SearchHistory
	recent []string // oldest first
	histAt int      // -1: not recalling

	stamps map[int]string
	ix     *core.SearchIndex
	dirty  bool
	reset  bool // the query changed: the cursor goes back to the top
	lastAt time.Time
	// ranText is the query that produced the results on screen; enter and history use it, never
	// the text mid-edit.
	ranText string
	failed  string // set when a refresh or a draw panicked: shown instead of results

	rep       core.SearchReport
	qerr      *query.Error
	targets   []target
	groups    []int // index in targets where each group starts
	sel       int
	top       int
	viewRows  int // last drawn viewport rows for page-up/page-down jumps
	plain     [][]string
	widths    []int
	regionRev uint64
	cache     searchRegionCache
}

func (m *Model) openSearch() tea.Cmd {
	o := &searchOverlay{th: m.th, hist: m.searchHist, histAt: -1, stamps: map[int]string{}, dirty: true, reset: true}
	o.recent = cleanHistory(o.hist.Load(core.HistoryGlobal))
	m.search = o
	o.refresh(m)
	var cmds []tea.Cmd
	for _, t := range m.tabs {
		if s, ok := t.sec.(searchable); ok {
			cmds = append(cmds, s.searchLoad())
		}
	}
	return tea.Batch(cmds...)
}

// searchKey handles a key while the overlay is open: nothing reaches the sections or the shell's
// global keys, so q types a q and a confirm hidden behind the overlay cannot be answered.
func (m *Model) searchKey(k tea.KeyMsg, hidden bool) (tea.Model, tea.Cmd) {
	o := m.search
	if k.Type == tea.KeyEsc || key.Matches(k, keySearch) {
		m.search = nil
		return m, nil
	}
	if hidden {
		return m, nil
	}
	switch {
	case k.Type == tea.KeyUp:
		o.move(-1)
	case k.Type == tea.KeyDown:
		o.move(1)
	case k.Type == tea.KeyPgUp:
		o.move(-o.pageStep())
	case k.Type == tea.KeyPgDown:
		o.move(o.pageStep())
	case k.Type == tea.KeyHome:
		o.jumpEdge(false)
	case k.Type == tea.KeyEnd:
		o.jumpEdge(true)
	case k.Type == tea.KeyTab:
		o.group(1)
	case k.Type == tea.KeyShiftTab:
		o.group(-1)
	case k.Type == tea.KeyEnter:
		return m, m.searchEnter()
	case k.Type == tea.KeyCtrlP:
		o.recall(-1)
	case k.Type == tea.KeyCtrlN:
		o.recall(1)
	case k.Type == tea.KeyCtrlU:
		o.edit(nil)
	case k.Type == tea.KeyCtrlW:
		o.deleteWord()
	case k.Type == tea.KeyBackspace:
		if len(o.text) > 0 {
			o.edit([]rune(dropLast(string(o.text))))
		}
	case k.Type == tea.KeyRunes || k.Type == tea.KeySpace:
		o.edit(cleanQuery([]rune(string(o.text) + typedLine(k))))
	}
	o.refresh(m)
	return m, nil
}

// cleanQuery is a query as typed text may be: no control characters, at most query.MaxLen runes.
func cleanQuery(r []rune) []rune {
	out := make([]rune, 0, len(r))
	for _, c := range r {
		if !unicode.IsControl(c) && len(out) < query.MaxLen {
			out = append(out, c)
		}
	}
	return out
}

// cleanHistory passes recalled queries through the filter typed ones pass.
func cleanHistory(in []string) []string {
	var out []string
	for _, q := range in {
		if c := strings.TrimSpace(string(cleanQuery([]rune(q)))); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func (o *searchOverlay) edit(t []rune) {
	o.text, o.dirty, o.reset, o.histAt = append([]rune(nil), t...), true, true, -1
}

// deleteWord erases the previous whitespace-delimited token from the query (ctrl+w).
func (o *searchOverlay) deleteWord() {
	n := len(o.text)
	for n > 0 && unicode.IsSpace(o.text[n-1]) {
		n--
	}
	for n > 0 && !unicode.IsSpace(o.text[n-1]) {
		n--
	}
	if n != len(o.text) {
		o.edit(o.text[:n])
	}
}

func (o *searchOverlay) move(d int) {
	if n := len(o.targets); n > 0 {
		o.sel = min(max(o.sel+d, 0), n-1)
	}
}

func (o *searchOverlay) pageStep() int {
	if o.viewRows > 1 {
		return o.viewRows - 1
	}
	return 10
}

func (o *searchOverlay) jumpEdge(end bool) {
	if n := len(o.targets); n > 0 {
		if end {
			o.sel = n - 1
		} else {
			o.sel = 0
		}
	}
}

// group moves the cursor to the first row of the next (d > 0) or previous group.
func (o *searchOverlay) group(d int) {
	if len(o.groups) == 0 {
		return
	}
	cur := 0
	for i, g := range o.groups {
		if o.sel >= g {
			cur = i
		}
	}
	o.sel = o.groups[(cur+d+len(o.groups))%len(o.groups)]
}

// recall steps through the recent queries (older with d < 0), keeping what was typed as a draft.
func (o *searchOverlay) recall(d int) {
	if len(o.recent) == 0 {
		return
	}
	if o.histAt < 0 {
		if d > 0 {
			return
		}
		o.draft = o.text
		o.histAt = len(o.recent)
	}
	o.histAt += d
	switch {
	case o.histAt >= len(o.recent):
		o.text, o.histAt = o.draft, -1
	default:
		o.histAt = max(o.histAt, 0)
		o.text = cleanQuery([]rune(o.recent[o.histAt]))
	}
	o.dirty, o.reset = true, true
}

// asksForDoctor is whether the text is the start of "doctor" or "health": Doctor is a panel, so
// typing its name offers it as a row after the results.
func asksForDoctor(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	return len(t) >= 2 && (strings.HasPrefix("doctor", t) || strings.HasPrefix("diagnostics", t) || strings.HasPrefix("health", t))
}

func (o *searchOverlay) hasDoctorRow() bool {
	n := len(o.targets)
	return n > 0 && o.targets[n-1].doc
}

// results is how many rows are search hits (not the Doctor row).
func (o *searchOverlay) results() int {
	if o.hasDoctorRow() {
		return len(o.targets) - 1
	}
	return len(o.targets)
}

// searchEnter jumps to the selected result, or loads the selected recent query. It does nothing
// while the query has an error or is not the one the results came from: those hits are stale.
func (m *Model) searchEnter() tea.Cmd {
	o := m.search
	if o.sel >= len(o.targets) || o.failed != "" {
		return nil
	}
	t := o.targets[o.sel]
	if t.hist != "" {
		o.edit(cleanQuery([]rune(t.hist)))
		o.refresh(m)
		return nil
	}
	if t.doc {
		m.search = nil
		return m.openDoctor()
	}
	if o.qerr != nil || strings.TrimSpace(string(o.text)) != o.ranText {
		return nil
	}
	m.search = nil
	histNote := ""
	switch err := o.hist.Add(core.HistoryGlobal, o.ranText); {
	case errors.Is(err, core.ErrHistoryBusy):
		histNote = "Search history was busy, so this query was not saved."
	case err != nil:
		histNote = "Search history could not be saved."
	}
	for i, tab := range m.tabs {
		if tab.name != t.res.Domain.Title() {
			continue
		}
		cmd := m.goTo(i)
		j, ok := tab.sec.(jumper)
		switch {
		case !ok:
			m.note = tab.name + " is not connected."
		default:
			res, note := j.jumpTo(t.res)
			switch res {
			case jumpGone:
				m.note = "That item is no longer in " + tab.name + ". Refresh with r, or search again."
			case jumpCleared:
				m.note = "Cleared the filter in " + tab.name + " so the item shows."
			case jumpNoRow:
				m.note = note
			default:
				m.note = note
			}
		}
		if histNote != "" {
			m.note = strings.TrimSpace(m.note + " " + histNote)
		}
		return cmd
	}
	return nil
}

// refresh brings the overlay up to date: a section whose read stamp changed is re-prepared (only
// that domain), and the search is re-run when anything changed, keeping the cursor on the same
// result unless the query itself changed. It runs from Update and key handling, never from View.
// A panic in any of it becomes a notice instead of ending the program.
func (o *searchOverlay) refresh(m *Model) {
	defer func() {
		if r := recover(); r != nil {
			o.failed = "Search failed on this input. Press esc and try again."
			o.rep, o.targets, o.groups, o.qerr = core.SearchReport{}, nil, nil, nil
			o.regionRev++
		}
	}()
	o.failed = ""
	changed := false
	if o.ix == nil {
		o.ix = core.NewSearchIndex()
	}
	for i, t := range m.tabs {
		s, ok := t.sec.(searchable)
		if !ok {
			continue
		}
		if st := s.searchStamp(); st != o.stamps[i] {
			f := s.searchFeed()
			o.stamps[i], changed = st, true
			o.ix.Replace(f)
		}
	}
	now := nowFn()
	if !changed && !o.dirty && now.Sub(o.lastAt) < 5*time.Second {
		return
	}
	o.lastAt = now
	var kept string
	if !o.reset && o.sel < len(o.targets) {
		kept = o.targets[o.sel].key()
	}
	o.dirty = false
	text := strings.TrimSpace(string(o.text))
	o.qerr = nil
	if text == "" {
		o.rep, _ = o.ix.Search("", core.SearchOptions{Now: now}) // statuses only
		o.targets, o.groups, o.ranText = nil, nil, ""
		for i := len(o.recent) - 1; i >= 0; i-- {
			o.targets = append(o.targets, target{hist: o.recent[i]})
		}
	} else {
		rep, err := o.ix.Search(text, core.SearchOptions{Now: now})
		var qe *query.Error
		if errors.As(err, &qe) {
			o.qerr = qe // keep the last good results on screen while the query is mid-edit
		} else {
			o.rep, o.ranText = rep, text
			o.targets, o.groups = nil, nil
			for _, g := range rep.Groups {
				o.groups = append(o.groups, len(o.targets))
				for _, r := range g.Results {
					o.targets = append(o.targets, target{res: r})
				}
			}
		}
	}
	o.targets = slices.DeleteFunc(o.targets, func(t target) bool { return t.doc }) // a kept (mid-edit) list may hold last time's row
	if asksForDoctor(text) {
		o.targets = append(o.targets, target{doc: true})
	}
	o.sel = 0
	if kept != "" {
		for i, t := range o.targets {
			if t.key() == kept {
				o.sel = i
			}
		}
	}
	o.reset = false
	o.regionRev++
}

// snippetMinW is the panel width from which a body match shows its excerpt beside the title.
const snippetMinW = 76

var searchCols = table{cols: []column{{min: 6, max: 14, prio: 0}, {min: 10, prio: 0}, {min: 12, max: 32, prio: 1}}, gap: 2}

// words is "A", "A and B" or "A, B and C".
func words(l []string) string {
	switch len(l) {
	case 0:
		return ""
	case 1:
		return l[0]
	}
	return strings.Join(l[:len(l)-1], ", ") + " and " + l[len(l)-1]
}

func (o *searchOverlay) noteLines() []string {
	th := o.th
	var gone, loading, bad, part []string
	var out []string
	for _, d := range o.rep.Domains {
		switch d.State {
		case core.SearchNotConnected:
			gone = append(gone, d.Title)
		case core.SearchLoading:
			loading = append(loading, d.Title)
		case core.SearchDegraded:
			if !d.Searched() {
				bad = append(bad, d.Title+" could not be read just now"+map[bool]string{true: ": " + d.Reason}[d.Reason != ""])
			}
		}
		if d.Reduced() { // searched, but only in part: say how
			part = append(part, d.Title+": "+d.Reason+".")
		}
	}
	if len(gone) > 0 {
		out = append(out, th.Text(KindMuted, words(gone)+map[bool]string{true: " is", false: " are"}[len(gone) == 1]+" not connected."))
	}
	if len(loading) > 0 {
		out = append(out, th.Text(KindMuted, words(loading)+map[bool]string{true: " is", false: " are"}[len(loading) == 1]+o.th.GS(" still loading…")))
	}
	for _, b := range bad {
		out = append(out, th.Text(KindWarn, b+"."))
	}
	for _, p := range part {
		out = append(out, th.Text(KindMuted, san(p)))
	}
	if o.failed != "" {
		out = append(out, th.Text(KindWarn, o.failed))
	}
	return out
}

// cachedRegion returns the rendered region lines and target offsets for iw, reusing the cached
// layout across cursor moves and idle frames until the query, search results, or width change.
func (o *searchOverlay) cachedRegion(iw int) (lines []string, at []int) {
	text := strings.TrimSpace(string(o.text))
	hasErr := o.qerr != nil
	c := &o.cache
	if c.valid && c.rev == o.regionRev && c.iw == iw && c.text == text && c.failed == o.failed && c.hasErr == hasErr {
		return c.lines, c.at
	}
	lines, at = o.region(iw)
	*c = searchRegionCache{
		valid:  true,
		rev:    o.regionRev,
		iw:     iw,
		text:   text,
		failed: o.failed,
		hasErr: hasErr,
		lines:  lines,
		at:     at,
	}
	return lines, at
}

// region is the scrolling part: recent searches, results by domain, or the no-match text, then
// one muted line per kind of domain that was not searched. It returns the line of each target.
func (o *searchOverlay) region(iw int) (lines []string, at []int) {
	th := o.th
	text := strings.TrimSpace(string(o.text))
	switch {
	case text == "" && len(o.recent) == 0:
		lines = append(lines, wrap(th.Text(KindMuted, "Search tasks, board threads, leases and runs. Words match titles and text; field:value narrows, for example status:open, who:ada or in:board."), iw)...)
	case text == "":
		lines = make([]string, 0, 1+len(o.targets))
		at = make([]int, 0, len(o.targets))
		lines = append(lines, th.Section("Recent searches"))
		for _, t := range o.targets {
			at = append(at, len(lines))
			lines = append(lines, "  "+san(t.hist))
		}
	case o.results() == 0 && o.qerr != nil: // the error line above says what to fix
	case o.results() == 0:
		lines = append(lines, wrap(th.Text(KindMuted, o.th.GS("No matches for “")+san(text)+o.th.GS("”. Press esc to close search, or edit the words.")), iw)...)
		lines = append(lines, wrap(th.Text(KindMuted, "Try fewer words, or narrow with field:value, for example status:open."), iw)...)
	default:
		totalHits := 0
		for _, g := range o.rep.Groups {
			totalHits += len(g.Results)
		}
		plainBuf := make([][3]string, totalHits)
		styledBuf := make([][3]string, totalHits)
		plain := make([][]string, totalHits)
		styled := make([][]string, totalHits)
		idx := 0
		for _, g := range o.rep.Groups {
			for _, r := range g.Results {
				title := th.Ell(san(r.Title))
				ptitle, stitle := title, title
				if r.Snippet != "" && iw >= snippetMinW {
					snip := o.th.GS(" · ") + th.Ell(san(r.Snippet))
					ptitle += snip
					stitle += th.Text(KindMuted, snip)
				}
				meta := th.Sep(th.Ell(san(r.Meta)))
				if r.Title == r.Label { // a lease is its resource name: the label already says it, so the detail takes the title's room
					ptitle, stitle, meta = meta, meta, ""
				}
				label := san(r.Label)
				plainBuf[idx] = [3]string{label, ptitle, meta}
				styledBuf[idx] = [3]string{label, stitle, th.Text(KindMuted, meta)}
				plain[idx] = plainBuf[idx][:]
				styled[idx] = styledBuf[idx][:]
				idx++
			}
		}
		widths := searchCols.fitRows(max(iw-2, 1), styled)
		lines = make([]string, 0, totalHits+len(o.rep.Groups)*3)
		at = make([]int, 0, totalHits+1)
		n := 0
		for gi, g := range o.rep.Groups {
			head := th.Section(g.Title) + th.Text(KindMuted, " ("+strconv.Itoa(g.Total)+")")
			if g.Truncated > 0 {
				head = th.Section(g.Title) + th.Text(KindMuted, fmt.Sprintf(" (%d of %d)", len(g.Results), g.Total))
			}
			if age := staleAge(g); age != "" {
				head += th.Text(KindWarn, o.th.GS(" · read ")+age+" ago, may be out of date")
			}
			if gi > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, head)
			for range g.Results {
				at = append(at, len(lines))
				lines = append(lines, "  "+searchCols.rowT(o.th, widths, styled[n]))
				n++
			}
			if g.Truncated > 0 {
				lines = append(lines, th.Text(KindMuted, fmt.Sprintf("  +%d more: narrow the search", g.Truncated)))
			}
		}
		o.plain, o.widths = plain, widths
	}
	if o.hasDoctorRow() {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, th.Section("Go to"))
		at = append(at, len(lines))
		lines = append(lines, "  Doctor"+th.Text(KindMuted, o.th.GS(" · the health check: what works and what needs setup")))
	}
	if notes := o.noteLines(); len(notes) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		for _, n := range notes {
			lines = append(lines, wrap(n, iw)...)
		}
	}
	return lines, at
}

func staleAge(g core.SearchGroup) string {
	for _, r := range g.Results {
		if r.Stale {
			return r.Age
		}
	}
	return ""
}

// queryLine is the box's first row: the query with a caret and, on the right, the hit count.
func (o *searchOverlay) queryLine(iw int) string {
	th := o.th
	label := th.Text(KindMuted, "search ")
	typed := san(string(o.text))
	room := max(iw-7-1, 1)
	if cellWidth(typed) > room { // keep the end, where the person is typing: drop whole runes from the front by cells
		r := o.text
		for len(r) > 0 && cellWidth(san(string(r))) > room-1 {
			r = r[1:]
		}
		typed = o.th.G1("…") + san(string(r))
	}
	left := label + typed + o.th.GS("▏")
	right := ""
	if strings.TrimSpace(string(o.text)) != "" && (o.qerr == nil || len(o.targets) > 0) {
		right = th.Text(KindMuted, fmt.Sprintf("%d hit", o.rep.Total)+map[bool]string{true: "", false: "s"}[o.rep.Total == 1])
	}
	if right == "" {
		return o.th.Trunc(left, iw)
	}
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+2+rw > iw {
		return o.th.Trunc(left, iw)
	}
	return left + strings.Repeat(" ", iw-lw-rw) + right
}

// lines draws the overlay as one focused panel w wide and h tall (h <= 0: as tall as needed).
func (o *searchOverlay) lines(m *Model, w, h int) (out []string) {
	th := o.th
	defer func() {
		if r := recover(); r != nil { // a drawing bug must not end the program
			o.failed = "Search failed on this input. Press esc and try again."
			out = panel(th, "Search", []string{th.Text(KindWarn, o.failed)}, w, h, true)
		}
	}()
	iw := innerW(w)
	rows := 0
	if h > 0 {
		rows = max(h-panelChromeH, 1)
	}
	head := []string{o.queryLine(iw)}
	if o.qerr != nil {
		head = append(head, o.th.Trunc(th.Text(KindWarn, san(o.qerr.Error())), iw))
	}
	region, at := o.cachedRegion(iw)
	cursor := 0
	hasSel := o.sel < len(at)
	if hasSel {
		cursor = at[o.sel]
	}
	room := 0
	if rows > 0 {
		room = max(rows-len(head), 1)
	}
	o.viewRows = room
	vis := windowLines(th, region, cursor, room, &o.top)
	body := make([]string, 0, max(len(head)+len(vis), rows))
	body = append(body, head...)
	body = append(body, vis...)
	if hasSel {
		visCount := len(vis)
		if room >= 2 && len(region) > room {
			visCount-- // the last row of vis is the "+N more" marker
		}
		if idx := cursor - o.top; idx >= 0 && idx < visCount {
			body[len(head)+idx] = o.selectedLine(iw, o.sel, region[cursor])
		}
	}
	for len(body) < rows { // a fixed-height box, so it does not jump as results come and go
		body = append(body, "")
	}
	return panel(th, "Search", body, w, h, true)
}

// selectedLine is the row under the cursor: its plain text on the highlight, with the marker.
func (o *searchOverlay) selectedLine(iw, sel int, styled string) string {
	th := o.th
	if sel < len(o.targets) && o.targets[sel].doc {
		return th.Selected.Render(padTo(o.th.Trunc(o.th.GS("▸ Doctor"), iw), iw))
	}
	if o.plain != nil && sel < len(o.plain) && len(o.targets) > 0 && o.targets[sel].hist == "" {
		return th.Selected.Render(padTo(o.th.Trunc(o.th.GS("▸ ")+searchCols.rowT(o.th, o.widths, o.plain[sel]), iw), iw))
	}
	if sel < len(o.targets) && o.targets[sel].hist != "" {
		return th.Selected.Render(padTo(o.th.Trunc(o.th.GS("▸ ")+san(o.targets[sel].hist), iw), iw))
	}
	return styled
}

// view is the body shown while the overlay is open.
func (o *searchOverlay) view(m *Model, w, h int) []string { return o.lines(m, w, h) }
