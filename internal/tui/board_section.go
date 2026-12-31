package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

// boardInspector is implemented by a Board provider that can hand the terminal to its local
// web inspector (a command, run only from an explicit keypress).
type boardInspector interface{ InspectCmd() *exec.Cmd }

// hash marks a message id, as the board prints it.
const hash = "\u0023"

const boardPollEvery = 30 * time.Second

// boardReadBudget is the whole of one Board read, which is up to four channel pages, three channel
// reads and the tasks (each call has its own shorter limit in the provider): enough that legitimate
// paging is not cut off, and what runs out is reported as a partial read.
const boardReadBudget = 4 * fetchTimeout

type boardMsg struct {
	report  core.BoardReport
	err     error
	session uint64
}
type boardTickMsg struct {
	gen     int
	session uint64
}
type boardInspectDoneMsg struct{ err error }

// boardSection shows the Board domain: channels, recent threads and open tasks, with the
// selected one in full below. Reads are bounded by the provider; polling runs only while the
// tab is visible, one read at a time.
type boardSection struct {
	p       core.BoardProvider
	inspect func() *exec.Cmd // nil: the provider has no inspector

	report         core.BoardReport
	fil            filterUI
	filter         boardFilter
	startupChecked bool
	err            error
	loaded         bool
	readAt         time.Time // when the last read arrived (global search marks a stale one)
	busy           bool
	active         bool
	session        uint64 // the cockpit session this section belongs to, set by Model
	gen            int    // bumped on every (de)activation: a tick from an older visit is dropped
	fetches        int    // reads started (a test seam: a poll never starts one while another is in flight)
	notice         string
	th             Theme
	geom
	listNav // ids are "t:<id>" (threads) then "k:<id>" (tasks), cursor order

	// reading state: what changed since the person last looked, this session only (nothing is kept)
	stamp     map[string]string // row id -> what its row shows now
	seen      map[string]string // row id -> what it showed when last looked at
	baselined bool              // the first read arrived: what was there then is not "new"
	baseAt    time.Time         // the newest activity on that first read: an older thread that only now enters the read is not new
	mine      map[string]bool   // threads the person just wrote to: their own change is not "new"
	detailOff int               // scroll of the message panel

	// rowCache memoizes unselected task rows only: thread rows show a wall-clock
	// age (ageText), which changes between reports, so caching them would
	// freeze the age. rev is bumped on every report arrival, on every refilter
	// (the visible row set is a fit input), and when markSeen changes a mark.
	rowCache *RenderCache
	rev      uint64

	// writing (board_compose.go)
	writer     core.BoardWriter
	applier    *core.BoardApplier
	mode       boardMode
	draft      boardDraft
	plan       core.BoardPlan
	planCtx    []string
	seq        int  // bumped to drop the answer of a command that was cancelled
	confirmOff int  // scroll of the confirm screen
	seenEnd    bool // the confirm screen was scrolled to its end
	outcome    string
	refetch    bool // a write landed while a read was in flight: read once more
}

func newBoardSection(p core.BoardProvider) *boardSection {
	s := &boardSection{p: p, th: DefaultTheme(), stamp: map[string]string{}, seen: map[string]string{}, mine: map[string]bool{}, rowCache: NewRenderCache(256, 0)}
	if bi, ok := p.(boardInspector); ok {
		s.inspect = bi.InspectCmd
	}
	return s
}

func (s *boardSection) SetTheme(t Theme)     { s.th = t }
func (s *boardSection) setSession(id uint64) { s.session = id }
func (s *boardSection) setGen(gen int)       { s.gen = gen }
func (s *boardSection) typesText() bool {
	return s.mode == bmForm || (s.mode == bmList && (s.fil.mode == filterName || (s.fil.mode == filterNone && s.filter.typing)))
}

func (s *boardSection) Capturing() bool {
	return s.mode != bmList || s.filter.typing || s.fil.mode != filterNone
}

// canInspect: the browser handoff is offered only for a loaded, healthy board.
func (s *boardSection) canInspect() bool { return s.inspect != nil && s.loaded && s.err == nil }

func (s *boardSection) Bindings() []key.Binding {
	if s.mode != bmList {
		return s.composeBindings()
	}
	if s.fil.mode != filterNone {
		return s.fil.bindings(s.width())
	}
	if s.filter.typing {
		return []key.Binding{key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "keep")), key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel"))}
	}
	n := s.rowCount()
	enter, back := s.bindings(s.width(), n)
	back.SetEnabled(s.drilled || s.filter.text != "")
	var out []key.Binding
	if s.canWrite() { // writing first: the footer cuts from the end
		out = append(out, keyBoardNew)
		if n > 0 {
			out = append(out, keyBoardReply)
		}
	}
	out = append(out, moveBindings()...)
	out = append(out, enter, back, keyReload)
	if n > 0 {
		out = append(out, keyScroll)
	}
	if s.canInspect() {
		out = append(out, keyBrowser)
	}
	if s.loaded && s.err == nil {
		out = append(out, keyFilter, keyFilterSave)
	}
	return out
}

func (s *boardSection) fetch() tea.Cmd {
	s.busy = true
	s.fetches++
	session := s.session
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), boardReadBudget)
		defer cancel()
		r, err := s.p.Board(ctx)
		return boardMsg{report: r, err: err, session: session}
	}
}

func (s *boardSection) tick() tea.Cmd {
	gen, session := s.gen, s.session
	return tea.Tick(boardPollEvery, func(time.Time) tea.Msg { return boardTickMsg{gen: gen, session: session} })
}

func (s *boardSection) Init() tea.Cmd { return nil }

// activate loads on the first visit and then polls while the tab stays visible.
func (s *boardSection) activate() tea.Cmd {
	if !s.startupChecked {
		s.startupChecked = true
		if saved, ok := s.fil.store.Startup(); ok {
			if q, err := query.Parse(saved.Query); err == nil {
				s.setFilter(saved.Query, q)
			}
		}
	}
	s.active = true
	s.gen++
	if s.busy {
		return s.tick()
	}
	return tea.Batch(s.fetch(), s.tick())
}

func (s *boardSection) deactivate() { s.active = false; s.gen++ }

// boardRow is one selectable line: a thread or a task. Its detail body is built only when asked
// for, so a render builds one body (the selected row's), not one per row.
type boardRow struct {
	id    string
	msgID string // the message a reply goes to
	desc  string // what a reply form says it answers
	body  func() []string
}

func (s *boardSection) rows() []boardRow {
	var out []boardRow
	for i := range s.rowCount() {
		out = append(out, s.rowAt(i))
	}
	return out
}

// rowCount is how many rows there are, without building them.
func (s *boardSection) rowCount() int {
	r := s.visibleReport()
	return len(r.Threads) + len(r.Tasks)
}

// rowAt is row i in cursor order, i below rowCount.
func (s *boardSection) rowAt(i int) boardRow {
	r := s.visibleReport()
	if i < len(r.Threads) {
		t := r.Threads[i]
		return boardRow{id: "t:" + t.Root.ID, msgID: t.Root.ID, desc: replyDesc(t.Root), body: func() []string { return threadBody(t) }}
	}
	t := r.Tasks[i-len(r.Threads)]
	return boardRow{id: "k:" + t.ID, msgID: t.ID, desc: replyDesc(core.BoardMessage{ID: t.ID, Channel: t.Channel, Text: t.Text}), body: func() []string { return taskBody(t) }}
}

// ids is one stable id per row, in cursor order.
func (s *boardSection) ids() []string { return boardRowIDs(s.visibleReport()) }

func (s *boardSection) rowIDAt(i int) string {
	r := s.visibleReport()
	if i < len(r.Threads) {
		return "t:" + r.Threads[i].Root.ID
	}
	return "k:" + r.Tasks[i-len(r.Threads)].ID
}

func (s *boardSection) selectRow(d int) {
	if s.listNav.selectRow(d, s.rowCount(), s.rowIDAt) {
		s.detailOff = 0
	}
}

func boardRowIDs(r core.BoardReport) []string {
	out := make([]string, 0, len(r.Threads)+len(r.Tasks))
	for _, t := range r.Threads {
		out = append(out, "t:"+t.Root.ID)
	}
	for _, t := range r.Tasks {
		out = append(out, "k:"+t.ID)
	}
	return out
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return l
}

func when(iso string) string {
	if t, err := time.Parse(time.RFC3339, iso); err == nil {
		return t.UTC().Format("Jan 2 15:04")
	}
	return ""
}

// textLines splits stored message text into screen lines, each sanitized: the data keeps its
// line breaks, only the renderer flattens or wraps.
func textLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		out = append(out, san(l))
	}
	return out
}

func threadBody(t core.BoardThread) []string {
	out := []string{fmt.Sprintf(hash+"%s in %s by %s %s", san(t.Root.ID), orDash(t.Root.Channel), orDash(t.Root.Author), when(t.Root.At))}
	out = append(out, textLines(t.Root.Text)...)
	if t.Replies == 0 {
		return append(out, "no replies")
	}
	out = append(out, core.Count(t.Replies, "reply", "replies")+", latest:")
	if t.Last != nil {
		out = append(out, fmt.Sprintf(hash+"%s by %s %s", san(t.Last.ID), orDash(t.Last.Author), when(t.Last.At)))
		out = append(out, textLines(t.Last.Text)...)
	}
	return out
}

func taskBody(t core.BoardTask) []string {
	out := []string{fmt.Sprintf("task #%s in %s: %s", san(t.ID), orDash(t.Channel), orDash(t.State))}
	if t.Claimant != "" {
		out = append(out, "held by "+san(t.Claimant)+" until "+orDash(when(t.Until)))
	}
	return append(out, textLines(t.Text)...)
}

func (s *boardSection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case boardMsg:
		if m.session != 0 && m.session != s.session {
			return s, nil
		}
		s.report, s.err, s.loaded, s.busy, s.readAt = m.report, m.err, true, false, nowFn()
		s.rev++                              // new data (and new marks): cached rows from the old report are stale
		if s.err != nil && s.filter.typing { // never capture typing behind an error screen
			s.filterKey(tea.KeyMsg{Type: tea.KeyEsc})
		}
		s.refilter()
		s.absorb()
		if s.refetch { // a write landed while this read was in flight: its answer may predate it
			s.refetch = false
			return s, s.fetch()
		}
	case boardDescribedMsg:
		s.described(m)
	case boardAppliedMsg:
		return s, s.applied(m)
	case boardTickMsg:
		if !s.active || m.gen != s.gen || (m.session != 0 && m.session != s.session) { // not visible, or a tick of an earlier visit/session
			return s, nil
		}
		if s.busy {
			return s, s.tick()
		}
		return s, tea.Batch(s.fetch(), s.tick())
	case boardInspectDoneMsg:
		if m.err != nil {
			s.notice = "the inspector stopped: " + core.Sanitize(m.err.Error())
		}
	case tea.WindowSizeMsg:
		s.resize(m)
		s.fit(s.width())
		s.confirmOff, s.seenEnd = 0, false // a different size shows different lines: read it again
	case tea.KeyMsg:
		s.notice = ""
		if s.mode != bmList {
			return s.compose(m)
		}
		if s.fil.mode != filterNone {
			s.notice = s.fil.filterOverlayKey(m, s.filter.text, s.setFilter)
			return s, nil
		}
		if s.filter.typing {
			s.filterKey(m)
			return s, nil
		}
		count := s.rowCount()
		before := s.cursor
		switch {
		case s.drilled && (key.Matches(m, keyUp) || key.Matches(m, keyDown)): // only the message is on screen: the arrows read it
			s.scrollDetail(m)
		case key.Matches(m, keyUp):
			s.step(-1, count, s.rowIDAt)
		case key.Matches(m, keyDown):
			s.step(1, count, s.rowIDAt)
		case !s.drilled && (m.Type == tea.KeyHome || m.Type == tea.KeyEnd): // the page keys scroll the message
			s.step(pageStep(m, 0), count, s.rowIDAt)
		case m.Type == tea.KeyPgUp || m.Type == tea.KeyPgDown:
			s.scrollDetail(m)
		case key.Matches(m, keyEnter):
			s.enter(s.width(), count)
			s.detailOff = 0
		case s.loaded && s.err == nil && key.Matches(m, keyFilter):
			s.filter.before = s.filter.text
			s.filter.typing, s.drilled = true, false
		case s.loaded && s.err == nil && m.Type == tea.KeyCtrlS:
			s.filterKey(m)
		case s.loaded && s.err == nil && m.Type == tea.KeyCtrlO:
			s.notice = s.fil.openPicker(true)
		case key.Matches(m, keyBack):
			if !s.back() && s.filter.text != "" {
				s.setFilter("", query.Query{})
				count = s.rowCount()
			}
			s.detailOff = 0
		case key.Matches(m, keyReload):
			if !s.busy {
				return s, s.fetch()
			}
		case key.Matches(m, keyBoardNew) && s.writer != nil:
			s.startPost()
		case key.Matches(m, keyBoardReply) && s.writer != nil:
			s.startReply()
		case key.Matches(m, keyBrowser) && s.canInspect():
			return s, tea.ExecProcess(s.inspect(), func(err error) tea.Msg { return boardInspectDoneMsg{err} })
		}
		if s.cursor < count {
			s.selected = s.rowIDAt(s.cursor)
		}
		if s.cursor != before {
			s.detailOff = 0
		}
	}
	return s, nil
}

// scrollDetail moves the message panel by a line (the arrows, when only it is shown) or a page.
func (s *boardSection) scrollDetail(k tea.KeyMsg) {
	page := max(s.bodyH(s.notice)-panelChromeH-1, 1)
	step := map[tea.KeyType]int{tea.KeyUp: -1, tea.KeyDown: 1, tea.KeyPgUp: -page, tea.KeyPgDown: page}[k.Type]
	if step == 0 { // k and j
		step = map[string]int{"k": -1, "j": 1}[k.String()]
	}
	s.detailOff = max(0, s.detailOff+step) // the view clamps it to the text
}

// ---- unread markers: this session only, nothing is stored ----

func threadStamp(t core.BoardThread) string {
	last := ""
	if t.Last != nil {
		last = t.Last.ID
	}
	return fmt.Sprintf("%d|%s", t.Replies, last)
}

func taskStamp(t core.BoardTask) string { return t.State + "|" + t.Claimant }

// absorb takes in a new read: the first one is the baseline (everything on it is already seen), a
// later one leaves a row marked new when it appeared or changed. Threads the person just wrote to
// are seen, and rows that left the board are forgotten.
func (s *boardSection) absorb() {
	if s.err != nil {
		return
	}
	st := map[string]string{}
	for _, t := range s.report.Threads {
		st["t:"+t.Root.ID] = threadStamp(t)
	}
	for _, t := range s.report.Tasks {
		st["k:"+t.ID] = taskStamp(t)
	}
	s.stamp = st
	if !s.baselined {
		s.baselined = true
		for id, v := range st {
			s.seen[id] = v
		}
		for _, t := range s.report.Threads {
			if at, err := time.Parse(time.RFC3339, activityAt(t)); err == nil && at.After(s.baseAt) {
				s.baseAt = at
			}
		}
	}
	// a thread that was already old when the first read was made, and only now comes into the bounded
	// read (the channels it is in became more active), is not news
	for _, t := range s.report.Threads {
		id := "t:" + t.Root.ID
		if _, ok := s.seen[id]; ok {
			continue
		}
		if at, err := time.Parse(time.RFC3339, activityAt(t)); err != nil || !at.After(s.baseAt) {
			s.seen[id] = st[id]
		}
	}
	for id := range s.mine {
		if v, ok := st[id]; ok {
			s.seen[id] = v
			delete(s.mine, id)
		}
	}
	for id := range s.seen {
		if _, ok := st[id]; !ok {
			delete(s.seen, id)
		}
	}
}

func (s *boardSection) isNew(id string) bool {
	v, ok := s.stamp[id]
	return s.baselined && ok && s.seen[id] != v
}

// markSeen marks the row whose message is on screen (beside the list, or drilled into) as seen.
func (s *boardSection) markSeen() {
	if !s.active || !s.loaded || s.err != nil || s.Capturing() || (isStacked(s.width()) && !s.drilled) {
		return
	}
	if s.cursor < s.rowCount() {
		id := s.rowAt(s.cursor).id
		if v, ok := s.stamp[id]; ok && s.seen[id] != v {
			s.seen[id] = v
			s.rev++ // the row's mark changed: cached lines still show the old one
		}
	}
}

// stateLines is the Board before it can list anything, as one framed panel: loading, not connected
// (the tool is there but no board is set up), or why the read failed.
func (s *boardSection) stateView() string {
	th, w := s.th, s.width()
	inner := innerW(w)
	if !s.loaded {
		return loadingView(th, "Board", w, s.h)
	}
	var nc *core.NotConnectedError
	if errors.As(s.err, &nc) { // the tool is there but no board is set up: say how to connect
		reason, how := nc.Reason, nc.HowToConnect
		if reason == core.BoardNotSetUpReason {
			reason = "No board is configured."
			how = "Run abacus config set board_url <url>."
		}
		if how == reason {
			how = ""
		}
		return joinLines(notConnectedBox(th, "Board", reason, how, w, s.h))
	}
	body := unavailableBody(th, s.err.Error(), inner)
	body = append(body, "")
	body = append(body, wrap(th.Text(KindMuted, strings.ToLower(core.HowToConnectBoardDegraded[:1])+core.HowToConnectBoardDegraded[1:]), inner)...)
	return joinLines(stateBox(th, "Board", body, w, s.h))
}

func (s *boardSection) View() string {
	if s.mode != bmList {
		return joinLines(s.composeView())
	}
	if s.fil.mode != filterNone {
		return joinLines(s.fil.filterView(s.th, s.width(), s.h, s.filter.text))
	}
	if s.loaded && s.err == nil {
		return s.connectedView()
	}
	return s.stateView()
}

// replyDesc is what a reply form says it answers: the message, where, by whom, and its first line.
func replyDesc(m core.BoardMessage) string {
	d := hash + san(m.ID) + " in " + orDash(m.Channel)
	if m.Author != "" {
		d += " by " + san(m.Author)
	}
	if l := firstLine(m.Text); l != "" {
		d += ": " + san(l)
	}
	return d
}

// ageText is how long ago an ISO time was, as the search results say it ("3m", "15h", "2d").
func ageText(iso string) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return "-"
	}
	return core.SearchAge(nowFn().Sub(t))
}

// threadCols and taskCols are the board tables: the id (with its new marker) and the text always stay;
// the channel, author, age and claimant drop first as the panel narrows.
var (
	threadCols = table{cols: []column{{min: 9, max: 9, prio: 0}, {min: 6, max: 14, prio: 2}, {min: 6, max: 14, prio: 3}, {min: 3, max: 8, prio: 2}, {min: 8, prio: 1}}, gap: 2}
	taskCols   = table{cols: []column{{min: 9, max: 9, prio: 0}, {min: 5, max: 10, prio: 0}, {min: 6, max: 16, prio: 3}, {min: 8, prio: 1}}, gap: 2}
)

// boardChanRows is how many lines of the list the channel names may take.
const boardChanRows = 2

// chanLines are the channel names, newest activity first, as at most boardChanRows lines and a
// count of the rest (the new-thread form lists them all, filtered as you type).
func chanLines(th Theme, chans []core.BoardChannel, iw int) []string {
	var names []string
	for _, c := range chans {
		name := san(c.Path)
		if c.Threads > 0 { // a board that gives no counts shows none
			name += th.Text(KindMuted, fmt.Sprintf(" (%d)", c.Threads))
		}
		names = append(names, name)
	}
	for shown := len(names); ; shown-- {
		lines := wrap(strings.Join(names[:shown], " "+th.G("·")+" "), iw)
		if shown == 0 {
			return nil
		}
		if shown == len(names) && len(lines) <= boardChanRows {
			return lines
		}
		if len(lines) <= boardChanRows-1 || shown == 1 {
			return append(lines, th.Text(KindMuted, fmt.Sprintf("+%d more channels", len(names)-shown)))
		}
	}
}

// markCell is the id cell of a row, led by a dot when the row appeared or changed since the person
// last looked (a space otherwise, so the ids line up).
func (s *boardSection) markCell(th Theme, row, id string) (styled, plain string) {
	if s.isNew(row) {
		return th.Text(KindAccent, th.G("●")) + id, th.G("●") + id
	}
	return " " + id, " " + id
}

// threadRows and taskRows are the board's two tables. The id cell is led by a one-cell mark and the hash.
// Threads are never cached: their age cell depends on the wall clock, so a cached line would freeze it
// between reports. Tasks carry no age, so they use the cache.
func (s *boardSection) threadRows(ts []core.BoardThread) lazyRows {
	th := s.th
	return lazyRows{tb: threadCols, cursor: s.cursor,
		raw: func(i, c int) (string, int) {
			t := &ts[i]
			switch c {
			case 0:
				return t.Root.ID, 2
			case 1:
				return t.Root.Channel, 0
			case 2:
				return t.Root.Author, 0
			case 3:
				return ageText(activityAt(*t)), 0
			}
			return firstLine(t.Root.Text), 0
		},
		cells: func(i int, selected bool) []string {
			t := ts[i]
			id, idPlain := s.markCell(th, "t:"+t.Root.ID, hash+san(t.Root.ID))
			author, age := orDash(t.Root.Author), ageText(activityAt(t))
			if selected {
				id = idPlain
			} else {
				author, age = th.Tint(t.Root.Author, author), th.Text(KindMuted, age)
			}
			return []string{id, orDash(t.Root.Channel), author, age, san(firstLine(t.Root.Text))}
		}}
}

func (s *boardSection) taskRows(ts []core.BoardTask, cursor int) lazyRows {
	th := s.th
	return lazyRows{tb: taskCols, cursor: cursor, cache: s.rowCache, revision: s.rev,
		cacheKey: func(i int) string { return "k:" + ts[i].ID },
		raw: func(i, c int) (string, int) {
			t := &ts[i]
			switch c {
			case 0:
				return t.ID, 2
			case 1:
				return t.State, 0
			case 2:
				return t.Claimant, 0
			}
			return firstLine(t.Text), 0
		},
		cells: func(i int, selected bool) []string {
			t := ts[i]
			id, idPlain := s.markCell(th, "k:"+t.ID, hash+san(t.ID))
			claimant := orDash(t.Claimant)
			if selected {
				id = idPlain
			} else {
				claimant = th.Tint(t.Claimant, claimant)
			}
			return []string{id, orDash(t.State), claimant, san(firstLine(t.Text))}
		}}
}

// connectedView is the board as a framed list (channels, threads, tasks) with the selected message
// or task in a detail panel beside it from bpWide columns, or after Enter below that.
func (s *boardSection) connectedView() string {
	th, w := s.th, s.width()
	r := s.visibleReport()
	notice := s.notice
	if s.filter.err != nil {
		notice = "Invalid filter: " + core.Sanitize(s.filter.err.Error())
	}
	h := s.bodyH(notice)
	line := s.filterLine()
	if line != "" && h > 0 {
		h = max(h-1, 1)
	}
	g := duoLayout(w, h)
	iw := g.listInner()
	canPost := s.writer != nil

	title := th.titled("Board", r.Source)
	lines := wrap(r.Summarize(), iw)
	if r.Reason != "" {
		lines = append(lines, wrap(th.Text(KindWarn, san(r.Reason)), iw)...)
	}
	if r.Truncated != "" {
		lines = append(lines, wrap(th.Text(KindMuted, san(r.Truncated)), iw)...)
	}
	lines = append(lines, "", th.Section("Channels"))
	if len(r.Channels) == 0 {
		lines = append(lines, th.Text(KindMuted, "no channels yet"))
	}
	lines = append(lines, chanLines(th, r.Channels, iw)...)

	lines = append(lines, "", th.Section("Recent threads"))
	if len(r.Threads) == 0 {
		none := "no threads yet"
		if !s.filter.q.Empty() {
			none = "no matching threads"
		} else if canPost {
			none += ": press n to start one"
		}
		lines = append(lines, wrap(th.Text(KindMuted, none), iw)...)
	}
	// The rows are blank until the window is known, and then only those in it are drawn.
	firstThread := len(lines)
	lines = append(lines, make([]string, len(r.Threads))...)
	lines = append(lines, "", th.Section("Tasks"))
	if len(r.Tasks) == 0 {
		none := "no open tasks"
		if !s.filter.q.Empty() {
			none = "no matching tasks"
		}
		lines = append(lines, th.Text(KindMuted, none))
	}
	firstTask := len(lines)
	lines = append(lines, make([]string, len(r.Tasks))...)
	// the cursor runs over threads then tasks
	cursorLine := firstThread + s.cursor
	if s.cursor >= len(r.Threads) {
		cursorLine = firstTask + (s.cursor - len(r.Threads))
	}
	lo, hi := windowSpan(len(lines), cursorLine, g.inner, s.top)
	s.threadRows(r.Threads).draw(th, iw, lines[firstThread:firstThread+len(r.Threads)], lo-firstThread, hi-firstThread)
	s.taskRows(r.Tasks, s.cursor-len(r.Threads)).draw(th, iw, lines[firstTask:], lo-firstTask, hi-firstTask)

	detailTitle, detail := "Message", []string(nil)
	if s.cursor < s.rowCount() {
		row := s.rowAt(s.cursor)
		if strings.HasPrefix(row.id, "k:") {
			detailTitle = "Task"
		} else {
			detailTitle = "Thread"
		}
		detail = nil
		for _, b := range row.body() {
			detail = append(detail, wrap(b, g.detail-panelChromeW)...)
		}
		if s.cursorCut() {
			detail = append(detail, "", th.Text(KindMuted, th.GS(fmt.Sprintf("… cut at %d characters: the board has more", core.BoardMaxText))))
		}
	}
	list := windowLines(th, lines, cursorLine, g.inner, &s.top)
	body := g.draw(th, title, list, detailTitle, scrollLines(th, detail, g.inner, &s.detailOff), s.drilled)
	if line != "" {
		body = append(body, th.Trunc(line, w))
	}
	if notice != "" {
		body = append(body, noticeLine(th, w, notice)...)
	}
	return joinLines(body)
}

// cursorCut is whether the selected message was cut short by the read.
func (s *boardSection) cursorCut() bool {
	r := s.visibleReport()
	if s.cursor >= s.rowCount() {
		return false
	}
	if s.cursor < len(r.Threads) {
		t := r.Threads[s.cursor]
		return t.Root.Cut || (t.Last != nil && t.Last.Cut)
	}
	return r.Tasks[s.cursor-len(r.Threads)].Cut
}

// activityAt is when a thread last changed: its latest reply, else its root.
func activityAt(t core.BoardThread) string {
	if t.Last != nil && t.Last.At != "" {
		return t.Last.At
	}
	return t.Root.At
}

// scrollLines shows rows lines of lines from *off (rows <= 0: all), with a last row that says which
// lines are shown when it cuts. *off is clamped to the text.
func scrollLines(th Theme, lines []string, rows int, off *int) []string {
	if rows <= 0 || len(lines) <= rows {
		*off = 0
		return lines
	}
	if rows == 1 {
		return lines[:1]
	}
	vis := rows - 1
	*off = max(0, min(*off, len(lines)-vis))
	out := append([]string(nil), lines[*off:*off+vis]...)
	return append(out, th.Text(KindMuted, fmt.Sprintf("%s %d-%d of %d: pgup/pgdn", th.G("↕"), *off+1, *off+vis, len(lines))))
}
