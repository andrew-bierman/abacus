package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

const factoryPollEvery = 5 * time.Second

var (
	keyFactoryAttention = key.NewBinding(key.WithKeys("!"), key.WithHelp("!", "attention only"))
	keyFactoryJumpAttn  = key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "next attention"))
	keyFactoryHost      = key.NewBinding(key.WithKeys("h", "H"), key.WithHelp("h/H", "host filter"))
	keyFactoryPane      = key.NewBinding(key.WithKeys("]", "["), key.WithHelp("[/]", "switch pane"))
	keyFactoryCollapse  = key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "collapse lane"))
	keyFactoryGoTo      = key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "open item"))
	keyFactoryCopy      = key.NewBinding(key.WithKeys("Y"), key.WithHelp("Y", "copy id"))
)

type factoryPane int

const (
	factoryPaneLanes factoryPane = iota
	factoryPaneAttention
	factoryPaneEvents
)

type factoryLaneRow struct {
	key      string
	isHeader bool
	lane     core.FactoryHostLane
	item     core.FactoryLaneItem
}

type factoryMsg struct {
	snap    core.FactorySnapshot
	err     error
	session uint64
	seq     int
	canAct  bool
}

type factoryTickMsg struct {
	gen     int
	session uint64
}

type factoryCopyDoneMsg struct {
	notice string
}

type factoryJumpMsg struct {
	label   string
	targets []core.SearchResult
}

// factorySection renders the OpenFactory/Beam-style Factory tab:
//  1. Needs You / Blocked rail pinned at the top (focusable via [/])
//  2. Live Host Lanes grouped by host (host filter pills via h/H, collapse via c)
//  3. Moving Cards / Event Stream alongside the selected item's detail (focusable via [/])
//
// It reads from existing Queues (Lambe) and Agents/quota feeds with zero bundled
// host CLIs or shell-outs.
type factorySection struct {
	read          func(context.Context) (core.FactorySnapshot, error)
	readHostSpend func(context.Context) map[string]string
	rexArgv       func(machine string) []string
	handoff       func(argv []string) tea.Cmd
	copyFn        func(string) error
	demo          bool
	th            Theme
	geom

	snap    core.FactorySnapshot
	err     error
	loaded  bool
	visible bool
	busy    bool
	session uint64
	gen     int
	seq     int

	listNav
	attnNav        listNav
	eventNav       listNav
	pane           factoryPane
	hostFilter     string
	collapsedHosts map[string]bool
	collapseGen    uint64
	filter         string
	typing         bool
	attentionOnly  bool
	notice         string

	cacheValid bool
	cacheKey   factoryCacheKey
	cache      factoryDerived

	// actor adds, retries and stops; nil when there is no backend. canAct is the last read's answer.
	actor   core.QueueActor
	audit   core.Audit
	canAct  bool
	act     *factoryAction
	actions int
}

type factoryCacheKey struct {
	collectedAt    string
	lanesLen       int
	lanesPtr       *core.FactoryHostLane
	attnLen        int
	attnPtr        *core.FactoryAttentionItem
	eventsLen      int
	eventsPtr      *core.FactoryEvent
	hostFilter     string
	filter         string
	attentionOnly  bool
	collapseGen    uint64
	collapsedCount int
}

type factoryDerived struct {
	hosts  []string
	lanes  []core.FactoryHostLane
	items  []core.FactoryLaneItem
	rows   []factoryLaneRow
	attn   []core.FactoryAttentionItem
	events []core.FactoryEvent
	maxIDW int
}

func newFactorySection(
	lm *lambe.Module,
	readAgents func(context.Context) core.AgentsReport,
	readTasks func(context.Context) core.TaskSnapshot,
	handoff func([]string) tea.Cmd,
	demo bool,
) *factorySection {
	s := &factorySection{
		th:      DefaultTheme(),
		handoff: handoff,
		copyFn:  osc52Copy,
		demo:    demo,
	}
	if lm != nil {
		s.rexArgv = lm.RexArgv
		s.actor = lm
	}
	s.read = func(ctx context.Context) (core.FactorySnapshot, error) {
		return readFactorySnapshot(ctx, lm, readAgents, readTasks, s.readHostSpend, demo)
	}
	return s
}

func readFactorySnapshot(
	ctx context.Context,
	lm *lambe.Module,
	readAgents func(context.Context) core.AgentsReport,
	readTasks func(context.Context) core.TaskSnapshot,
	readHostSpend func(context.Context) map[string]string,
	demo bool,
) (core.FactorySnapshot, error) {
	var in core.FactoryInput
	in.Now = nowFn()

	var (
		wg        sync.WaitGroup
		v         lambe.View
		lmErr     error
		agents    core.AgentsReport
		tasks     core.TaskSnapshot
		hostSpend map[string]string
	)
	if lm != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, lmErr = lm.ReadFleet(ctx)
		}()
	}
	if readAgents != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			agents = readAgents(ctx)
		}()
	}
	if readTasks != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tasks = readTasks(ctx)
		}()
	}
	if readHostSpend != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hostSpend = readHostSpend(ctx)
		}()
	}
	wg.Wait()

	var readErr error
	if lm != nil {
		if lmErr == nil {
			in.Queues = lambe.QueuesReportOf(v, demo)
			in.RunAge = make(map[string]string, len(v.Snapshot.Runs))
			in.RunActor = make(map[string]string, len(v.Snapshot.Runs))
			for _, r := range v.Snapshot.Runs {
				if r.LastEventAge != "" {
					in.RunAge[r.Issue] = r.LastEventAge
				}
				if r.Actor != "" {
					in.RunActor[r.Issue] = r.Actor
				}
			}
			in.AttentionSince = make(map[string]string, len(v.Snapshot.NeedsHuman))
			for _, nh := range v.Snapshot.NeedsHuman {
				if nh.Since != "" {
					in.AttentionSince[nh.Issue] = nh.Since
				}
			}
			in.QueueBlockers = make(map[string][]string, len(v.Queue.Rows))
			for _, qr := range v.Queue.Rows {
				if len(qr.Blockers) > 0 {
					bs := make([]string, 0, len(qr.Blockers))
					for _, b := range qr.Blockers {
						bs = append(bs, b.ID)
					}
					in.QueueBlockers[qr.ID] = bs
				}
			}
		} else {
			readErr = lmErr
		}
	}
	in.Agents = agents
	in.Tasks = tasks
	in.HostSpend = hostSpend

	snap := core.BuildFactorySnapshot(in)
	if snap.HostCount > 0 || snap.NeedsYouCount > 0 || len(snap.Events) > 0 {
		readErr = nil
	}
	return snap, readErr
}

func (s *factorySection) SetTheme(t Theme)     { s.th = t }
func (s *factorySection) setSession(id uint64) { s.session = id }
func (s *factorySection) setGen(gen int)       { s.gen, s.seq = gen, gen }
func (s *factorySection) Capturing() bool      { return s.typing || s.act != nil }
func (s *factorySection) typesText() bool      { return s.typing }

func (s *factorySection) Init() tea.Cmd { return nil }

func (s *factorySection) activate() tea.Cmd {
	s.visible = true
	if s.demo {
		if !s.loaded {
			return s.fetch()
		}
		return nil
	}
	if !s.loaded {
		return tea.Batch(s.fetch(), s.tick())
	}
	return s.tick()
}

func (s *factorySection) deactivate() { s.visible = false }

func (s *factorySection) tick() tea.Cmd {
	gen, session := s.gen, s.session
	return tea.Tick(factoryPollEvery, func(time.Time) tea.Msg {
		return factoryTickMsg{gen: gen, session: session}
	})
}

func (s *factorySection) fetch() tea.Cmd {
	s.busy = true
	s.seq++
	session, seq, read, actor := s.session, s.seq, s.read, s.actor
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		snap, err := read(ctx)
		canAct := actor != nil && actor.ActionsSupported(ctx) == nil
		return factoryMsg{snap: snap, err: err, session: session, seq: seq, canAct: canAct}
	}
}

func (s *factorySection) refresh() tea.Cmd { return s.fetch() }

func (s *factorySection) Bindings() []key.Binding {
	if s.act != nil {
		return s.actionBindings()
	}
	rows := s.laneRows()
	attn := s.filteredAttention()
	events := s.filteredEvents()

	var count int
	switch s.pane {
	case factoryPaneAttention:
		count = len(attn)
	case factoryPaneEvents:
		count = len(events)
	default:
		count = len(rows)
	}
	enter, back := s.bindings(s.width(), count)
	if s.pane != factoryPaneLanes && count > 0 {
		enter = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "focus lane"))
	} else if s.pane == factoryPaneLanes && s.cursor >= 0 && s.cursor < len(rows) && rows[s.cursor].isHeader {
		enter = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "expand lane"))
	} else if s.pane == factoryPaneLanes && count > 0 && !s.drilled {
		enter.SetEnabled(true) // the run's own page, at every width
	}
	back.SetEnabled(s.drilled || s.pane != factoryPaneLanes || s.filter != "" || s.hostFilter != "" || s.attentionOnly)

	out := append(moveBindings(), enter, back, keyFilter, keyFactoryAttention, keyFactoryJumpAttn)
	if len(s.availableHosts()) > 1 || s.hostFilter != "" {
		out = append(out, keyFactoryHost)
	}
	if len(s.paneOrder()) > 1 {
		out = append(out, keyFactoryPane)
	}
	if s.pane == factoryPaneLanes && len(rows) > 0 {
		out = append(out, keyFactoryCollapse)
	}
	if s.buildJumpMsg() != nil {
		out = append(out, keyFactoryGoTo)
	}
	if s.activeCopyID() != "" {
		out = append(out, keyFactoryCopy)
	}
	if s.canAct {
		if _, _, why := s.actionTarget(); why == "" {
			out = append(out, keyFactoryStop, keyFactoryRetry, keyFactoryAdd)
		}
	}
	out = append(out, keyReload)
	if s.rexArgv != nil && (len(rows) > 0 || s.activeHost() != "") {
		out = append(out, keyOpen)
	}
	return out
}

func isAttentionLaneItem(it core.FactoryLaneItem) bool {
	if it.Stalled || it.Tone == core.ToneFail || it.Tone == core.ToneWarn {
		return true
	}
	st := strings.ToLower(strings.TrimSpace(it.State))
	return st == "blocked" || st == "failed" || st == "waiting" || st == "error" || st == "deferred"
}

func laneHasAttention(l core.FactoryHostLane) bool {
	if l.Offline || l.StalledCount > 0 || l.BlockedCount > 0 {
		return true
	}
	for _, it := range l.Items {
		if isAttentionLaneItem(it) {
			return true
		}
	}
	return false
}

func (s *factorySection) currentCacheKey() factoryCacheKey {
	var lanesPtr *core.FactoryHostLane
	if len(s.snap.Lanes) > 0 {
		lanesPtr = &s.snap.Lanes[0]
	}
	var attnPtr *core.FactoryAttentionItem
	if len(s.snap.Attention) > 0 {
		attnPtr = &s.snap.Attention[0]
	}
	var eventsPtr *core.FactoryEvent
	if len(s.snap.Events) > 0 {
		eventsPtr = &s.snap.Events[0]
	}
	return factoryCacheKey{
		collectedAt:    s.snap.CollectedAt,
		lanesLen:       len(s.snap.Lanes),
		lanesPtr:       lanesPtr,
		attnLen:        len(s.snap.Attention),
		attnPtr:        attnPtr,
		eventsLen:      len(s.snap.Events),
		eventsPtr:      eventsPtr,
		hostFilter:     s.hostFilter,
		filter:         s.filter,
		attentionOnly:  s.attentionOnly,
		collapseGen:    s.collapseGen,
		collapsedCount: len(s.collapsedHosts),
	}
}

func (s *factorySection) derived() *factoryDerived {
	k := s.currentCacheKey()
	if s.cacheValid && s.cacheKey == k {
		return &s.cache
	}
	d := factoryDerived{
		hosts: s.computeAvailableHosts(),
	}
	needle := strings.ToLower(s.filter)
	hasSpace := strings.IndexByte(needle, ' ') >= 0

	// Filter lanes, flatten items/rows, and measure max ID width in a single pass.
	if len(s.snap.Lanes) > 0 {
		d.lanes = make([]core.FactoryHostLane, 0, len(s.snap.Lanes))
		for _, l := range s.snap.Lanes {
			if s.hostFilter != "" && !strings.EqualFold(l.Host, s.hostFilter) {
				continue
			}
			if s.attentionOnly && !laneHasAttention(l) {
				continue
			}
			if needle == "" && !s.attentionOnly {
				d.lanes = append(d.lanes, l)
				continue
			}
			hostMatches := needle != "" && containsFoldFactory(l.Host, needle)
			if hostMatches && !s.attentionOnly {
				d.lanes = append(d.lanes, l)
				continue
			}
			var kept []core.FactoryLaneItem
			for _, it := range l.Items {
				if s.attentionOnly && !isAttentionLaneItem(it) {
					continue
				}
				if needle != "" && !hostMatches && !matchesFactoryFields(needle, hasSpace, it.ID, it.Title, it.Host, it.Step, it.State, it.Workflow, it.Actor) {
					continue
				}
				kept = append(kept, it)
			}
			if len(kept) > 0 || (l.Offline && (needle == "" || hostMatches)) {
				cp := l
				cp.Items = kept
				d.lanes = append(d.lanes, cp)
			}
		}
	}

	totalItems := 0
	totalRows := 0
	for _, l := range d.lanes {
		totalItems += len(l.Items)
		if s.collapsedHosts[l.Host] {
			totalRows++
		} else {
			totalRows += len(l.Items)
		}
	}
	if totalItems > 0 {
		d.items = make([]core.FactoryLaneItem, 0, totalItems)
	}
	if totalRows > 0 {
		d.rows = make([]factoryLaneRow, 0, totalRows)
	}
	for _, l := range d.lanes {
		d.items = append(d.items, l.Items...)
		for _, it := range l.Items {
			d.maxIDW = max(d.maxIDW, factoryIDWidth(it.ID))
		}
		if s.collapsedHosts[l.Host] {
			d.rows = append(d.rows, factoryLaneRow{
				key:      "host:" + l.Host,
				isHeader: true,
				lane:     l,
			})
			continue
		}
		for _, it := range l.Items {
			d.rows = append(d.rows, factoryLaneRow{
				key:  it.Key,
				lane: l,
				item: it,
			})
		}
	}

	// Filter attention rail.
	if s.hostFilter == "" && needle == "" {
		d.attn = s.snap.Attention
	} else if len(s.snap.Attention) > 0 {
		d.attn = make([]core.FactoryAttentionItem, 0, len(s.snap.Attention))
		for _, a := range s.snap.Attention {
			if s.hostFilter != "" && !strings.EqualFold(a.Host, s.hostFilter) && !strings.EqualFold(a.ID, s.hostFilter) {
				continue
			}
			if needle != "" && !matchesFactoryFields(needle, hasSpace, a.Kind, a.ID, a.Host, a.Reason, a.Detail) {
				continue
			}
			d.attn = append(d.attn, a)
		}
	}

	// Filter event stream.
	if s.hostFilter == "" && needle == "" {
		d.events = s.snap.Events
	} else if len(s.snap.Events) > 0 {
		d.events = make([]core.FactoryEvent, 0, len(s.snap.Events))
		for _, ev := range s.snap.Events {
			if s.hostFilter != "" && !strings.EqualFold(ev.Host, s.hostFilter) {
				continue
			}
			if needle != "" && !matchesFactoryFields(needle, hasSpace, ev.ID, ev.Title, ev.FromStage, ev.ToStage, ev.Host, ev.Detail) {
				continue
			}
			d.events = append(d.events, ev)
		}
	}

	s.cacheValid, s.cacheKey, s.cache = true, k, d
	return &s.cache
}

func factoryIDWidth(id string) int {
	for i := 0; i < len(id); i++ {
		if id[i] < ' ' || id[i] > '~' {
			return lipgloss.Width(san(id))
		}
	}
	return len(id)
}

func containsFoldFactory(hay, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(hay) < n {
		return false
	}
	for i := 0; i < n; i++ {
		if lowerNeedle[i] >= 0x80 {
			return strings.Contains(strings.ToLower(hay), lowerNeedle)
		}
	}
	for i := 0; i < len(hay); i++ {
		if hay[i] >= 0x80 {
			return strings.Contains(strings.ToLower(hay), lowerNeedle)
		}
	}
	first := lowerNeedle[0]
	limit := len(hay) - n
	for i := 0; i <= limit; i++ {
		c := hay[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			hc := hay[i+j]
			if hc >= 'A' && hc <= 'Z' {
				hc += 'a' - 'A'
			}
			if hc != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func matchesFactoryFields(lowerNeedle string, hasSpace bool, fields ...string) bool {
	if !hasSpace {
		for _, f := range fields {
			if containsFoldFactory(f, lowerNeedle) {
				return true
			}
		}
		return false
	}
	var b strings.Builder
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(f)
	}
	return containsFoldFactory(b.String(), lowerNeedle)
}

// computeAvailableHosts returns unique non-empty host names in snapshot order.
func (s *factorySection) computeAvailableHosts() []string {
	seen := make(map[string]bool, len(s.snap.Lanes))
	out := make([]string, 0, len(s.snap.Lanes))
	for _, l := range s.snap.Lanes {
		h := strings.TrimSpace(l.Host)
		if h == "" {
			continue
		}
		lk := strings.ToLower(h)
		if seen[lk] {
			continue
		}
		seen[lk] = true
		out = append(out, h)
	}
	return out
}

// availableHosts returns unique non-empty host names in snapshot order.
func (s *factorySection) availableHosts() []string { return s.derived().hosts }

func (s *factorySection) cycleHost(delta int) {
	hosts := s.availableHosts()
	if len(hosts) == 0 {
		s.hostFilter = ""
		return
	}
	// Index 0 represents "All hosts"; indices 1..len(hosts) represent specific hosts.
	cur := 0
	if s.hostFilter != "" {
		for i, h := range hosts {
			if strings.EqualFold(h, s.hostFilter) {
				cur = i + 1
				break
			}
		}
	}
	n := len(hosts) + 1
	next := ((cur+delta)%n + n) % n
	if next == 0 {
		s.hostFilter = ""
	} else {
		s.hostFilter = hosts[next-1]
	}
	s.reanchorAll()
}

func (s *factorySection) paneOrder() []factoryPane {
	order := []factoryPane{factoryPaneLanes}
	if len(s.filteredAttention()) > 0 {
		order = append(order, factoryPaneAttention)
	}
	if len(s.filteredEvents()) > 0 {
		order = append(order, factoryPaneEvents)
	}
	return order
}

func (s *factorySection) ensurePane() {
	switch s.pane {
	case factoryPaneAttention:
		if len(s.filteredAttention()) == 0 {
			s.pane = factoryPaneLanes
		}
	case factoryPaneEvents:
		if len(s.filteredEvents()) == 0 {
			s.pane = factoryPaneLanes
		}
	}
}

func (s *factorySection) cyclePane(delta int) {
	order := s.paneOrder()
	if len(order) <= 1 {
		s.pane = factoryPaneLanes
		return
	}
	cur := 0
	for i, p := range order {
		if p == s.pane {
			cur = i
			break
		}
	}
	next := order[((cur+delta)%len(order)+len(order))%len(order)]
	s.pane = next
	if isStacked(s.width()) {
		s.drilled = next == factoryPaneEvents
	}
}

// filteredLanes returns host lanes matching the active host pill, `/` filter, and `!` attention toggle.
func (s *factorySection) filteredLanes() []core.FactoryHostLane { return s.derived().lanes }

func (s *factorySection) visibleItems() []core.FactoryLaneItem { return s.derived().items }

func (s *factorySection) laneRows() []factoryLaneRow { return s.derived().rows }

func (s *factorySection) filteredAttention() []core.FactoryAttentionItem { return s.derived().attn }

func (s *factorySection) filteredEvents() []core.FactoryEvent { return s.derived().events }

func (s *factorySection) idAt(i int) string {
	rows := s.derived().rows
	if i < 0 || i >= len(rows) {
		return ""
	}
	return rows[i].key
}

func (s *factorySection) attnIDAt(i int) string {
	attn := s.derived().attn
	if i < 0 || i >= len(attn) {
		return ""
	}
	return attn[i].Kind + "\x00" + attn[i].ID
}

func (s *factorySection) eventIDAt(i int) string {
	evs := s.derived().events
	if i < 0 || i >= len(evs) {
		return ""
	}
	ev := evs[i]
	return ev.ID + "\x00" + ev.FromStage + "\x00" + ev.ToStage + "\x00" + ev.Host + "\x00" + ev.At
}

func (s *factorySection) reanchorAll() {
	d := s.derived()
	s.reanchorFunc(len(d.rows), s.idAt, false)
	s.attnNav.reanchorFunc(len(d.attn), s.attnIDAt, false)
	s.eventNav.reanchorFunc(len(d.events), s.eventIDAt, false)
	s.ensurePane()
	switch s.pane {
	case factoryPaneEvents:
		s.settle(len(d.events))
	case factoryPaneAttention:
		s.settle(len(d.attn))
	default:
		s.settle(len(d.rows))
	}
}

func (s *factorySection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case factoryMsg:
		if msg.session != 0 && msg.session != s.session {
			return s, nil
		}
		if msg.seq != 0 && msg.seq != s.seq {
			return s, nil
		}
		s.busy = false
		s.snap, s.err, s.loaded, s.canAct = msg.snap, msg.err, true, msg.canAct
		s.reanchorAll()
		return s, nil
	case factoryPlanMsg:
		s.planned(msg)
		return s, nil
	case factoryAppliedMsg:
		return s, s.applied(msg)
	case factoryCopyDoneMsg:
		s.notice = san(msg.notice)
		return s, nil
	case factoryTickMsg:
		if !s.visible || msg.gen != s.gen || (msg.session != 0 && msg.session != s.session) {
			return s, nil
		}
		if s.busy {
			return s, s.tick()
		}
		return s, tea.Batch(s.fetch(), s.tick())
	case tea.WindowSizeMsg:
		s.resize(msg)
	case tea.KeyMsg:
		s.notice = ""
		if s.act != nil {
			return s, s.actionKey(msg)
		}
		if s.typing {
			s.typeKey(msg)
			return s, nil
		}
		switch {
		case key.Matches(msg, keyUp):
			d := s.derived()
			switch s.pane {
			case factoryPaneAttention:
				s.attnNav.step(-1, len(d.attn), s.attnIDAt)
			case factoryPaneEvents:
				s.eventNav.step(-1, len(d.events), s.eventIDAt)
			default:
				s.step(-1, len(d.rows), s.idAt)
			}
		case key.Matches(msg, keyDown):
			d := s.derived()
			switch s.pane {
			case factoryPaneAttention:
				s.attnNav.step(1, len(d.attn), s.attnIDAt)
			case factoryPaneEvents:
				s.eventNav.step(1, len(d.events), s.eventIDAt)
			default:
				s.step(1, len(d.rows), s.idAt)
			}
		case key.Matches(msg, keyPage):
			d := s.derived()
			step := pageStep(msg, s.h/2)
			switch s.pane {
			case factoryPaneAttention:
				s.attnNav.step(step, len(d.attn), s.attnIDAt)
			case factoryPaneEvents:
				s.eventNav.step(step, len(d.events), s.eventIDAt)
			default:
				s.step(step, len(d.rows), s.idAt)
			}
		case key.Matches(msg, keyEnter):
			s.handleEnter()
		case key.Matches(msg, keyBack):
			if s.back() {
				if s.pane == factoryPaneEvents && isStacked(s.width()) {
					s.pane = factoryPaneLanes
				}
			} else if s.pane != factoryPaneLanes {
				s.pane = factoryPaneLanes
			} else if s.filter != "" {
				s.filter = ""
				s.reanchorAll()
			} else if s.hostFilter != "" {
				s.hostFilter = ""
				s.reanchorAll()
			} else if s.attentionOnly {
				s.attentionOnly = false
				s.reanchorAll()
			}
		case key.Matches(msg, keyFilter):
			s.typing, s.drilled = true, false
		case key.Matches(msg, keyFactoryHost):
			if msg.String() == "H" {
				s.cycleHost(-1)
			} else {
				s.cycleHost(1)
			}
		case key.Matches(msg, keyFactoryPane):
			if msg.String() == "[" {
				s.cyclePane(-1)
			} else {
				s.cyclePane(1)
			}
		case key.Matches(msg, keyFactoryCollapse):
			s.toggleSelectedLaneCollapse()
		case key.Matches(msg, keyFactoryAttention):
			s.attentionOnly = !s.attentionOnly
			s.reanchorAll()
		case key.Matches(msg, keyFactoryJumpAttn):
			s.pane = factoryPaneLanes
			s.jumpNextAttention(s.laneRows())
		case key.Matches(msg, keyFactoryGoTo):
			if jm := s.buildJumpMsg(); jm != nil {
				cp := *jm
				return s, func() tea.Msg { return cp }
			}
			s.notice = "no target item to open"
		case key.Matches(msg, keyFactoryCopy):
			return s, s.copySelectedID()
		case key.Matches(msg, keyReload):
			return s, s.fetch()
		case key.Matches(msg, keyFactoryStop):
			return s, s.startAction(core.ActionStop)
		case key.Matches(msg, keyFactoryRetry):
			return s, s.startAction(core.ActionRetry)
		case key.Matches(msg, keyFactoryAdd):
			return s, s.startAction(core.ActionAdd)
		case key.Matches(msg, keyOpen):
			return s, s.openSelectedHost()
		}
	}
	return s, nil
}

func (s *factorySection) handleEnter() {
	switch s.pane {
	case factoryPaneAttention:
		attn := s.filteredAttention()
		if s.attnNav.cursor < 0 || s.attnNav.cursor >= len(attn) {
			return
		}
		a := attn[s.attnNav.cursor]
		if !s.focusLaneByID(a.ID) {
			if isStacked(s.width()) {
				s.drilled = true
			} else {
				s.notice = fmt.Sprintf("%s has no active lane row; press g to open", san(a.ID))
			}
		}
	case factoryPaneEvents:
		evs := s.filteredEvents()
		if s.eventNav.cursor < 0 || s.eventNav.cursor >= len(evs) {
			return
		}
		ev := evs[s.eventNav.cursor]
		if !s.focusLaneByID(ev.ID) {
			s.notice = fmt.Sprintf("%s is not in active lanes; press g to open", san(ev.ID))
		}
	default:
		rows := s.laneRows()
		if s.cursor >= 0 && s.cursor < len(rows) && rows[s.cursor].isHeader {
			s.toggleSelectedLaneCollapse()
			return
		}
		s.drilled = len(rows) > 0
	}
}

func (s *factorySection) focusLaneByID(id string) bool {
	if id == "" {
		return false
	}
	// First check if the item exists anywhere in the snapshot's lanes.
	var foundHost, foundKey string
	for _, l := range s.snap.Lanes {
		for _, it := range l.Items {
			if strings.EqualFold(it.ID, id) {
				foundHost = l.Host
				foundKey = it.Key
				break
			}
		}
		if foundKey != "" {
			break
		}
	}
	if foundKey == "" {
		return false
	}
	// Expand collapsed lane and relax filters only if needed to reveal the item.
	if s.collapsedHosts[foundHost] {
		delete(s.collapsedHosts, foundHost)
		s.collapseGen++
	}
	if s.hostFilter != "" && !strings.EqualFold(s.hostFilter, foundHost) {
		s.hostFilter = ""
	}
	rows := s.laneRows()
	idx := -1
	for i, r := range rows {
		if !r.isHeader && r.item.Key == foundKey {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.filter = ""
		s.attentionOnly = false
		rows = s.laneRows()
		for i, r := range rows {
			if !r.isHeader && r.item.Key == foundKey {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		return false
	}
	s.pane = factoryPaneLanes
	s.drilled = false
	s.cursor = idx
	s.selected = foundKey
	s.notice = "focused " + san(id) + " in Live Lanes"
	return true
}

func (s *factorySection) toggleSelectedLaneCollapse() {
	if s.pane != factoryPaneLanes {
		return
	}
	rows := s.laneRows()
	if s.cursor < 0 || s.cursor >= len(rows) {
		return
	}
	row := rows[s.cursor]
	host := row.lane.Host
	if host == "" {
		return
	}
	if s.collapsedHosts == nil {
		s.collapsedHosts = make(map[string]bool)
	}
	if s.collapsedHosts[host] {
		delete(s.collapsedHosts, host)
		s.collapseGen++
		if len(row.lane.Items) > 0 {
			s.selected = row.lane.Items[0].Key
		}
		s.notice = "expanded " + san(host)
	} else {
		s.collapsedHosts[host] = true
		s.collapseGen++
		s.selected = "host:" + host
		s.notice = "collapsed " + san(host)
	}
	s.reanchorFunc(len(s.derived().rows), s.idAt, false)
}

func (s *factorySection) activeHost() string {
	switch s.pane {
	case factoryPaneAttention:
		attn := s.filteredAttention()
		if s.attnNav.cursor >= 0 && s.attnNav.cursor < len(attn) {
			if attn[s.attnNav.cursor].Host != "" {
				return attn[s.attnNav.cursor].Host
			}
			if attn[s.attnNav.cursor].Kind == "unreachable" {
				return attn[s.attnNav.cursor].ID
			}
		}
	case factoryPaneEvents:
		evs := s.filteredEvents()
		if s.eventNav.cursor >= 0 && s.eventNav.cursor < len(evs) {
			return evs[s.eventNav.cursor].Host
		}
	default:
		rows := s.laneRows()
		if s.cursor >= 0 && s.cursor < len(rows) {
			if rows[s.cursor].isHeader {
				return rows[s.cursor].lane.Host
			}
			return rows[s.cursor].item.Host
		}
	}
	return ""
}

func (s *factorySection) openSelectedHost() tea.Cmd {
	if s.rexArgv == nil {
		return nil
	}
	host := s.activeHost()
	if host == "" {
		return nil
	}
	if host == "local" {
		s.notice = "selected item is local; no remote host session to open"
		return nil
	}
	if !core.ValidHandoffHost(host) {
		s.notice = "host name is not safe to pass to rex"
		return nil
	}
	if s.demo {
		s.notice = "Demo data: " + strings.Join(s.rexArgv(host), " ")
		return nil
	}
	if s.handoff != nil {
		return s.handoff(s.rexArgv(host))
	}
	return nil
}

func (s *factorySection) activeCopyID() string {
	switch s.pane {
	case factoryPaneAttention:
		attn := s.filteredAttention()
		if s.attnNav.cursor >= 0 && s.attnNav.cursor < len(attn) {
			return attn[s.attnNav.cursor].ID
		}
	case factoryPaneEvents:
		evs := s.filteredEvents()
		if s.eventNav.cursor >= 0 && s.eventNav.cursor < len(evs) {
			return evs[s.eventNav.cursor].ID
		}
	default:
		rows := s.laneRows()
		if s.cursor >= 0 && s.cursor < len(rows) {
			if rows[s.cursor].isHeader {
				return rows[s.cursor].lane.Host
			}
			return rows[s.cursor].item.ID
		}
	}
	return ""
}

func (s *factorySection) copySelectedID() tea.Cmd {
	id := s.activeCopyID()
	if id == "" {
		s.notice = "nothing selected to copy"
		return nil
	}
	copyFn := s.copyFn
	if copyFn == nil {
		copyFn = osc52Copy
	}
	label := san(id)
	return func() tea.Msg {
		if err := copyFn(id); err != nil {
			return factoryCopyDoneMsg{notice: "copy failed: " + err.Error()}
		}
		return factoryCopyDoneMsg{notice: "Copied " + label}
	}
}

func (s *factorySection) buildJumpMsg() *factoryJumpMsg {
	switch s.pane {
	case factoryPaneAttention:
		attn := s.filteredAttention()
		if s.attnNav.cursor < 0 || s.attnNav.cursor >= len(attn) {
			return nil
		}
		a := attn[s.attnNav.cursor]
		if a.ID == "" {
			return nil
		}
		if a.Kind == "quota" {
			return &factoryJumpMsg{
				label: a.ID,
				targets: []core.SearchResult{
					{Domain: core.DomainAgents, Kind: core.KindAgent, ID: a.ID, Target: a.ID},
				},
			}
		}
		return &factoryJumpMsg{
			label: a.ID,
			targets: []core.SearchResult{
				{Domain: core.DomainTasks, Kind: core.KindTask, ID: a.ID, Target: a.ID},
				{Domain: core.DomainQueues, Kind: core.KindAttention, ID: a.ID, Target: a.ID},
			},
		}
	case factoryPaneEvents:
		evs := s.filteredEvents()
		if s.eventNav.cursor < 0 || s.eventNav.cursor >= len(evs) {
			return nil
		}
		ev := evs[s.eventNav.cursor]
		if ev.ID == "" {
			return nil
		}
		qKind := core.KindRun
		if strings.EqualFold(ev.ToStage, "Merged/Done") || strings.EqualFold(ev.ToStage, "Canceled") || strings.EqualFold(ev.ToStage, "Done") {
			qKind = core.KindHistory
		} else if strings.EqualFold(ev.ToStage, "Queued") || strings.EqualFold(ev.ToStage, "Blocked") {
			qKind = core.KindQueued
		}
		return &factoryJumpMsg{
			label: ev.ID,
			targets: []core.SearchResult{
				{Domain: core.DomainTasks, Kind: core.KindTask, ID: ev.ID, Target: ev.ID},
				{Domain: core.DomainQueues, Kind: qKind, ID: ev.ID, Target: ev.ID},
			},
		}
	default:
		rows := s.laneRows()
		if s.cursor < 0 || s.cursor >= len(rows) {
			return nil
		}
		r := rows[s.cursor]
		if r.isHeader || r.item.ID == "" {
			return nil
		}
		it := r.item
		if it.Kind == "agent" {
			return &factoryJumpMsg{
				label: it.ID,
				targets: []core.SearchResult{
					{Domain: core.DomainAgents, Kind: core.KindAgent, ID: it.ID, Target: it.ID},
				},
			}
		}
		return &factoryJumpMsg{
			label: it.ID,
			targets: []core.SearchResult{
				{Domain: core.DomainTasks, Kind: core.KindTask, ID: it.ID, Target: it.ID},
				{Domain: core.DomainQueues, Kind: core.KindRun, ID: it.ID, Target: it.ID},
			},
		}
	}
}

func (s *factorySection) jumpNextAttention(rows []factoryLaneRow) {
	if len(rows) == 0 {
		s.notice = "no lane items"
		return
	}
	for off := 1; off <= len(rows); off++ {
		idx := (s.cursor + off) % len(rows)
		r := rows[idx]
		if (r.isHeader && laneHasAttention(r.lane)) || (!r.isHeader && isAttentionLaneItem(r.item)) {
			s.cursor = idx
			s.selected = r.key
			return
		}
	}
	s.notice = "no attention items in lanes"
}

func (s *factorySection) typeKey(msg tea.KeyMsg) {
	switch msg.Type {
	case tea.KeyEnter:
		s.typing = false
	case tea.KeyEsc:
		s.typing, s.filter = false, ""
	case tea.KeyBackspace:
		s.filter = dropLast(s.filter)
	case tea.KeyCtrlU:
		s.filter = ""
	case tea.KeyCtrlW:
		s.filter = dropLastFactoryWord(s.filter)
	case tea.KeyRunes, tea.KeySpace:
		s.filter = typedQuery(s.filter, msg)
	}
	s.reanchorAll()
}

func dropLastFactoryWord(s string) string {
	s = strings.TrimRight(s, " \t")
	if i := strings.LastIndexAny(s, " \t"); i >= 0 {
		return s[:i+1]
	}
	return ""
}

func (s *factorySection) describeSelected() (describeItem, string) {
	switch s.pane {
	case factoryPaneAttention:
		attn := s.filteredAttention()
		if s.attnNav.cursor < 0 || s.attnNav.cursor >= len(attn) {
			return describeItem{}, "no attention item selected"
		}
		a := attn[s.attnNav.cursor]
		title := a.ID
		if a.Host != "" {
			title += " @ " + a.Host
		}
		return describeItem{
			title:  title,
			lines:  func(w int) []string { return s.attentionDetailLines(a, w) },
			report: a,
		}, ""
	case factoryPaneEvents:
		evs := s.filteredEvents()
		if s.eventNav.cursor < 0 || s.eventNav.cursor >= len(evs) {
			return describeItem{}, "no event selected"
		}
		ev := evs[s.eventNav.cursor]
		title := ev.ID
		if ev.Host != "" {
			title += " @ " + ev.Host
		}
		return describeItem{
			title:  title,
			lines:  func(w int) []string { return s.eventDetailLines(ev, w) },
			report: ev,
		}, ""
	default:
		rows := s.laneRows()
		if s.cursor < 0 || s.cursor >= len(rows) {
			return describeItem{}, "no factory lane item selected"
		}
		row := rows[s.cursor]
		if row.isHeader {
			return describeItem{
				title:  "Host: " + san(row.lane.Host),
				lines:  func(w int) []string { return s.hostDetailLines(row.lane, w) },
				report: row.lane,
			}, ""
		}
		it := row.item
		title := it.ID
		if it.Host != "" {
			title += " @ " + it.Host
		}
		return describeItem{
			title:  title,
			lines:  func(w int) []string { return s.detailLines(it, w) },
			report: it,
		}, ""
	}
}

func (s *factorySection) View() string {
	w := s.width()
	if s.act != nil {
		s.act.whole = false // set again only by a draw that fits
	}
	if !s.loaded {
		return joinLines(panel(s.th, "Factory", []string{s.th.Text(KindMuted, "Loading factory lanes...")}, w, s.h, true))
	}

	var topLines []string
	if s.typing || s.filter != "" {
		prompt := "/" + s.filter
		if s.typing {
			prompt += "_"
		}
		topLines = append(topLines, s.th.Text(KindAccent, s.th.Trunc("filter: "+prompt, w)))
	}
	if s.attentionOnly {
		topLines = append(topLines, s.th.Text(KindWarn, s.th.Trunc("mode: attention only (! to show all)", w)))
	}
	if s.notice != "" {
		topLines = append(topLines, s.th.Text(KindWarn, s.th.Trunc(s.notice, w)))
	}
	if (len(s.availableHosts()) > 1 || s.hostFilter != "") && (s.h == 0 || s.h >= hRule) {
		topLines = append(topLines, s.renderHostFilterBar(w))
	}
	if s.h > 0 && len(topLines) >= s.h {
		return joinLines(topLines[:s.h])
	}

	if s.act != nil {
		room := 0 // unlimited
		if s.h > 0 {
			room = s.h - len(topLines) // at least one line: returned above otherwise
		}
		out := append(topLines, s.renderAction(w, room)...)
		if s.h > 0 && len(out) > s.h {
			out = out[:s.h]
		}
		return joinLines(out)
	}

	// 1. Needs You / Blocked rail pinned at the top.
	attn := s.filteredAttention()
	railLines := s.renderNeedsYouRail(attn, w)
	if s.h > 0 {
		// Keep room for the main lanes panel below the rail.
		maxRail := max(s.h/3, 1)
		if len(topLines)+len(railLines) > s.h-panelMinH && s.h > panelMinH+1 {
			maxRail = max(s.h-panelMinH-len(topLines), 1)
		}
		if len(railLines) > maxRail {
			railLines = railLines[:maxRail]
		}
	}
	out := append(topLines, railLines...)

	remH := 0
	if s.h > 0 {
		remH = max(s.h-len(out), 0)
		if remH == 0 {
			return joinLines(out[:s.h])
		}
	}

	g := duoLayout(w, remH)
	d := s.derived()
	lanes := d.lanes
	rows := d.rows
	items := s.visibleItems()
	events := d.events

	laneTitle := fmt.Sprintf("Live Lanes %d %s %d hosts", len(items), s.th.G("·"), len(lanes))
	if s.hostFilter != "" {
		laneTitle += " " + s.th.G("·") + " @" + san(s.hostFilter)
	}
	if s.demo {
		laneTitle += " " + s.th.G("·") + " demo data"
	}
	laneBody := s.renderLanesBody(lanes, d.maxIDW, g.listInner(), g.inner)

	rightTitle := fmt.Sprintf("Moving Cards %d", len(events))
	if s.pane == factoryPaneEvents {
		rightTitle += " " + s.th.G("·") + " focused"
	}
	rightBody := s.renderRightPane(rows, attn, events, max(g.detail-panelChromeW, 1), g.inner)

	var body []string
	if s.drilled && s.pane == factoryPaneLanes && s.cursor >= 0 && s.cursor < len(rows) && !rows[s.cursor].isHeader {
		// Drilled into a run: its whole detail across the screen, wrapped rather than cut.
		it := rows[s.cursor].item
		inner := max(w-panelChromeW, 1)
		detail := s.detailLines(it, inner)
		detail = append(detail, "", s.th.Header.Render("Card Stream"))
		for _, ev := range events {
			if ev.ID == it.ID {
				detail = append(detail, s.wrapRows([]string{san(ev.FromStage) + " " + s.th.G("→") + " " + san(ev.ToStage) + "  " + san(ev.Detail)}, inner)...)
			}
		}
		height := len(detail) + panelChromeH
		if remH > 0 {
			height = remH
		}
		body = panel(s.th, "Run "+san(it.ID), detail, w, height, true)
	} else {
		body = g.draw(s.th, laneTitle, laneBody, rightTitle, rightBody, s.drilled)
	}
	out = append(out, body...)
	if s.h > 0 && len(out) > s.h {
		out = out[:s.h]
	}
	return joinLines(out)
}

func (s *factorySection) renderHostFilterBar(w int) string {
	laneByHost := make(map[string]core.FactoryHostLane, len(s.snap.Lanes))
	for _, l := range s.snap.Lanes {
		laneByHost[strings.ToLower(l.Host)] = l
	}
	var pills []string
	allLabel := "[All]"
	if s.hostFilter == "" {
		pills = append(pills, s.th.Selected.Render(allLabel))
	} else {
		pills = append(pills, s.th.Text(KindMuted, allLabel))
	}
	for _, h := range s.availableHosts() {
		l := laneByHost[strings.ToLower(h)]
		tag := san(h)
		if l.Offline {
			tag += " (offline)"
		} else {
			tag += fmt.Sprintf(" (%d", len(l.Items))
			if l.StalledCount > 0 || l.BlockedCount > 0 {
				tag += "!"
			}
			tag += ")"
		}
		pill := "[" + tag + "]"
		if strings.EqualFold(s.hostFilter, h) {
			pills = append(pills, s.th.Selected.Render(pill))
		} else if l.Offline {
			pills = append(pills, s.th.Text(KindFail, pill))
		} else if laneHasAttention(l) {
			pills = append(pills, s.th.Text(KindWarn, pill))
		} else {
			pills = append(pills, s.th.Text(KindMuted, pill))
		}
	}
	return s.th.Trunc("hosts: "+strings.Join(pills, " "), w)
}

func (s *factorySection) renderNeedsYouRail(attn []core.FactoryAttentionItem, w int) []string {
	if len(attn) == 0 {
		line := s.th.Badge(KindOK, "clear") + " " + s.th.Text(KindMuted, "0 needs you / blocked")
		return []string{s.th.Trunc(line, w)}
	}
	focused := s.pane == factoryPaneAttention
	// Compact 1-line rail when body height is tight.
	if s.h > 0 && s.h < hRule {
		idx := 0
		if focused && s.attnNav.cursor >= 0 && s.attnNav.cursor < len(attn) {
			idx = s.attnNav.cursor
		}
		first := attn[idx]
		summary := fmt.Sprintf("%s %d %s %s: %s",
			s.th.Badge(KindFail, "needs you"),
			len(attn),
			s.th.G("·"),
			san(first.ID),
			san(first.Reason),
		)
		return []string{s.th.Trunc(summary, w)}
	}
	maxRows := min(len(attn), 4)
	if s.h > 0 && s.h < hSummary {
		maxRows = min(len(attn), 2)
	}
	inner := max(w-panelChromeW, 1)
	lo, hi, hidden := 0, len(attn), 0
	if len(attn) > maxRows {
		anchor := 0
		if focused {
			anchor = s.attnNav.cursor
		}
		lo, hi = windowSpan(len(attn), anchor, maxRows+1, 0)
		hidden = len(attn) - (hi - lo)
	}
	rows := make([]string, 0, (hi-lo)+1)
	for i := lo; i < hi; i++ {
		a := attn[i]
		prefix := ""
		if focused {
			if i == s.attnNav.cursor {
				prefix = s.th.G("▸") + " "
			} else {
				prefix = "  "
			}
		}
		badge := s.th.Badge(toneKind(a.Tone), a.Kind)
		host := ""
		if a.Host != "" {
			host = " @" + san(a.Host)
		}
		detail := san(a.Reason)
		if a.Detail != "" {
			detail += " " + s.th.G("·") + " " + san(a.Detail)
		}
		line := fmt.Sprintf("%s%s %s%s  %s", prefix, badge, san(a.ID), host, detail)
		if focused && i == s.attnNav.cursor {
			line = s.th.Selected.Render(s.th.fitTo(line, inner))
		} else {
			line = s.th.Trunc(line, inner)
		}
		rows = append(rows, line)
	}
	if hidden > 0 {
		rows = append(rows, s.th.moreMarker(hidden))
	}
	title := fmt.Sprintf("Needs You / Blocked (%d)", len(attn))
	if focused {
		title += " " + s.th.G("·") + " focused"
	}
	return panel(s.th, title, rows, w, len(rows)+panelChromeH, focused)
}

func (s *factorySection) renderLanesBody(lanes []core.FactoryHostLane, maxIDW, innerW, innerH int) []string {
	if len(lanes) == 0 {
		msg := "no active host lanes"
		if s.hostFilter != "" {
			msg = fmt.Sprintf("no lanes on host %q", san(s.hostFilter))
		} else if s.filter != "" {
			msg = fmt.Sprintf("no lanes matching %q", s.filter)
		} else if s.err != nil {
			msg = "sources unavailable: " + san(s.err.Error())
		}
		return []string{s.th.Text(KindMuted, s.th.Trunc(msg, innerW))}
	}
	focused := s.pane == factoryPaneLanes
	idW := min(maxIDW, max(innerW/3, 8))

	// First pass: pure arithmetic to find totalLines and cursorLine without formatting any row.
	totalLines := 0
	cursorLine := 0
	rowIdx := 0
	for _, lane := range lanes {
		if s.collapsedHosts[lane.Host] {
			if rowIdx == s.cursor {
				cursorLine = totalLines
			}
			totalLines++
			rowIdx++
			continue
		}
		n := len(lane.Items)
		if s.cursor >= rowIdx && s.cursor < rowIdx+n {
			cursorLine = totalLines + 1 + (s.cursor - rowIdx)
		}
		totalLines += 1 + n
		rowIdx += n
	}

	lo, hi, hidden := 0, totalLines, 0
	if innerH > 0 && totalLines > innerH {
		lo, hi = windowSpan(totalLines, cursorLine, innerH, 0)
		hidden = totalLines - (hi - lo)
	}

	// Second pass: format and style ONLY lines in the visible window [lo, hi).
	out := make([]string, 0, (hi-lo)+1)
	lineIdx := 0
	rowIdx = 0
	for _, lane := range lanes {
		if lineIdx >= hi {
			break
		}
		collapsed := s.collapsedHosts[lane.Host]
		laneLines := 1 + len(lane.Items)
		laneRows := len(lane.Items)
		if collapsed {
			laneLines = 1
			laneRows = 1
		}
		if lineIdx+laneLines <= lo {
			lineIdx += laneLines
			rowIdx += laneRows
			continue
		}
		if collapsed || lineIdx >= lo {
			hdr := fmt.Sprintf("%s (%d active", san(lane.Host), lane.ActiveCount)
			if lane.StalledCount > 0 {
				hdr += fmt.Sprintf(", %d stalled", lane.StalledCount)
			}
			if lane.BlockedCount > 0 {
				hdr += fmt.Sprintf(", %d blocked", lane.BlockedCount)
			}
			if lane.Offline {
				hdr += ", offline"
			}
			hdr += ")"
			if lane.QuotaSummary != "" {
				hdr += "  " + s.th.G("·") + "  " + san(lane.QuotaSummary)
			}
			if lane.SpendSummary != "" {
				hdr += "  " + s.th.G("·") + "  " + san(lane.SpendSummary)
			}
			if collapsed {
				prefix := "  "
				if rowIdx == s.cursor {
					if focused {
						prefix = s.th.G("▸") + " "
					} else {
						prefix = s.th.G("·") + " "
					}
				}
				line := fmt.Sprintf("%s[+%d] %s", prefix, len(lane.Items), hdr)
				if focused && rowIdx == s.cursor {
					out = append(out, s.th.Selected.Render(s.th.fitTo(line, innerW)))
				} else if lane.Offline {
					out = append(out, s.th.Text(KindFail, s.th.Trunc(line, innerW)))
				} else {
					out = append(out, s.th.Header.Render(s.th.Trunc(line, innerW)))
				}
				lineIdx++
				rowIdx++
				continue
			}
			if lane.Offline {
				out = append(out, s.th.Text(KindFail, s.th.Trunc(hdr, innerW)))
			} else {
				out = append(out, s.th.Header.Render(s.th.Trunc(hdr, innerW)))
			}
		}
		lineIdx++ // past lane header
		itemStart := 0
		if lo > lineIdx {
			itemStart = lo - lineIdx
		}
		itemEnd := len(lane.Items)
		if lineIdx+itemEnd > hi {
			itemEnd = hi - lineIdx
		}
		for idx := itemStart; idx < itemEnd; idx++ {
			it := lane.Items[idx]
			rIdx := rowIdx + idx
			prefix := "  "
			if rIdx == s.cursor {
				if focused {
					prefix = s.th.G("▸") + " "
				} else {
					prefix = s.th.G("·") + " "
				}
			}
			badge := s.th.Badge(toneKind(it.Tone), it.State)
			if it.Stalled {
				badge = s.th.Badge(KindFail, "stalled")
			}
			id := s.th.Trunc(san(it.ID), idW)
			var b strings.Builder
			b.WriteString(prefix)
			b.WriteString(id)
			if pad := idW - lipgloss.Width(id); pad > 0 {
				b.WriteString(strings.Repeat(" ", pad))
			}
			b.WriteString("  ")
			b.WriteString(badge)
			if it.Step != "" {
				b.WriteString("  ")
				b.WriteString(san(it.Step))
			}
			if it.Duration != "" {
				b.WriteString("  ")
				b.WriteString(s.th.Text(KindMuted, san(it.Duration)))
			}
			if it.ReadOnly != "" {
				b.WriteString("  ")
				b.WriteString(s.th.Text(KindMuted, "read-only"))
			}
			if it.Title != "" {
				b.WriteString("  ")
				b.WriteString(s.th.Text(KindMuted, san(it.Title)))
			}
			row := b.String()
			if focused && rIdx == s.cursor {
				row = s.th.Selected.Render(s.th.fitTo(row, innerW))
			} else {
				row = s.th.Trunc(row, innerW)
			}
			out = append(out, row)
		}
		lineIdx += len(lane.Items)
		rowIdx += len(lane.Items)
	}
	if hidden > 0 {
		out = append(out, s.th.moreMarker(hidden))
	}
	return out
}

func (s *factorySection) renderRightPane(rows []factoryLaneRow, attn []core.FactoryAttentionItem, events []core.FactoryEvent, innerW, innerH int) []string {
	var lines []string
	switch s.pane {
	case factoryPaneAttention:
		if s.attnNav.cursor >= 0 && s.attnNav.cursor < len(attn) {
			a := attn[s.attnNav.cursor]
			lines = append(lines, s.th.Header.Render(s.th.Trunc("Needs You: "+san(a.ID), innerW)))
			lines = append(lines, s.attentionDetailLines(a, innerW)...)
			lines = append(lines, "")
		}
	case factoryPaneEvents:
		if s.eventNav.cursor >= 0 && s.eventNav.cursor < len(events) {
			ev := events[s.eventNav.cursor]
			lines = append(lines, s.th.Header.Render(s.th.Trunc("Selected Card: "+san(ev.ID), innerW)))
			lines = append(lines, s.eventDetailLines(ev, innerW)...)
			lines = append(lines, "")
		}
	default:
		if s.cursor >= 0 && s.cursor < len(rows) {
			r := rows[s.cursor]
			if r.isHeader {
				lines = append(lines, s.th.Header.Render(s.th.Trunc("Host: "+san(r.lane.Host), innerW)))
				lines = append(lines, s.hostDetailLines(r.lane, innerW)...)
				lines = append(lines, "")
			} else {
				lines = append(lines, s.th.Header.Render(s.th.Trunc("Selected: "+san(r.item.ID), innerW)))
				lines = append(lines, s.detailLines(r.item, innerW)...)
				lines = append(lines, "")
			}
		}
	}

	lines = append(lines, s.th.Header.Render(s.th.Trunc("Card Stream", innerW)))
	if len(events) == 0 {
		lines = append(lines, s.th.Text(KindMuted, s.th.Trunc("no recent card transitions", innerW)))
		if innerH > 0 && len(lines) > innerH {
			vis, _, hidden := windowMore(lines, 0, innerH, 0)
			if hidden > 0 {
				vis = append(vis, s.th.moreMarker(hidden))
			}
			return vis
		}
		return lines
	}

	headCount := len(lines)
	totalLines := headCount + len(events)
	eventFocused := s.pane == factoryPaneEvents
	anchor := 0
	if eventFocused && s.eventNav.cursor >= 0 && s.eventNav.cursor < len(events) {
		anchor = headCount + s.eventNav.cursor
	}
	lo, hi, hidden := 0, totalLines, 0
	if innerH > 0 && totalLines > innerH {
		lo, hi = windowSpan(totalLines, anchor, innerH, 0)
		hidden = totalLines - (hi - lo)
	}

	out := make([]string, 0, (hi-lo)+1)
	if lo < headCount {
		out = append(out, lines[lo:min(hi, headCount)]...)
	}
	evStart := max(lo-headCount, 0)
	evEnd := max(hi-headCount, 0)
	if evEnd > len(events) {
		evEnd = len(events)
	}
	arrow := s.th.G("→")
	for i := evStart; i < evEnd; i++ {
		ev := events[i]
		prefix := ""
		if eventFocused {
			if i == s.eventNav.cursor {
				prefix = s.th.G("▸") + " "
			} else {
				prefix = "  "
			}
		}
		stage := fmt.Sprintf("%s %s %s", san(ev.FromStage), arrow, san(ev.ToStage))
		row := fmt.Sprintf("%s%s  %s", prefix, san(ev.ID), s.th.Text(toneKind(ev.Tone), stage))
		if ev.Host != "" {
			row += "  " + s.th.Text(KindMuted, "@"+san(ev.Host))
		}
		if ev.At != "" {
			row += "  " + s.th.Text(KindMuted, san(ev.At))
		}
		if eventFocused && i == s.eventNav.cursor {
			out = append(out, s.th.Selected.Render(s.th.fitTo(row, innerW)))
		} else {
			out = append(out, s.th.Trunc(row, innerW))
		}
	}
	if hidden > 0 {
		out = append(out, s.th.moreMarker(hidden))
	}
	return out
}

func (s *factorySection) detailLines(it core.FactoryLaneItem, w int) []string {
	rows := []string{
		fmt.Sprintf("kind: %s  host: %s", san(it.Kind), orDash(it.Host)),
		fmt.Sprintf("state: %s  step: %s", san(it.State), orDash(it.Step)),
	}
	if it.Workflow != "" || it.Actor != "" {
		rows = append(rows, fmt.Sprintf("workflow: %s  actor: %s", orDash(it.Workflow), orDash(it.Actor)))
	}
	if it.Duration != "" {
		rows = append(rows, fmt.Sprintf("age: %s", san(it.Duration)))
	}
	if it.Title != "" {
		rows = append(rows, "task: "+san(it.Title))
	}
	if it.Detail != "" {
		rows = append(rows, "path: "+san(it.Detail))
	}
	rows = append(rows, originRows(it.Origin)...)
	return s.wrapRows(rows, w)
}

func (s *factorySection) hostDetailLines(l core.FactoryHostLane, w int) []string {
	status := "online"
	if l.Offline {
		status = "offline"
	}
	rows := []string{
		fmt.Sprintf("host: %s  status: %s", san(l.Host), status),
		fmt.Sprintf("items: %d  active: %d  stalled: %d  blocked: %d", len(l.Items), l.ActiveCount, l.StalledCount, l.BlockedCount),
	}
	if l.QuotaSummary != "" {
		rows = append(rows, "quota: "+san(l.QuotaSummary))
	}
	if l.SpendSummary != "" {
		rows = append(rows, "spend: "+san(l.SpendSummary))
	}
	if len(l.Items) > 0 {
		ids := make([]string, 0, min(len(l.Items), 4))
		for i := 0; i < len(l.Items) && i < 4; i++ {
			ids = append(ids, san(l.Items[i].ID))
		}
		more := ""
		if len(l.Items) > 4 {
			more = fmt.Sprintf(" (+%d more)", len(l.Items)-4)
		}
		rows = append(rows, "hidden: "+strings.Join(ids, ", ")+more)
	}
	return s.wrapRows(rows, w)
}

func (s *factorySection) attentionDetailLines(a core.FactoryAttentionItem, w int) []string {
	rows := []string{
		fmt.Sprintf("kind: %s  host: %s", san(a.Kind), orDash(a.Host)),
		"reason: " + orDash(a.Reason),
	}
	if a.Detail != "" {
		rows = append(rows, "detail: "+san(a.Detail))
	}
	if a.Since != "" {
		rows = append(rows, "since: "+san(a.Since))
	}
	rows = append(rows, originRows(a.Origin)...)
	return s.wrapRows(rows, w)
}

func (s *factorySection) eventDetailLines(ev core.FactoryEvent, w int) []string {
	rows := []string{
		fmt.Sprintf("transition: %s %s %s", san(ev.FromStage), s.th.G("→"), san(ev.ToStage)),
		fmt.Sprintf("host: %s  at: %s", orDash(ev.Host), orDash(ev.At)),
	}
	if ev.Title != "" {
		rows = append(rows, "title: "+san(ev.Title))
	}
	if ev.Detail != "" {
		rows = append(rows, "detail: "+san(ev.Detail))
	}
	return s.wrapRows(rows, w)
}

// originRows says where an item was read, when that is not simply here.
func originRows(o core.Origin) []string {
	var rows []string
	if o.SSHHost != "" {
		rows = append(rows, "lambe host: "+san(o.SSHHost))
	}
	if o.Instance != "" {
		rows = append(rows, "instance: "+san(o.Instance))
	}
	if o.ReadOnly != "" {
		rows = append(rows, "read-only: "+san(o.ReadOnly))
	}
	return rows
}

// wrapRows wraps each row to the width, so a long reason or path is read rather than cut.
func (s *factorySection) wrapRows(rows []string, w int) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		for _, l := range wrap(r, w) {
			out = append(out, s.th.Trunc(l, w))
		}
	}
	return out
}
