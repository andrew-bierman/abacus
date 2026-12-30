package tui

import (
	"context"
	"errors"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

// leasesPollEvery is deliberately slow: the Leases read shells out to a shared production
// hub, so a 5s poll would be too heavy.
const leasesPollEvery = 30 * time.Second

// leasesTickMsg is the Leases refresh timer. It has its own type because the shell broadcasts
// every message to every section.
type leasesTickMsg struct {
	gen     int
	session uint64
}

// leasesRead is one read of the Leases domain: the typed report, or why there is none.
type leasesRead struct {
	report       core.LeasesReport
	unavailable  string // set when there is no report
	howToConnect string // set with unavailable when the fix is something the user can do
}

type leasesMsg struct {
	read    leasesRead
	session uint64
	seq     int // which read answers (0: not said)
}

// readLeases reads the Leases domain through its provider.
func readLeases(ctx context.Context, p core.LeaseProvider) leasesRead {
	r, err := p.Leases(ctx)
	var nc *core.NotConnectedError
	switch {
	case errors.As(err, &nc):
		return leasesRead{unavailable: core.Sanitize(nc.Reason), howToConnect: core.Sanitize(nc.HowToConnect)}
	case err != nil:
		return leasesRead{unavailable: core.Sanitize(err.Error())}
	}
	return leasesRead{report: r}
}

// leasesSection renders the typed LeasesReport as a table in a framed list panel with the selected
// lease in a detail panel beside it. The lease's own state and tone decide each badge; no line of
// text is parsed.
type leasesSection struct {
	read    func(ctx context.Context) leasesRead
	got     leasesRead
	loaded  bool
	readAt  time.Time      // when the last read arrived (global search marks a stale one)
	tick    func() tea.Cmd // injectable so tests never sleep
	session uint64         // the cockpit session this section belongs to, set by Model
	gen     int
	seq     int  // the newest read asked for; an answer of an older one is dropped
	busy    bool // that read has not answered: the timer starts no other
	th      Theme
	geom
	listNav          // ids are the lease resources
	ws      *wsLayer // the optional workspace layer; nil without one
}

func (s *leasesSection) setWorkspace(w *wsLayer) { s.ws = w }
func (s *leasesSection) layer() *wsLayer         { return s.ws }

// wsDetailVisible: the detail pane is drawn beside the list, or on its own once opened.
func (s *leasesSection) wsDetailVisible() bool { return !isStacked(s.width()) || s.drilled }

// wsSelected is the lease under the cursor; its resource is the id and the title.
func (s *leasesSection) wsSelected() (core.WorkspaceItem, string, bool) {
	it, ok := s.selectedItem()
	return it, it.ID, ok
}

// leaseItem is the workspace item of a lease: its resource.
func leaseItem(l core.Lease) (core.WorkspaceItem, bool) {
	return itemOf(core.WorkspaceLease, l.Resource, "")
}

func (s *leasesSection) wsItems() []core.WorkspaceItem {
	var items []core.WorkspaceItem
	for _, l := range s.leases() {
		if it, ok := leaseItem(l); ok {
			items = append(items, it)
		}
	}
	return itemList(items...)
}

// selectedItem is the workspace item under the cursor.
func (s *leasesSection) selectedItem() (core.WorkspaceItem, bool) {
	if ls := s.leases(); s.cursor < len(ls) {
		return leaseItem(ls[s.cursor])
	}
	return core.WorkspaceItem{}, false
}

func newLeasesSection(read func(context.Context) leasesRead) *leasesSection {
	s := &leasesSection{read: read, th: DefaultTheme()}
	s.tick = func() tea.Cmd {
		gen, session := s.gen, s.session
		return tea.Tick(leasesPollEvery, func(time.Time) tea.Msg { return leasesTickMsg{gen: gen, session: session} })
	}
	return s
}

func (s *leasesSection) SetTheme(t Theme)     { s.th = t }
func (s *leasesSection) setSession(id uint64) { s.session = id }
func (s *leasesSection) setGen(gen int)       { s.gen, s.seq = gen, gen } // seq too: a read the tab's last section left out is not this one's
func (s *leasesSection) Capturing() bool      { return false }

func (s *leasesSection) leases() []core.Lease { return s.got.report.Leases }

// ids is one stable id per row: the lease resource.
func (s *leasesSection) ids() []string {
	ls := s.leases()
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Resource
	}
	return out
}

func (s *leasesSection) idAt(i int) string { return s.leases()[i].Resource }

func (s *leasesSection) selectRow(d int) { s.listNav.selectRow(d, len(s.leases()), s.idAt) }

func (s *leasesSection) Bindings() []key.Binding {
	enter, back := s.bindings(s.width(), len(s.leases()))
	it, ok := s.selectedItem()
	return append(moveBindings(), enter, back, s.ws.jumpBinding(it, ok))
}

func (s *leasesSection) fetch() tea.Cmd {
	s.busy = true
	s.seq++
	session, seq := s.session, s.seq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		return leasesMsg{read: s.read(ctx), session: session, seq: seq}
	}
}

func (s *leasesSection) refresh() tea.Cmd { return s.fetch() }

func (s *leasesSection) Init() tea.Cmd { return tea.Batch(s.fetch(), s.tick()) }

func (s *leasesSection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case leasesMsg:
		if m.session != 0 && m.session != s.session {
			return s, nil
		}
		if m.seq != 0 && m.seq != s.seq {
			return s, nil
		}
		s.busy = false
		s.got, s.loaded, s.readAt = m.read, true, nowFn()
		s.reanchor(s.ids(), false) // pin: a lease that vanishes and comes back is selected again
		s.settle(len(s.leases()))
		return s, s.ws.fetch(s.wsItems())
	case workspaceMsg:
		s.ws.receive(m)
	case handoffDoneMsg:
		if s.ws.done() && m.err != nil {
			s.ws.note = []string{"The workspace did not open: " + core.Sanitize(m.err.Error())}
		}
	case leasesTickMsg:
		if m.gen != s.gen || (m.session != 0 && m.session != s.session) {
			return s, nil
		}
		if s.busy {
			return s, s.tick()
		}
		return s, tea.Batch(s.fetch(), s.tick())
	case tea.WindowSizeMsg:
		s.resize(m)
		s.fit(s.width())
	case tea.KeyMsg:
		if s.ws.swallow() { // the key that closes the notice does nothing else
			return s, nil
		}
		switch {
		case key.Matches(m, keyWorkspace):
			it, ok := s.selectedItem()
			return s, s.ws.jump(it, ok)
		case key.Matches(m, keyUp):
			s.step(-1, len(s.leases()), s.idAt)
		case key.Matches(m, keyDown):
			s.step(1, len(s.leases()), s.idAt)
		case key.Matches(m, keyPage):
			s.step(pageStep(m, s.h-panelChromeH-2), len(s.leases()), s.idAt)
		case key.Matches(m, keyEnter):
			s.enter(s.width(), len(s.leases()))
		case key.Matches(m, keyBack):
			s.back()
		}
	}
	return s, nil
}

// leaseCols are the table's columns: state, lease, holder, expiry. The state and the lease id keep
// their whole width (min equals max; fitRows still shrinks them to the content), so an identifying
// field is never clipped to make room for a lower-priority one. A higher prio number drops first.
var leaseCols = table{cols: []column{
	{min: 12, max: 12, prio: 0},
	{min: 24, max: 24, prio: 0},
	{min: 8, prio: 2},
	{min: 6, max: 10, prio: 3, right: true},
}, gap: 2}

// listTitle is the list panel's title: the counts and, for a reduced source, where it came from.
func (s *leasesSection) listTitle() string {
	r := s.got.report
	return s.th.titled(s.th.GS("Leases · ")+san(r.Summarize()), string(r.Source))
}

func (s *leasesSection) listLines(g duoGeom) []string {
	th := s.th
	ls := s.leases()
	if len(ls) == 0 {
		return centerBody([]string{th.Text(KindMuted, "no leases held")}, g.listInner(), 0)
	}
	tb := leaseCols
	inner := max(g.listInner()-2, 1) // two cells for the selection marker
	raw := func(i, c int) (string, int) {
		l := &ls[i]
		switch c {
		case 0:
			return string(l.State), 2 // Badge adds 2 cells of padding/parens
		case 1:
			return l.Resource, 0
		case 2:
			return l.Holder, 0
		case 3:
			return l.Expiry(), 0
		default:
			it, ok := leaseItem(*l)
			return s.ws.place(th, it, ok, true), 0
		}
	}
	widths := lazyRows{tb: tb, raw: raw}.fit(inner, len(ls))
	hasWhere := false
	if s.ws.has() && s.width() >= bpUltra {
		withTB := table{cols: append(append([]column(nil), tb.cols...), whereColumn), gap: tb.gap}
		after := lazyRows{tb: withTB, raw: raw}.fit(inner, len(ls))
		fits := after[len(after)-1] > 0
		for i, c := range tb.cols {
			if c.prio <= 1 && after[i] != widths[i] {
				fits = false
				break
			}
		}
		if fits {
			tb, widths, hasWhere = withTB, after, true
		}
	}
	lines := make([]string, len(ls))
	lo, hi := windowSpan(len(ls), s.cursor, g.inner, s.top)
	for i := lo; i < hi; i++ {
		l := ls[i]
		resource := san(l.Resource)
		if i == s.cursor {
			resource = th.Header.Render(resource)
		}
		row := make([]string, 4, 5)
		row[0] = th.Badge(toneKind(l.Tone()), san(string(l.State)))
		row[1] = resource
		row[2] = th.Tint(l.Holder, san(l.Holder))
		row[3] = san(l.Expiry())
		if hasWhere {
			it, ok := leaseItem(l)
			row = append(row, s.ws.place(th, it, ok, i == s.cursor))
		}
		marker := "  "
		if i == s.cursor {
			marker = s.th.GS("▸ ")
		}
		lines[i] = marker + tb.rowT(s.th, widths, row)
	}
	return windowLines(th, lines, s.cursor, g.inner, &s.top)
}

func (s *leasesSection) detailLines() []string {
	th := s.th
	ls := s.leases()
	if s.cursor >= len(ls) {
		return []string{th.Text(KindMuted, "select a row")}
	}
	l := ls[s.cursor]
	field := func(label, v string) string { return th.Label.Render(padTo(label, 12)) + orDash(v) }
	holder := "holder"
	if l.State == core.LeaseStale {
		holder = "last holder"
	}
	out := []string{
		th.Header.Render(orDash(l.Resource)) + " " + th.Badge(toneKind(l.Tone()), san(string(l.State))), "",
		field(holder, l.Holder), field("expires", san(l.Expiry())),
	}
	if d, ok := l.Until(nowFn()); ok && l.State == core.LeaseHeld {
		left := "in " + core.SearchAge(d)
		if d < 0 {
			left = core.SearchAge(-d) + " ago"
		}
		out = append(out, field("remaining", left))
	}
	it, ok := leaseItem(l)
	return append(out, s.ws.detail(th, it, ok, 12)...)
}

func (s *leasesSection) View() string {
	th := s.th
	w := s.width()
	switch {
	case !s.loaded:
		return loadingView(th, "Leases", w, s.h)
	case s.got.unavailable != "" && s.got.howToConnect != "":
		return joinLines(notConnectedBox(th, "Leases", s.got.unavailable, s.got.howToConnect, w, s.h))
	case s.got.unavailable != "":
		return joinLines(stateBox(th, "Leases", unavailableBody(th, s.got.unavailable, innerW(w)), w, s.h))
	}
	if box, ok := s.ws.noteBox(th, w, s.h); ok {
		return joinLines(box)
	}
	g := duoLayout(w, s.h)
	list := s.listLines(g)
	return joinLines(g.draw(th, s.listTitle(), list, "Lease", s.detailLines(), s.drilled))
}
