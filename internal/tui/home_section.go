package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/pulls"
)

// The home screen: what needs you, what is being worked on now, and what was done today, in plain words.
// It is the first screen when no tab is asked for. The tabs are one key away (v) and 0 comes back.
// Judgement about what belongs where is core.BuildHome; this file reads, draws and asks before it acts.

// PullClient reads and merges GitHub pull requests for the home screen.
type PullClient interface {
	MergedToday(context.Context) ([]core.MergedPull, int, error)
	States(context.Context, []core.PullRef) map[string]core.PullState
	PlanMerge(context.Context, core.PullRef) (pulls.MergePlan, error)
	Merge(context.Context, pulls.MergePlan) error
}

// WithHome shows the home screen first when no tab was asked for. The client is built over the cockpit's
// audit log and is not used in a demo.
func WithHome(client func(core.Audit) PullClient) Option {
	return func(c *config) { c.home = client }
}

var (
	keyHome      = key.NewBinding(key.WithKeys("0"), key.WithHelp("0", "home"))
	keyHomeViews = key.NewBinding(key.WithKeys("v", "tab"), key.WithHelp("v", "other views"))
	keyHomeMerge = key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "merge"))
	keyHomeSplit = key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "split"))
	keyHomeRetry = key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "retry"))
	keyHomeOpen  = key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "open"))
	keyHomeAside = key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "dismiss"))
	keyHomeBack  = key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "bring back"))
	keyHomeMore  = key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "idle"))
	keyHomeLess  = key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "hide idle"))
	keyHomeFind  = key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "find"))
	keyHomeClose = key.NewBinding(key.WithKeys("esc", "n"), key.WithHelp("esc", "close"))
)

type homeMsg struct {
	factory core.FactoryInput
	sources []core.FactorySourceRead
	at      time.Time
	session uint64
	seq     int
}

// homePullsMsg is GitHub's part of the screen, which comes later than the local part.
type homePullsMsg struct {
	merged  []core.MergedPull
	total   int
	err     error
	states  map[string]core.PullState
	session uint64
}

type homeTickMsg struct{ session uint64 }

// homePlan is an action that was checked and waits for a yes.
type homePlan struct {
	title       string
	lines, argv []string
	apply       func(context.Context) (string, error)
}

type homeStage int

const (
	homeChecking homeStage = iota
	homeAsking
	homeDoing
	homeFailed
)

type homeAction struct {
	n       int
	stage   homeStage
	plan    homePlan
	message string
}

type homePlanMsg struct {
	plan    homePlan
	err     error
	session uint64
	n       int
}

type homeDoneMsg struct {
	notice  string
	err     error
	session uint64
	n       int
}

type homeRowKind int

const (
	homeRowNeed homeRowKind = iota
	homeRowAside
	homeRowWork
	homeRowIdle
	homeRowDone
)

// homeRow is one selectable line; exactly the field its kind names is set.
type homeRow struct {
	kind homeRowKind
	need core.HomeNeed
	work core.HomeWork
	done core.MergedPull
}

func (r homeRow) id() string {
	switch r.kind {
	case homeRowNeed, homeRowAside:
		return "need:" + r.need.Key
	case homeRowDone:
		return "done:" + r.done.URL()
	}
	return "work:" + r.work.ID + ":" + r.work.Title
}

type homeSection struct {
	readLocal func(context.Context, time.Time) (core.FactoryInput, []core.FactorySourceRead)
	pulls     PullClient // nil in a demo
	actor     core.QueueActor
	audit     core.Audit
	dismissed core.Dismissed
	openURL   func(string) error
	homeDir   string
	demo      bool
	th        Theme
	geom
	listNav

	in         core.HomeInput
	data       core.Home
	loaded     bool
	pullsKnown bool
	visible    bool
	busy       bool
	pullsBusy  bool
	ticking    bool
	session    uint64
	seq        int
	actions    int
	act        *homeAction
	idle       bool // idle sessions and dismissed items are shown
	detail     bool
	detailOff  int
	notice     string
}

func newHomeSection(readLocal func(context.Context, time.Time) (core.FactoryInput, []core.FactorySourceRead), client PullClient, adapterArgv []string, audit core.Audit, demo bool) *homeSection {
	s := &homeSection{readLocal: readLocal, pulls: client, audit: audit, openURL: openValidatedBrowserURL, demo: demo, th: DefaultTheme()}
	s.homeDir, _ = os.UserHomeDir()
	if demo {
		s.pulls, s.pullsKnown = nil, true
		s.in.Merged = demoMerged(nowFn())
		return s
	}
	s.dismissed = core.DefaultDismissed()
	if len(adapterArgv) > 0 {
		s.actor = core.NewFactoryActor(adapterArgv)
	}
	return s
}

func demoMerged(now time.Time) []core.MergedPull {
	out := []core.MergedPull{
		{PullRef: core.PullRef{Owner: "demo", Repo: "shop", Number: 212}, Title: "Keep the basket when a session expires", Factory: true},
		{PullRef: core.PullRef{Owner: "demo", Repo: "api", Number: 88}, Title: "Say how long to wait when a client is rate limited"},
		{PullRef: core.PullRef{Owner: "demo", Repo: "shop", Number: 209}, Title: "Round prices once, at the end", Factory: true},
	}
	for i := range out {
		out[i].At = now.Add(-time.Duration(i*50+12) * time.Minute)
	}
	return out
}

func (s *homeSection) SetTheme(t Theme)     { s.th = t }
func (s *homeSection) setSession(id uint64) { s.session = id }
func (s *homeSection) Capturing() bool      { return s.act != nil }
func (s *homeSection) Init() tea.Cmd        { return nil }

func (s *homeSection) activate() tea.Cmd {
	s.visible = true
	cmds := []tea.Cmd{s.fetch(), s.fetchPulls()}
	if !s.ticking && !s.demo {
		s.ticking = true
		cmds = append(cmds, s.tick())
	}
	return tea.Batch(cmds...)
}

func (s *homeSection) deactivate() { s.visible = false }

func (s *homeSection) tick() tea.Cmd {
	session := s.session
	return tea.Tick(factoryPollEvery, func(time.Time) tea.Msg { return homeTickMsg{session: session} })
}

func (s *homeSection) fetch() tea.Cmd {
	if s.busy {
		return nil
	}
	s.busy = true
	s.seq++
	read, session, seq := s.readLocal, s.session, s.seq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		now := nowFn()
		f, src := read(ctx, now)
		return homeMsg{factory: f, sources: src, at: now, session: session, seq: seq}
	}
}

// fetchPulls asks for GitHub's part. The client keeps its answers for minutes, so this is cheap to repeat.
func (s *homeSection) fetchPulls() tea.Cmd {
	if s.pulls == nil || s.pullsBusy {
		return nil
	}
	s.pullsBusy = true
	var refs []core.PullRef
	for _, a := range s.in.Factory.Queues.Attention {
		if p := core.ApprovedPull(a.Detail, a.Reason); p != nil {
			refs = append(refs, *p)
		}
	}
	client, session := s.pulls, s.session
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		m := homePullsMsg{session: session}
		m.merged, m.total, m.err = client.MergedToday(ctx)
		m.states = client.States(ctx, refs)
		return m
	}
}

func (s *homeSection) refresh() tea.Cmd { return tea.Batch(s.fetch(), s.fetchPulls()) }

func (s *homeSection) rebuild() {
	s.in.HomeDir, s.in.Dismissed = s.homeDir, s.dismissed.Keys()
	s.data = core.BuildHome(s.in)
	rows := s.rows()
	s.reanchorFunc(len(rows), func(i int) string { return rows[i].id() }, true)
	if len(rows) == 0 {
		s.detail = false
	}
}

func (s *homeSection) rows() []homeRow {
	var out []homeRow
	for _, n := range s.data.Needs {
		out = append(out, homeRow{kind: homeRowNeed, need: n})
	}
	if s.idle {
		for _, n := range s.data.Aside {
			out = append(out, homeRow{kind: homeRowAside, need: n})
		}
	}
	for _, w := range s.data.Working {
		out = append(out, homeRow{kind: homeRowWork, work: w})
	}
	if s.idle {
		for _, w := range s.data.Idle {
			out = append(out, homeRow{kind: homeRowIdle, work: w})
		}
	}
	for _, d := range s.data.Done {
		out = append(out, homeRow{kind: homeRowDone, done: d})
	}
	return out
}

func (s *homeSection) current() (homeRow, bool) {
	rows := s.rows()
	if s.cursor < 0 || s.cursor >= len(rows) {
		return homeRow{}, false
	}
	return rows[s.cursor], true
}

// act is the key that acts on a row, "" when none does.
func (r homeRow) act() core.HomeAct {
	if r.kind == homeRowNeed || r.kind == homeRowAside {
		return r.need.Act
	}
	return core.HomeNone
}

func (r homeRow) url() string {
	switch r.kind {
	case homeRowNeed, homeRowAside:
		return r.need.URL
	case homeRowDone:
		return r.done.URL()
	}
	return r.work.URL
}

func (s *homeSection) Bindings() []key.Binding {
	if s.act != nil {
		switch s.act.stage {
		case homeAsking:
			return []key.Binding{keyYes, keyNo}
		case homeDoing:
			return nil
		}
		return []key.Binding{keyHomeClose}
	}
	r, ok := s.current()
	var out []key.Binding
	if s.detail {
		out = append(out, keyBack)
	} else if ok {
		out = append(out, keyEnter)
	}
	switch r.act() {
	case core.HomeMerge:
		out = append(out, keyHomeMerge)
	case core.HomeSplit:
		if s.actor != nil {
			out = append(out, keyHomeSplit)
		}
	case core.HomeRetry:
		if s.actor != nil {
			out = append(out, keyHomeRetry)
		}
	}
	if ok {
		out = append(out, keyHomeOpen)
	}
	if ok && r.kind == homeRowNeed && r.need.Dismissible() {
		out = append(out, keyHomeAside)
	} else if ok && r.kind == homeRowAside {
		out = append(out, keyHomeBack)
	}
	if s.idle {
		out = append(out, keyHomeLess)
	} else if len(s.data.Idle)+len(s.data.Aside) > 0 {
		out = append(out, keyHomeMore)
	}
	return append(out, keyReload)
}

func (s *homeSection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.resize(msg)
	case homeMsg:
		if msg.session != s.session || msg.seq != s.seq {
			return nil, nil
		}
		s.busy = false
		first := !s.loaded
		s.loaded, s.in.Factory, s.in.Sources, s.in.Now = true, msg.factory, msg.sources, msg.at
		if first { // what GitHub answered first must not hold the selection
			s.listNav = listNav{}
		}
		s.rebuild()
		if first {
			return nil, s.fetchPulls() // only now it is known which pull requests were approved
		}
	case homePullsMsg:
		if msg.session != s.session {
			return nil, nil
		}
		again := !s.pullsKnown && s.loaded
		s.pullsBusy, s.pullsKnown = false, true
		s.in.Merged, s.in.MergedTotal, s.in.MergedErr, s.in.Pulls = msg.merged, msg.total, msg.err, msg.states
		s.rebuild()
		if again {
			return nil, s.fetchPulls()
		}
	case homeTickMsg:
		if msg.session != s.session {
			return nil, nil
		}
		if !s.visible {
			s.ticking = false
			return nil, nil
		}
		return nil, tea.Batch(s.refresh(), s.tick())
	case homePlanMsg:
		if s.act == nil || msg.n != s.act.n || msg.session != s.session {
			return nil, nil
		}
		if msg.err != nil {
			s.act.stage, s.act.message = homeFailed, "Nothing was changed: "+msg.err.Error()
			return nil, nil
		}
		s.act.stage, s.act.plan = homeAsking, msg.plan
	case homeDoneMsg:
		if s.act == nil || msg.n != s.act.n || msg.session != s.session {
			return nil, nil
		}
		if msg.err != nil {
			s.act.stage, s.act.message = homeFailed, msg.err.Error()
			return nil, s.refresh()
		}
		s.act, s.notice, s.detail = nil, msg.notice, false
		return nil, s.refresh()
	case tea.KeyMsg:
		return nil, s.key(msg)
	}
	return nil, nil
}

func (s *homeSection) key(k tea.KeyMsg) tea.Cmd {
	if s.act != nil {
		return s.actionKey(k)
	}
	s.notice = ""
	rows := s.rows()
	r, ok := s.current()
	move := func(d int) {
		if s.detail {
			s.detailOff = max(s.detailOff+d, 0)
			return
		}
		s.step(d, len(rows), func(i int) string { return rows[i].id() })
	}
	switch {
	case key.Matches(k, keyUp):
		move(-1)
	case key.Matches(k, keyDown):
		move(1)
	case key.Matches(k, keyPage):
		move(pageStep(k, 10))
	case key.Matches(k, keyEnter):
		s.detail, s.detailOff = ok, 0
	case key.Matches(k, keyBack):
		s.detail = false
	case key.Matches(k, keyReload):
		return s.refresh()
	case key.Matches(k, keyHomeMore):
		s.idle = !s.idle
		s.rebuild()
	case !ok:
	case key.Matches(k, keyHomeMerge) && r.act() == core.HomeMerge:
		return s.start(s.planMerge(*r.need.Pull))
	case key.Matches(k, keyHomeSplit) && r.act() == core.HomeSplit && s.actor != nil,
		key.Matches(k, keyHomeRetry) && r.act() == core.HomeRetry && s.actor != nil:
		return s.start(s.planHandBack(r.need))
	case key.Matches(k, keyHomeOpen):
		return s.open(r)
	case key.Matches(k, keyHomeAside) && (r.kind == homeRowAside || r.kind == homeRowNeed && r.need.Dismissible()):
		if err := s.dismissed.Set(r.need.Key, r.kind == homeRowNeed, nowFn()); err != nil {
			s.notice = "Not remembered: " + err.Error()
			return nil
		}
		s.notice = "Dismissed. Press i to see it again; it comes back by itself if it happens again."
		if r.kind == homeRowAside {
			s.notice = "Back in the list."
		}
		s.detail = false
		s.rebuild()
	}
	return nil
}

// open shows a row where it lives: its page, or else its row on the tab that knows it.
func (s *homeSection) open(r homeRow) tea.Cmd {
	if u := r.url(); u != "" {
		if err := s.openURL(u); err != nil {
			s.notice = "Could not open it: " + err.Error()
		} else {
			s.notice = "Opened " + u
		}
		return nil
	}
	id, targets := r.work.ID, []core.SearchResult{{Domain: core.DomainAgents, Kind: core.KindAgent, ID: r.work.ID, Target: r.work.ID}}
	if r.kind == homeRowNeed || r.kind == homeRowAside || r.work.Who == "Factory" {
		id = r.need.ID
		kind := core.KindAttention
		if id == "" {
			id, kind = r.work.ID, core.KindRun
		}
		targets = []core.SearchResult{{Domain: core.DomainTasks, Kind: core.KindTask, ID: id, Target: id}, {Domain: core.DomainQueues, Kind: kind, ID: id, Target: id}}
	}
	return func() tea.Msg { return factoryJumpMsg{label: id, targets: targets} }
}

// start checks an action in the background; nothing is changed until the plan is confirmed.
func (s *homeSection) start(plan func(context.Context) (homePlan, error)) tea.Cmd {
	if s.demo {
		s.notice = "This is sample data: there is nothing to change."
		return nil
	}
	s.actions++
	s.act = &homeAction{n: s.actions}
	session, n := s.session, s.actions
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		p, err := plan(ctx)
		return homePlanMsg{plan: p, err: err, session: session, n: n}
	}
}

func (s *homeSection) planMerge(p core.PullRef) func(context.Context) (homePlan, error) {
	client := s.pulls
	return func(ctx context.Context) (homePlan, error) {
		if client == nil {
			return homePlan{}, errors.New("GitHub is not connected")
		}
		mp, err := client.PlanMerge(ctx, p)
		if err != nil {
			return homePlan{}, err
		}
		return homePlan{title: fmt.Sprintf("Merge #%d?", p.Number), lines: mp.Lines, argv: mp.Argv(), apply: func(ctx context.Context) (string, error) {
			return fmt.Sprintf("Merged #%d in %s.", p.Number, p.Repo), client.Merge(ctx, mp)
		}}, nil
	}
}

// planHandBack returns a stopped task to the factory. A split is the factory's own work: abacus shows the
// parts it proposed and never files issues itself.
func (s *homeSection) planHandBack(n core.HomeNeed) func(context.Context) (homePlan, error) {
	actor, audit := s.actor, s.audit
	return func(ctx context.Context) (homePlan, error) {
		ap, err := core.PlanAction(ctx, actor, core.ActionRequest{Action: core.ActionRetry, Issue: n.ID, Host: n.SSHHost, Instance: n.Instance, Via: core.ActionVia("tui")})
		if ae := (*core.ActionError)(nil); errors.As(err, &ae) && ae.Code == "unsupported" && strings.Contains(ae.Message, "stateapi.actions") {
			return homePlan{}, fmt.Errorf("the factory in %s does not take commands yet. To allow it, set `actions: true` under `stateapi:` in its Lambe config", n.Repo)
		}
		if err != nil {
			return homePlan{}, err
		}
		p := homePlan{title: "Try this task again?", argv: ap.Argv, lines: []string{n.Title, "The factory in " + n.Repo + " starts it again."}}
		done := "Handed back to the factory."
		if n.Act == core.HomeSplit {
			p.title = "Split this task?"
			p.lines = []string{n.Title, fmt.Sprintf("Hands the task back to the factory in %s, to file as %d issues:", n.Repo, len(n.Parts))}
			if len(n.Parts) == 0 {
				p.lines[1] = "Hands the task back to the factory in " + n.Repo + ", to file as smaller issues."
			}
			for i, part := range n.Parts {
				p.lines = append(p.lines, fmt.Sprintf("%d. %s", i+1, strings.TrimLeft(part, "-*0123456789. ")))
			}
			p.lines = append(p.lines, "abacus files nothing itself. A factory that cannot split yet sends the task back here.")
		}
		applier := core.NewActionApplier(actor, audit)
		p.apply = func(ctx context.Context) (string, error) {
			_, err := applier.Apply(ctx, ap.Confirm())
			if err != nil {
				return "", errors.New(core.DescribeWriteError(err))
			}
			return done, nil
		}
		return p, nil
	}
}

func (s *homeSection) actionKey(k tea.KeyMsg) tea.Cmd {
	switch a := s.act; a.stage {
	case homeDoing: // the write is on its way
	case homeAsking:
		switch {
		case key.Matches(k, keyYes):
			if !confirmFits(s.th, "", a.plan.lines, a.plan.argv, s.width(), s.h) {
				return nil // a clipped plan is not what was reviewed
			}
			a.stage = homeDoing
			apply, session, n := a.plan.apply, s.session, a.n
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
				defer cancel()
				notice, err := apply(ctx)
				return homeDoneMsg{notice: notice, err: err, session: session, n: n}
			}
		case key.Matches(k, keyNo):
			s.act, s.notice = nil, "Canceled: nothing was changed."
		}
	default:
		if key.Matches(k, keyHomeClose) {
			s.act = nil
		}
	}
	return nil
}

func (s *homeSection) selectRow(d int) {
	rows := s.rows()
	s.listNav.selectRow(d, len(rows), func(i int) string { return rows[i].id() })
}

func (s *homeSection) View() string {
	w, h := s.width(), s.h
	switch {
	case s.act != nil:
		return strings.Join(s.actionView(w, h), "\n")
	case !s.loaded:
		return s.th.Text(KindMuted, s.th.GS("Looking at your work…"))
	case s.detail:
		return strings.Join(s.detailView(w, h), "\n")
	}
	return strings.Join(s.listView(w, h), "\n")
}

func (s *homeSection) actionView(w, h int) []string {
	a := s.act
	switch a.stage {
	case homeChecking:
		return box(s.th, "Checking", []string{s.th.GS("Checking what this would do…")}, w, h)
	case homeFailed:
		return box(s.th, "Not done", wrap(s.th.Text(KindFail, san(a.message)), innerW(w)), w, h)
	}
	return reviewBox(s.th, a.plan.title, confirmBody(s.th, "", a.plan.lines, a.plan.argv, a.stage == homeDoing, innerW(w)), w, h)
}

func (s *homeSection) detailView(w, h int) []string {
	r, ok := s.current()
	if !ok {
		return nil
	}
	in := innerW(w)
	var body []string
	text := func(k Kind, t string) {
		for l := range strings.SplitSeq(t, "\n") {
			for _, x := range wrap(san(l), in) {
				if k != KindOK {
					x = s.th.Text(k, x)
				}
				body = append(body, x)
			}
		}
	}
	title := "Needs you"
	switch r.kind {
	case homeRowNeed, homeRowAside:
		n := r.need
		body = append(body, s.th.Header.Render(s.th.Trunc(n.Title, in)))
		text(KindMuted, n.Repo+"  "+n.ID)
		body = append(body, "")
		text(KindWarn, n.Why)
		if n.Blocks > 0 {
			text(KindWarn, fmt.Sprintf("%d queued tasks wait for this one.", n.Blocks))
		}
		if len(n.Parts) > 0 {
			body = append(body, "", s.th.Section("Smaller tasks the factory proposed"))
			for _, p := range n.Parts {
				body = append(body, hang("  ", s.th.GS(san(p)), in)...)
			}
		} else if n.Detail != "" {
			body = append(body, "")
			text(KindOK, n.Detail)
		}
	case homeRowDone:
		title = "Done today"
		body = append(body, s.th.Header.Render(s.th.Trunc(r.done.Title, in)))
		text(KindMuted, fmt.Sprintf("%s  #%d  merged %s", r.done.Slug(), r.done.Number, r.done.At.Local().Format("15:04")))
		if r.done.Factory {
			text(KindMuted, "The factory did this one.")
		}
	default:
		title = "Working now"
		if r.kind == homeRowIdle {
			title = "Idle"
		}
		body = append(body, s.th.Header.Render(s.th.Trunc(r.work.Title, in)))
		text(KindMuted, r.work.Repo+"  "+r.work.Path)
		body = append(body, "")
		text(KindOK, r.work.Who+", "+r.work.Step)
		if r.work.For != "" {
			text(KindOK, "Running for "+r.work.For)
		}
		if r.work.Seen != "" {
			text(KindOK, "Last heard from "+r.work.Seen+" ago")
		}
	}
	if u := r.url(); u != "" {
		body = append(body, "")
		text(KindAccent, u)
	}
	body, s.detailOff = scrollWindow(s.th, body, s.detailOff, max(h-panelChromeH, 1))
	return box(s.th, title, body, w, h)
}

// homeCols are the widths of a row's columns; repo is 0 on a narrow screen.
type homeCols struct{ title, repo, why, key int }

func homeColsFor(w int) homeCols {
	c := homeCols{repo: 12, why: 31, key: 9}
	switch {
	case w < bpCompact:
		c.repo, c.why = 0, 15
	case w < bpWide:
		c.repo, c.why = 0, 29
	}
	c.title = w - 2 - c.why - c.key - 2
	if c.repo > 0 {
		c.title -= c.repo + 1
	}
	c.title = max(c.title, 1)
	return c
}

func (s *homeSection) row(c homeCols, selected bool, title, repo, why string, k Kind, last string) string {
	th := s.th
	mark := "  "
	if selected {
		mark = th.G("▸") + " "
	}
	cells := []string{mark + th.fitTo(san(title), c.title)}
	why, last = th.fitTo(san(why), c.why), th.fitTo(last, c.key)
	repo = th.fitTo(san(repo), c.repo)
	if selected {
		if c.repo > 0 {
			cells = append(cells, repo)
		}
		return th.Selected.Render(strings.Join(append(cells, why, last), " "))
	}
	if c.repo > 0 {
		cells = append(cells, th.Text(KindMuted, repo))
	}
	lastKind := KindMuted
	if k == KindWarn {
		lastKind = KindAccent
	}
	return strings.Join(append(cells, th.Text(k, why), th.Text(lastKind, last)), " ")
}

var homeActWords = map[core.HomeAct]string{core.HomeMerge: "m merge", core.HomeSplit: "s split", core.HomeRetry: "t retry", core.HomeOpen: "o open"}

func (s *homeSection) rowLine(c homeCols, r homeRow, selected bool) string {
	switch r.kind {
	case homeRowNeed, homeRowAside:
		act := homeActWords[r.need.Act]
		if (r.need.Act == core.HomeSplit || r.need.Act == core.HomeRetry) && s.actor == nil && !s.demo {
			act = ""
		}
		if r.kind == homeRowAside {
			return s.row(c, selected, r.need.Title, r.need.Repo, "Dismissed", KindMuted, "x back")
		}
		return s.row(c, selected, r.need.Title, r.need.Repo, r.need.Why, KindWarn, act)
	case homeRowDone:
		what := fmt.Sprintf("Merged #%d", r.done.Number)
		if c.repo == 0 {
			what = fmt.Sprintf("%s #%d", r.done.Repo, r.done.Number)
		}
		if r.done.Factory {
			what += " by factory"
		}
		return s.row(c, selected, r.done.Title, r.done.Repo, what, KindOK, r.done.At.Local().Format("15:04"))
	}
	w := r.work
	title, last := w.Title, w.For
	if w.Child {
		title = s.th.G("└") + " " + title
	}
	if last == "" && r.kind == homeRowIdle && w.Seen != "" {
		last = w.Seen + " ago"
	}
	kind := KindOK
	if r.kind == homeRowIdle {
		kind = KindMuted
	} else if w.Step == core.HomeMayWait {
		kind = KindWarn
	}
	return s.row(c, selected, title, w.Repo, w.Who+", "+w.Step, kind, last)
}

// homeShare divides rows lines between the three lists: each is sure of a few, and what one does not need
// goes to the next, in the order of the screen.
func homeShare(rows, needs, working, done int) (int, int, int) {
	n := min(needs, max(rows-min(working, 5)-min(done, 4), rows/3, 1))
	w := min(working, max(rows-n-min(done, 4), 1))
	d := min(done, max(rows-n-w, 0))
	n = min(needs, max(rows-w-d, n))
	return n, w, d
}

func (s *homeSection) listView(w, h int) []string {
	c, rows := homeColsFor(w), s.rows()
	var groups [3][]homeRow
	for _, r := range rows {
		g := 0
		switch r.kind {
		case homeRowWork, homeRowIdle:
			g = 1
		case homeRowDone:
			g = 2
		}
		groups[g] = append(groups[g], r)
	}
	empty := [3]string{"Nothing needs you.", "Nothing is running.", "Nothing merged yet today."}
	if len(s.data.Notes) > 0 {
		empty[0] = "Nothing needs you in the part abacus could read."
	}
	switch {
	case !s.pullsKnown:
		empty[2] = s.th.GS("Asking GitHub…")
	case s.data.DoneProblem != "":
		empty[2] = "Today's merges could not be read. " + s.data.DoneProblem
	}
	gaps := 0
	if h <= 0 || h >= 24 {
		gaps = 1
	}
	if h <= 0 {
		h = len(rows) + 3 + 3 + 1 + 2*gaps
	}
	size := [3]int{max(len(groups[0]), 1), max(len(groups[1]), 1), max(len(groups[2]), 1)}
	var show [3]int
	show[0], show[1], show[2] = homeShare(max(h-3-1-2*gaps, 3), size[0], size[1], size[2])
	heads := [3]string{"Needs you", "Working now", "Done today"}
	counts := [3]int{len(s.data.Needs), s.data.WorkingCount(), s.data.DoneTotal}
	kinds := [3]Kind{KindFail, KindOK, KindAccent}
	var out []string
	at := 0 // the index of the group's first row in rows
	for g, list := range groups {
		if g > 0 && gaps > 0 {
			out = append(out, "")
		}
		kind := kinds[g]
		if counts[g] == 0 {
			kind = KindMuted
		}
		head := s.th.BoldText(kind, heads[g]) + " " + s.th.Text(KindMuted, fmt.Sprint(counts[g])+" ")
		out = append(out, head+s.th.Divider.Render(strings.Repeat(s.th.GS("─"), max(w-lipgloss.Width(head), 0))))
		if len(list) == 0 {
			if show[g] > 0 {
				out = append(out, s.th.Text(KindMuted, s.th.Trunc("  "+san(empty[g]), w)))
			}
			continue
		}
		n, top := show[g], 0
		cur := s.cursor - at
		if n < len(list) {
			n = max(n-1, 0) // the last line says how many more there are
			if cur >= 0 && cur < len(list) && cur >= n {
				top = min(cur-n+1, len(list)-n)
			}
		}
		for i := top; i < top+n; i++ {
			out = append(out, s.rowLine(c, list[i], at+i == s.cursor))
		}
		if show[g] > 0 && n < len(list) {
			out = append(out, s.th.Text(KindMuted, fmt.Sprintf("  %d more", len(list)-n)))
		}
		at += len(list)
	}
	if s.notice != "" {
		return append(out, s.th.Text(KindWarn, s.th.Trunc(san(s.notice), w)))
	}
	return append(out, s.th.Text(KindMuted, s.th.Trunc(s.footnote(), w)))
}

// footnote is one line about what is not in the lists.
func (s *homeSection) footnote() string {
	var out []string
	for _, n := range s.data.Notes {
		out = append(out, san(n)+".")
	}
	if s.data.DoneProblem != "" && len(s.data.Done) > 0 {
		out = append(out, "GitHub: "+san(s.data.DoneProblem)+".")
	}
	switch n := s.data.Queued; {
	case n == 1:
		out = append(out, "1 task is queued.")
	case n > 1:
		out = append(out, fmt.Sprintf("%d tasks are queued.", n))
	}
	if !s.idle {
		if n := len(s.data.Idle); n == 1 {
			out = append(out, "1 idle session is hidden (i).")
		} else if n > 1 {
			out = append(out, fmt.Sprintf("%d idle sessions are hidden (i).", n))
		}
		if n := len(s.data.Aside); n > 0 {
			out = append(out, fmt.Sprintf("%d dismissed (i).", n))
		}
	}
	return strings.Join(out, " ")
}

// homeFactoryWord is how the factory is, or "" when there is none here.
func homeFactoryWord(in core.HomeInput) string {
	for _, r := range in.Sources {
		if r.Name == "lambe" && r.Err != nil {
			if r.Partial {
				return "partly read"
			}
			return "not read"
		}
	}
	switch q := in.Factory.Queues; {
	case q.State != core.Connected:
		return ""
	case q.Header.Source == core.SourceTracker:
		return "not running"
	}
	return "ok"
}

// headline is the screen's first line: the three counts, then what was read and when.
func (s *homeSection) headline(w int) string {
	left := s.th.Title.Render(brand.Name)
	if !s.loaded {
		return left
	}
	needs := fmt.Sprintf("%d need you", len(s.data.Needs))
	if len(s.data.Needs) == 1 {
		needs = "1 needs you"
	}
	left += "  " + s.th.GS(fmt.Sprintf("%s · %d working · %d done today", needs, s.data.WorkingCount(), s.data.DoneTotal))
	var right []string
	if word := homeFactoryWord(s.in); word != "" {
		right = append(right, "factory "+word)
	}
	for _, r := range s.in.Sources {
		if r.Name == "lambe" {
			continue
		}
		state := " ok"
		if r.Err != nil {
			state = " not read"
		}
		right = append(right, core.SourceTitle(r.Name)+state)
	}
	right = append(right, s.in.Now.Local().Format("15:04"))
	for len(right) > 0 { // the clock outlasts the sources on a narrow screen
		r := s.th.Text(KindMuted, s.th.GS(san(strings.Join(right, " · "))))
		if gap := w - lipgloss.Width(left) - lipgloss.Width(r); gap >= 2 {
			return left + strings.Repeat(" ", gap) + r
		}
		right = right[1:]
	}
	return s.th.Trunc(left, w)
}

// readHomeLocal reads everything that does not need GitHub.
func readHomeLocal(readQueues func(context.Context, time.Time) (core.FactoryInput, []core.FactorySourceRead), sources func() []core.FactorySource, readAgents func(context.Context) core.AgentsReport) func(context.Context, time.Time) (core.FactoryInput, []core.FactorySourceRead) {
	return func(ctx context.Context, now time.Time) (core.FactoryInput, []core.FactorySourceRead) {
		var (
			wg     sync.WaitGroup
			in     core.FactoryInput
			failed []core.FactorySourceRead
			reads  []core.FactorySourceRead
			agents core.AgentsReport
		)
		wg.Add(2)
		go func() { defer wg.Done(); in, failed = readQueues(ctx, now) }()
		go func() { defer wg.Done(); agents = readAgents(ctx) }()
		if sources != nil {
			reads = core.ReadFactorySources(ctx, sources())
		}
		wg.Wait()
		in.Agents, in.Now = agents, now
		return in, append(failed, reads...)
	}
}

// hasWork reads the local part once and says whether the screen has anything to show.
func (s *homeSection) hasWork(ctx context.Context) bool {
	in, src := s.readLocal(ctx, nowFn())
	return in.Queues.State == core.Connected || len(src) > 0 || len(in.Agents.Agents) > 0
}
