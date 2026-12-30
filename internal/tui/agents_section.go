package tui

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/agents"
	"github.com/andrew-bierman/abacus/internal/core"
)

// The Agents tab: one dashboard of every running coding agent. It draws core's typed report and
// holds no logic of its own beyond which rows are shown. Nothing here writes or runs anything: the
// way to an agent's terminal is shown as a line to copy.

const agentsPollEvery = 10 * time.Second

var (
	keyAgentSort     = key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "sort"))
	keyAgentState    = key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "state"))
	keyAgentHarness  = key.NewBinding(key.WithKeys("H"), key.WithHelp("H", "harness"))
	keyAgentScroll   = key.NewBinding(key.WithKeys("J", "K"), key.WithHelp("J/K", "scroll detail"))
	keyAgentPreset   = key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "preset"))
	keyAgentHandover = key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "handover"))
)

type agentsMsg struct {
	report  core.AgentsReport
	session uint64
}
type agentsTickMsg struct {
	gen     int
	session uint64
}

// agentSorts are the sort keys, in the order `s` cycles them.
var agentSorts = []string{"attention", "recent", "harness", "repo"}

type agentsSection struct {
	read    func(context.Context) core.AgentsReport
	report  core.AgentsReport
	loaded  bool
	readAt  time.Time
	busy    bool
	active  bool
	session uint64
	gen     int
	th      Theme
	geom
	listNav          // ids are agent ids
	ws      *wsLayer // the optional workspace layer; nil without one

	query          string
	typing         bool
	state          core.AgentState // "" = every state
	harness        string          // "" = every harness
	sortKey        int
	vis            agentsCache
	nameCountsFrom []core.Agent
	nameCounts     map[string]int
	top            int
	detailTop      int
	notice         string

	// Handover: presets cycle with p, h builds and delegates the cswap + atuin plan for the selected
	// agent. demo never runs anything; handoff nil shows the plan instead.
	handoff         func([]string) tea.Cmd
	presets         []agents.Preset
	presetKey       int
	machine         string
	demo            bool
	handoverQueue   [][]string
	handoverRunning bool
}

func newAgentsSection(read func(context.Context) core.AgentsReport) *agentsSection {
	return &agentsSection{read: read, th: DefaultTheme(), presets: agents.DefaultPresets()}
}

func (s *agentsSection) withHandover(h func([]string) tea.Cmd, machine string) *agentsSection {
	s.handoff, s.machine = h, machine
	return s
}

func (s *agentsSection) setWorkspace(w *wsLayer) { s.ws = w }
func (s *agentsSection) layer() *wsLayer         { return s.ws }

// wsDetailVisible: the detail is drawn beside the list, or on its own once opened.
func (s *agentsSection) wsDetailVisible() bool { return !isStacked(s.width()) || s.drilled }

// agentItem is the workspace item of an agent: the name a terminal tab for it would carry, its
// worktree or else its repository. An agent with neither has no item, so nothing is guessed.
func agentItem(a core.Agent) (core.WorkspaceItem, bool) {
	id := agentName(&a)
	if !core.ItemIDRE.MatchString(id) {
		return core.WorkspaceItem{}, false
	}
	return itemOf(core.WorkspaceAgent, id, "")
}

func (s *agentsSection) agentNameCounts() map[string]int {
	all := s.report.Agents
	if len(all) == 0 {
		return nil
	}
	if len(s.nameCountsFrom) == len(all) && &s.nameCountsFrom[0] == &all[0] && s.nameCounts != nil {
		return s.nameCounts
	}
	counts := make(map[string]int, len(all))
	for i := range all {
		counts[agentName(&all[i])]++
	}
	s.nameCountsFrom = all
	s.nameCounts = counts
	return counts
}

// uniqueItem is the agent's workspace item only when no other agent shares its name. A terminal is
// looked up by name, so two agents in one repository would both land on whichever tab carries it: the
// lookup is refused rather than pointing one agent's key at the other's terminal.
func (s *agentsSection) uniqueItem(a core.Agent) (core.WorkspaceItem, bool) {
	it, ok := agentItem(a)
	if !ok {
		return it, false
	}
	return it, s.agentNameCounts()[agentName(&a)] == 1
}

// agentName is what an agent's terminal would be called: its worktree, else its repository.
func agentName(a *core.Agent) string {
	if a.Worktree != "" {
		return a.Worktree
	}
	return a.Repo
}

func (s *agentsSection) wsItems() []core.WorkspaceItem {
	count := s.agentNameCounts()
	var items []core.WorkspaceItem
	for _, a := range s.report.Agents { // uniqueItem for each, without counting the names again each time
		if it, ok := agentItem(a); ok && count[agentName(&a)] == 1 {
			items = append(items, it)
		}
	}
	return itemList(items...)
}

// wsSelected is the agent under the cursor and the name that fills a command.
func (s *agentsSection) wsSelected() (core.WorkspaceItem, string, bool) {
	l := s.visible()
	if s.cursor >= len(l) {
		return core.WorkspaceItem{}, "", false
	}
	it, ok := s.uniqueItem(l[s.cursor])
	return it, it.ID, ok
}

func (s *agentsSection) SetTheme(t Theme)     { s.th = t }
func (s *agentsSection) setSession(id uint64) { s.session = id }
func (s *agentsSection) setGen(gen int)       { s.gen = gen }
func (s *agentsSection) typesText() bool      { return s.typing }
func (s *agentsSection) Capturing() bool      { return s.typing }

func (s *agentsSection) Bindings() []key.Binding {
	enter, back := s.bindings(s.width(), len(s.visible()))
	back.SetEnabled(s.drilled || s.query != "" || s.state != "" || s.harness != "")
	it, _, ok := s.wsSelected()
	return append(moveBindings(), enter, back, keyFilter, keyAgentState, keyAgentHarness, keyAgentSort, keyAgentScroll, keyAgentPreset, keyAgentHandover, keyReload, s.ws.jumpBinding(it, ok))
}

func (s *agentsSection) fetch() tea.Cmd {
	s.busy = true
	session := s.session
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*fetchTimeout)
		defer cancel()
		return agentsMsg{report: s.read(ctx), session: session}
	}
}

func (s *agentsSection) tick() tea.Cmd {
	gen, session := s.gen, s.session
	return tea.Tick(agentsPollEvery, func(time.Time) tea.Msg { return agentsTickMsg{gen: gen, session: session} })
}

func (s *agentsSection) Init() tea.Cmd { return nil }

// activate loads on the first visit and then reads again while the tab is visible, one read at a time.
func (s *agentsSection) activate() tea.Cmd {
	s.active = true
	s.gen++
	if s.busy {
		return s.tick()
	}
	return tea.Batch(s.fetch(), s.tick())
}

func (s *agentsSection) deactivate() { s.active = false; s.gen++ }

// agentsCache is the last list visible built. Its key is everything the list depends on: the report's
// agents (a read replaces the slice, never edits it), the filters and the sort. Neither the clock nor the
// theme is read, so neither is part of it.
type agentsCache struct {
	from           []core.Agent
	query, harness string
	state          core.AgentState
	sortKey        int
	list           []core.Agent
}

// visible is the filtered, sorted list the cursor indexes. One frame asks for it several times, so it is
// kept until something it depends on changes; callers must not change it.
func (s *agentsSection) visible() []core.Agent {
	c, all := &s.vis, s.report.Agents
	if len(all) == 0 {
		return nil
	}
	if len(c.from) != len(all) || &c.from[0] != &all[0] || c.query != s.query || c.harness != s.harness || c.state != s.state || c.sortKey != s.sortKey {
		*c = agentsCache{from: all, query: s.query, harness: s.harness, state: s.state, sortKey: s.sortKey, list: s.filtered()}
	}
	return c.list
}

func (s *agentsSection) filtered() []core.Agent {
	l := core.FilterAgents(s.report.Agents, core.AgentFilter{Harness: s.harness, State: s.state, Query: s.query})
	switch agentSorts[s.sortKey] {
	case "recent":
		times := make([]time.Time, len(l))
		ord := make([]int, len(l))
		for i := range l {
			times[i] = l[i].Last()
			ord[i] = i
		}
		slices.SortStableFunc(ord, func(a, b int) int { return times[b].Compare(times[a]) })
		sorted := make([]core.Agent, len(l))
		for i, idx := range ord {
			sorted[i] = l[idx]
		}
		l = sorted
	case "harness":
		slices.SortStableFunc(l, func(a, b core.Agent) int { return strings.Compare(a.Harness, b.Harness) })
	case "repo":
		slices.SortStableFunc(l, func(a, b core.Agent) int { return strings.Compare(a.Repo, b.Repo) })
	}
	return l // the sorts are stable: ties keep the core order (what needs a person first)
}

func (s *agentsSection) ids() []string {
	l := s.visible()
	out := make([]string, len(l))
	for i, a := range l {
		out[i] = a.ID
	}
	return out
}

func (s *agentsSection) idAt(i int) string { return s.visible()[i].ID }

func (s *agentsSection) selectRow(d int) {
	if s.listNav.selectRow(d, len(s.visible()), s.idAt) {
		s.detailTop = 0
	}
}

// nextState cycles the state filter through "all" and the states that exist.
func (s *agentsSection) nextState() {
	opts := []core.AgentState{""}
	have := s.report.Counts()
	for _, st := range core.AgentStates {
		if have[st] > 0 {
			opts = append(opts, st)
		}
	}
	s.state = cycle(opts, s.state)
}

// presetList returns the handover presets: the configured list, else the built-in plan/quick pair.
func (s *agentsSection) presetList() []agents.Preset {
	if len(s.presets) > 0 {
		return s.presets
	}
	return agents.DefaultPresets()
}

func (s *agentsSection) activePreset() agents.Preset {
	l := s.presetList()
	if s.presetKey >= len(l) {
		s.presetKey = 0
	}
	return l[s.presetKey]
}

func (s *agentsSection) nextPreset() {
	l := s.presetList()
	s.presetKey = (s.presetKey + 1) % len(l)
}

// selectedAgent returns the agent under the cursor.
func (s *agentsSection) selectedAgent() (core.Agent, bool) {
	l := s.visible()
	if s.cursor < 0 || s.cursor >= len(l) {
		return core.Agent{}, false
	}
	return l[s.cursor], true
}

func (s *agentsSection) nextHarness() {
	opts := []string{""}
	seen := map[string]bool{}
	for _, a := range s.report.Agents {
		if !seen[a.Harness] {
			seen[a.Harness] = true
			opts = append(opts, a.Harness)
		}
	}
	s.harness = cycle(opts, s.harness)
}

func cycle[T comparable](opts []T, cur T) T {
	for i, o := range opts {
		if o == cur {
			return opts[(i+1)%len(opts)]
		}
	}
	return opts[0]
}

func (s *agentsSection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case agentsMsg:
		if m.session != 0 && m.session != s.session {
			return s, nil
		}
		s.report, s.loaded, s.busy, s.readAt = m.report, true, false, nowFn()
		s.reanchor(s.ids(), false)
		s.settle(len(s.visible()))
		return s, s.ws.fetch(s.wsItems())
	case workspaceMsg:
		s.ws.receive(m)
	case handoffDoneMsg:
		if s.handoverRunning {
			if m.err != nil {
				s.handoverRunning, s.handoverQueue = false, nil
				s.notice = "handover stopped: " + core.Sanitize(m.err.Error())
				return s, nil
			}
			if len(s.handoverQueue) > 0 {
				return s, s.nextHandover()
			}
			s.handoverRunning = false
			s.notice = "handover launched"
			return s, nil
		}
		if s.ws.done() && m.err != nil {
			s.ws.note = []string{"The workspace did not open: " + core.Sanitize(m.err.Error())}
		}
	case agentsTickMsg:
		if m.gen != s.gen || !s.active || (m.session != 0 && m.session != s.session) {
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
		s.notice = ""
		if s.typing {
			s.typeKey(m)
			return s, nil
		}
		if s.ws.swallow() { // the key that closes a workspace notice does nothing else
			return s, nil
		}
		switch {
		case key.Matches(m, keyWorkspace):
			it, _, ok := s.wsSelected()
			return s, s.ws.jump(it, ok)
		case key.Matches(m, keyUp):
			s.step(-1, len(s.visible()), s.idAt)
			s.detailTop = 0
		case key.Matches(m, keyDown):
			s.step(1, len(s.visible()), s.idAt)
			s.detailTop = 0
		case key.Matches(m, keyPage):
			s.step(pageStep(m, s.h/2), len(s.visible()), s.idAt)
			s.detailTop = 0
		case key.Matches(m, keyEnter):
			s.enter(s.width(), len(s.visible()))
		case key.Matches(m, keyBack):
			if !s.back() { // esc peels one layer: the detail, then the filters
				switch {
				case s.query != "":
					s.query = ""
				case s.state != "":
					s.state = ""
				case s.harness != "":
					s.harness = ""
				}
				s.reanchor(s.ids(), false)
			}
		case key.Matches(m, keyFilter):
			s.typing, s.drilled = true, false
		case key.Matches(m, keyAgentState):
			s.nextState()
			s.reanchor(s.ids(), false)
		case key.Matches(m, keyAgentHarness):
			s.nextHarness()
			s.reanchor(s.ids(), false)
		case key.Matches(m, keyAgentSort):
			s.sortKey = (s.sortKey + 1) % len(agentSorts)
			s.reanchor(s.ids(), false)
		case key.Matches(m, keyAgentPreset):
			s.nextPreset()
			if p := s.activePreset(); p.Name != "" {
				s.notice = "handover preset " + san(p.Name) + " (" + san(p.Account) + "/" + san(p.Model) + ")"
			}
		case key.Matches(m, keyAgentHandover):
			return s, s.startHandover()
		case m.String() == "J":
			s.detailTop++
		case m.String() == "K":
			s.detailTop = max(0, s.detailTop-1)
		case key.Matches(m, keyReload):
			if !s.busy {
				return s, s.fetch()
			}
		}
	}
	return s, nil
}

// startHandover builds the one-key handover plan for the selected agent: the active preset's
// account+model, the next harness (cross-harness), and the configured machine (cross-machine through
// Atuin's @host branch). It delegates the commands through handoff; with no handoff or in demo mode it
// only shows the plan, never runs anything.
func (s *agentsSection) startHandover() tea.Cmd {
	if s.handoverRunning {
		return nil
	}
	a, ok := s.selectedAgent()
	if !ok {
		s.notice = "no agent selected to hand over"
		return nil
	}
	p := s.activePreset()
	target := agents.NextTargetHarness(a.Harness)
	machine := s.machine
	if machine == "" {
		machine = p.Machine
	}
	plan, err := agents.PlanHandover(agents.HandoverRequest{
		Preset: p.Name, Presets: s.presetList(), FromHarness: a.Harness,
		TargetHarness: target, Machine: machine,
	})
	if err != nil {
		s.notice = "handover: " + core.Sanitize(err.Error())
		return nil
	}
	if s.demo || s.handoff == nil {
		s.notice = "handover " + p.Name + " (" + p.Account + "/" + p.Model + ") " + a.Title() + " → " + core.HarnessTitle(plan.Harness) + ": " + core.Sanitize(plan.Display)
		return nil
	}
	s.notice = "handover " + p.Name + " " + a.Title() + " → " + core.HarnessTitle(plan.Harness)
	s.handoverQueue = plan.Argvs()
	s.handoverRunning = true
	return s.nextHandover()
}

// nextHandover runs the next queued command; handoffDoneMsg runs the one after it.
func (s *agentsSection) nextHandover() tea.Cmd {
	if len(s.handoverQueue) == 0 {
		s.handoverRunning = false
		return nil
	}
	if s.handoff == nil {
		s.handoverRunning, s.handoverQueue = false, nil
		s.notice = "handover needs cswap + atuin, which are not available"
		return nil
	}
	argv := s.handoverQueue[0]
	s.handoverQueue = s.handoverQueue[1:]
	return s.handoff(argv)
}

func (s *agentsSection) typeKey(m tea.KeyMsg) {
	switch m.Type {
	case tea.KeyEnter:
		s.typing = false
	case tea.KeyEsc:
		s.typing, s.query = false, ""
	case tea.KeyBackspace:
		s.query = dropLast(s.query)
	case tea.KeyRunes, tea.KeySpace:
		s.query = typedQuery(s.query, m)
	}
	s.reanchor(s.ids(), false)
}

// ---- drawing ----

func agentGlyph(st core.AgentState) string {
	switch st {
	case core.AgentRunning:
		return "●"
	case core.AgentWaiting:
		return "◐"
	case core.AgentIdle:
		return "○"
	case core.AgentError:
		return "×"
	case core.AgentStopped:
		return "·"
	}
	return "?"
}

// gauge draws a share as filled and empty cells exactly w wide. A nearly full gauge is a warning
// and a full one a failure; an unknown share is a row of dots.
func (s *agentsSection) gauge(pct *float64, w int) string { return gauge(s.th, pct, w) }

func gauge(th Theme, pct *float64, w int) string {
	if w < 1 {
		return ""
	}
	if pct == nil {
		return th.Text(KindMuted, strings.Repeat(th.G("·"), w))
	}
	filled := int(*pct/100*float64(w) + 0.5)
	filled = max(0, min(w, filled))
	kind := KindOK
	switch {
	case *pct >= 90:
		kind = KindFail
	case *pct >= 75:
		kind = KindWarn
	}
	return th.Text(kind, strings.Repeat(th.G("▰"), filled)) + th.Text(KindMuted, strings.Repeat(th.G("▱"), w-filled))
}

func pctText(p *float64) string {
	if p == nil {
		return "?"
	}
	return fmt.Sprintf("%.0f%%", *p)
}

// agentCols: state, harness, where, task (the flexible one), age, context, evidence. A higher prio drops first.
var agentCols = table{cols: []column{
	{min: 10, max: 10, prio: 0},
	{min: 11, max: 11, prio: 1},
	{min: 10, max: 26, prio: 0},
	{min: 12, prio: 2},
	{min: 4, max: 4, prio: 1, right: true},
	{min: 9, max: 9, prio: 3},
	{min: 10, max: 11, prio: 4},
}, gap: 2}

// agentTable is agentCols for a list inner cells wide. Room beyond the minimums goes to where and task in
// equal parts, up to 26 and 24 cells, before the evidence column (the ~ on a state says it already) gets any.
func agentTable(inner int) table {
	cols := append([]column(nil), agentCols.cols...)
	spare := inner - agentCols.gap*5
	for _, c := range cols[:6] {
		spare -= c.min
	}
	if spare > 0 {
		cols[2].min = min(cols[2].min+spare/2, 26)
		cols[3].min = min(cols[3].min+spare-spare/2, 24)
	}
	return table{cols: cols, gap: agentCols.gap}
}

func agentWhere(a core.Agent) string {
	w := a.Repo
	if a.Branch != "" {
		w += "@" + a.Branch
	}
	if w == "" && a.Cwd != "" { // no repository: the directory's own name, not a path that fills the column
		w = path.Base(a.Cwd)
	}
	return w
}

// evidence is how the state was learned; a guess carries a "~".
func evidence(a core.Agent) string {
	if a.Guess() {
		return "~" + string(a.Source)
	}
	return string(a.Source)
}

func (s *agentsSection) strip(w int) []string {
	r := s.report
	var out []string
	for _, l := range r.RateLimits {
		parts := []string{s.th.Header.Render(quotaTitle(l))}
		if badge := quotaWarnBadge(s.th, l); badge != "" {
			parts = append(parts, badge)
		}
		if l.FiveHourPct != nil {
			parts = append(parts, s.limitPartWithPace(core.WindowLabel(l.ShortWindowMinutes, "5h"), l.FiveHourPct, l.FiveHourResets, l.FiveHourExpectedPct, l.FiveHourWillLast, l.Stale))
		}
		if l.SevenDayPct != nil {
			parts = append(parts, s.limitPartWithPace(core.WindowLabel(l.LongWindowMinutes, "7d"), l.SevenDayPct, l.SevenDayResets, l.SevenDayExpectedPct, l.SevenDayWillLast, l.Stale))
		}
		if len(parts) > 1 {
			if l.Stale {
				parts = append(parts, s.th.Text(KindMuted, "stale"))
			}
			out = append(out, s.th.Trunc(strings.Join(parts, "  "), w))
		}
	}
	if n := len(r.OrphanPorts); n > 0 {
		out = append(out, s.th.Trunc(s.th.Text(KindWarn, fmt.Sprintf("%s still open after their agent ended: %s", core.Plural(n, "port"), orphanList(r.OrphanPorts))), w))
	}
	return out
}

// limitPart is one rate-limit window: label, gauge, share and, while the read is fresh, how long until
// it resets. A stale read is drawn dim and without the countdown: the window may have rolled over.
func (s *agentsSection) limitPart(label string, pct *float64, resets string, stale bool) string {
	return s.limitPartWithPace(label, pct, resets, nil, nil, stale)
}

func (s *agentsSection) limitPartWithPace(label string, pct *float64, resets string, expectedPct *float64, willLast *bool, stale bool) string {
	if stale {
		return s.th.Text(KindMuted, label+" "+plainGauge(s.th, pct, quotaBarWidth)+" "+pctText(pct))
	}
	out := label + " " + quotaGauge(s.th, pct, quotaBarWidth) + " " + pctText(pct)
	if pace := s.paceTag(expectedPct, willLast); pace != "" {
		out += " " + pace
	}
	if t, err := time.Parse(time.RFC3339, resets); err == nil {
		if d := t.Sub(nowFn()); d > 0 {
			out += " " + s.th.G("↻") + shortDuration(d)
		}
	}
	return out
}

// paceTag formats optional cswap/stateapi pace projection metadata without altering output when absent.
func (s *agentsSection) paceTag(expectedPct *float64, willLast *bool) string {
	if expectedPct == nil && willLast == nil {
		return ""
	}
	var bits []string
	if expectedPct != nil {
		bits = append(bits, fmt.Sprintf("exp %.0f%%", *expectedPct))
	}
	if willLast != nil {
		if *willLast {
			bits = append(bits, "ok")
		} else {
			bits = append(bits, "fast")
		}
	}
	tag := "(" + strings.Join(bits, ", ") + ")"
	if willLast != nil && !*willLast {
		return s.th.Text(KindWarn, tag)
	}
	return s.th.Text(KindMuted, tag)
}

// shortDuration is "25m", "2h" or "3d": the largest whole unit.
func shortDuration(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", max(1, int(d.Minutes())))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// tokenText is a token count in a short form: 950, 1.2k, 84k, 1.5M.
func tokenText(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	case n < 1_000_000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1e6)
}

// spark draws a series as one block per point, scaled to its own largest value (zero is the lowest
// block), the newest w points when there are more.
func spark(pts []int64, w int) string {
	if w < 1 || len(pts) == 0 {
		return ""
	}
	if len(pts) > w {
		pts = pts[len(pts)-w:]
	}
	top := int64(1)
	for _, v := range pts {
		top = max(top, v)
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	out := make([]rune, len(pts))
	for i, v := range pts {
		// float64: a point near the int64 limit must not overflow the scale (nor index below zero)
		out[i] = blocks[max(0, min(len(blocks)-1, int(float64(v)/float64(top)*float64(len(blocks)-1))))]
	}
	return string(out)
}

func orphanList(ps []core.AgentPort) string {
	var out []string
	for _, p := range ps {
		out = append(out, fmt.Sprintf("%d", p.Port))
	}
	return strings.Join(out, ", ")
}

func (s *agentsSection) listTitle() string {
	r := s.report
	t := fmt.Sprintf("Agents %d", len(s.visible()))
	if len(s.visible()) != len(r.Agents) {
		t += fmt.Sprintf("/%d", len(r.Agents))
	}
	if r.TokenRate != nil {
		t += fmt.Sprintf(" %s %.0f tok/s", s.th.G("·"), *r.TokenRate)
	}
	return s.th.titled(t, r.Source)
}

// filterLine shows the active narrowing, sort and the count.
func (s *agentsSection) filterLine() string {
	var parts []string
	if s.state != "" {
		parts = append(parts, "state:"+string(s.state))
	}
	if s.harness != "" {
		parts = append(parts, "harness:"+s.harness)
	}
	if s.typing || s.query != "" {
		caret := ""
		if s.typing {
			caret = s.th.GS("▏")
		}
		parts = append(parts, "/"+san(s.query)+caret)
	}
	parts = append(parts, "sort: "+agentSorts[s.sortKey], "~ guessed from files")
	return s.th.Text(KindMuted, strings.Join(parts, "  "))
}

func (s *agentsSection) listLines(g duoGeom) []string {
	th := s.th
	l := s.visible()
	if len(l) == 0 {
		msg := s.th.GS("no agents detected — start a local coding agent")
		if len(s.report.Agents) > 0 {
			msg = "no agent matches the filters (esc clears them)"
		}
		return centerBody(wrap(th.Text(KindMuted, msg), g.listInner()), g.listInner(), 0)
	}
	now := nowFn()
	rows := lazyRows{tb: agentTable(g.listInner() - 2), cursor: s.cursor,
		raw: func(i, c int) (string, int) {
			a := &l[i]
			guess := 0
			if a.Guess() {
				guess = 1 // the "~"
			}
			switch c {
			case 0:
				return string(a.State), 2 + guess // the glyph and a space
			case 1:
				return a.Title(), 0
			case 2:
				return agentWhere(*a), 0
			case 3:
				return a.Task, 0
			case 4:
				return a.Age(now), 0
			case 5:
				return padTo(pctText(a.ContextPct), 3), 5 // the gauge and a space
			}
			return string(a.Source), guess
		},
		cells: func(i int, selected bool) []string {
			a := l[i]
			kind := toneKind(a.State.Tone())
			glyph, st := th.G(agentGlyph(a.State)), string(a.State)
			if a.Guess() { // the tilde says the state is a guess from files, not the agent's own report
				st += "~"
			}
			// the selected row is drawn without per-cell color, so its gauge is plain text of the same width
			state, bar, ev := glyph+" "+st, plainGauge(th, a.ContextPct, 4), evidence(a)
			if !selected {
				state, bar, ev = th.Text(kind, glyph)+" "+th.Text(kind, st), s.gauge(a.ContextPct, 4), th.Text(KindMuted, ev)
			}
			return []string{state, san(a.Title()), orDash(agentWhere(a)), orDash(a.Task), orDash(a.Age(now)), bar + " " + padTo(pctText(a.ContextPct), 3), ev}
		}}
	lines := make([]string, len(l))
	lo, hi := windowSpan(len(l), s.cursor, g.inner, s.top)
	rows.draw(th, g.listInner(), lines, lo, hi)
	return windowLines(th, lines, s.cursor, g.inner, &s.top)
}

func plainGauge(th Theme, p *float64, w int) string {
	if p == nil {
		return strings.Repeat(th.G("·"), w)
	}
	f := max(0, min(w, int(*p/100*float64(w)+0.5)))
	return strings.Repeat(th.G("▰"), f) + strings.Repeat(th.G("▱"), w-f)
}

func (s *agentsSection) detailLines(iw int) []string {
	th := s.th
	l := s.visible()
	if s.cursor >= len(l) {
		return nil
	}
	a := l[s.cursor]
	now := nowFn()
	field := func(label, v string) string { return th.Label.Render(padTo(label, 11)) + orDash(v) }
	kind := toneKind(a.State.Tone())
	out := []string{th.Header.Render(san(a.Title())) + " " + th.Badge(kind, string(a.State))}
	if a.Guess() {
		out = append(out, th.Text(KindMuted, "state guessed from "+string(a.Source)+", not reported by the agent"))
	}
	out = append(out, "")
	if a.Task != "" {
		for i, ln := range wrap(san(a.Task), max(iw-11, 8)) {
			label := ""
			if i == 0 {
				label = "task"
			}
			out = append(out, th.Label.Render(padTo(label, 11))+ln)
		}
	}
	place := a.Repo
	if a.Branch != "" {
		place += "@" + a.Branch
	}
	if a.Worktree != "" {
		place += " (worktree " + a.Worktree + ")"
	}
	out = append(out, field("where", place), field("directory", a.Cwd))
	ident := strings.TrimSpace(a.Model)
	if a.PID > 0 {
		ident += "  pid " + fmt.Sprint(a.PID)
	}
	out = append(out, field("agent", strings.TrimSpace(ident)))
	act := agoText(a.Age(now))
	if a.Tokens != nil {
		act += fmt.Sprintf("  %d tokens", *a.Tokens)
	}
	if a.CostUSD != nil {
		act += fmt.Sprintf("  $%.2f", *a.CostUSD)
	}
	out = append(out, field("last seen", strings.TrimSpace(act)))
	if g := a.Git; g != nil {
		changes := "clean"
		if g.Added+g.Modified > 0 {
			changes = fmt.Sprintf("%d added  %d modified", g.Added, g.Modified)
		}
		out = append(out, field("changes", changes))
	}
	// the gauge gives way to the numbers when the detail is narrow
	tail := " " + pctText(a.ContextPct)
	switch {
	case a.ContextTokens != nil && a.ContextWindow != nil:
		tail += "  " + tokenText(*a.ContextTokens) + "/" + tokenText(*a.ContextWindow)
	case a.ContextTokens != nil:
		tail += "  " + tokenText(*a.ContextTokens) + " tokens" // the window is not recorded
	}
	out = append(out, s.th.Trunc(th.Label.Render(padTo("context", 11))+s.gauge(a.ContextPct, max(4, min(12, iw-11-len(tail))))+tail, iw))
	if n := len(a.TurnTokens); n >= 2 {
		peak := int64(0)
		for _, v := range a.TurnTokens {
			peak = max(peak, v)
		}
		note := fmt.Sprintf("  last %s  peak %s", tokenText(a.TurnTokens[n-1]), tokenText(peak))
		out = append(out, s.th.Trunc(th.Label.Render(padTo("turns", 11))+th.Text(KindAccent, th.GS(spark(a.TurnTokens, max(4, min(24, iw-11-len(note))))))+th.Text(KindMuted, note), iw))
	}
	srcs := make([]string, 0, len(a.Sources))
	for _, e := range a.Sources {
		srcs = append(srcs, string(e))
	}
	out = append(out, field("seen by", strings.Join(srcs, ", ")))
	if it, ok := s.uniqueItem(a); ok {
		out = append(out, s.ws.detail(th, it, ok, 11)...)
	} else if _, named := agentItem(a); named {
		out = append(out, th.Text(KindMuted, "terminal lookup skipped: another agent shares this name"))
	}
	if a.Term != nil {
		out = append(out, field(a.Term.Kind, a.Term.Ref))
		if a.Term.Command != "" {
			out = append(out, th.Label.Render(padTo("go there", 11))+th.Text(KindAccent, san(a.Term.Command)))
		}
	}
	if len(a.Subs) > 0 {
		out = append(out, "", th.Header.Render("Subagents"))
		for i, sa := range a.Subs {
			branch := th.GS("├─")
			if i == len(a.Subs)-1 {
				branch = th.GS("└─")
			}
			tok := ""
			if sa.Tokens != nil {
				tok = fmt.Sprintf("  %d tok", *sa.Tokens)
			}
			out = append(out, s.th.Trunc(" "+branch+" "+san(sa.Name)+"  "+th.Text(KindMuted, san(sa.State)+tok), iw))
		}
	}
	if len(a.Ports) > 0 {
		out = append(out, "", th.Header.Render("Ports"))
		for _, p := range a.Ports {
			out = append(out, fmt.Sprintf("  %d  %s", p.Port, san(p.Command)))
		}
	}
	if len(a.Children) > 0 {
		out = append(out, "", th.Header.Render("Child processes"))
		for _, c := range a.Children {
			mem := ""
			if c.MemKB != nil {
				mem = fmt.Sprintf("  %d MB", *c.MemKB/1024)
			}
			out = append(out, s.th.Trunc("  "+san(c.Command)+th.Text(KindMuted, mem), iw))
		}
	}
	return out
}

func agoText(age string) string {
	if age == "" {
		return ""
	}
	return age + " ago"
}

func (s *agentsSection) View() string {
	th := s.th
	w := s.width()
	if !s.loaded {
		return loadingView(th, "Agents", w, s.h)
	}
	r := s.report
	switch r.State {
	case core.NotConnected:
		return joinLines(notConnectedBox(th, "Agents", r.Reason, r.HowToConnect, w, s.h))
	case core.Degraded:
		if len(r.Agents) == 0 {
			return joinLines(stateBox(th, "Agents", unavailableBody(th, r.Reason, innerW(w)), w, s.h))
		}
	}
	if box, ok := s.ws.noteBox(th, w, s.h); ok {
		return joinLines(box)
	}
	var top []string
	if s.h >= hSummary {
		top = s.strip(w)
	}
	top = append(top, s.th.Trunc(s.filterLine(), w))
	for _, n := range r.Notes {
		top = append(top, s.th.Trunc(th.Text(KindMuted, "note: "+san(n)), w))
	}
	if s.notice != "" {
		top = append(top, noticeLine(th, w, s.notice)...)
	}
	h := s.h
	if h > 0 {
		h = max(h-len(top), 3)
	}
	g := duoLayout(w, h)
	list := s.listLines(g)
	detail := s.detailLines(innerW(g.detail))
	s.detailTop = max(0, min(s.detailTop, len(detail)-1))
	if s.detailTop > 0 {
		detail = detail[s.detailTop:]
	}
	if g.inner > 0 {
		detail = clipLines(th, detail, g.inner)
	}
	body := append(top, g.draw(th, s.listTitle(), list, "Agent", detail, s.drilled)...)
	return joinLines(body)
}

// ---- global search ----

func (s *agentsSection) searchStamp() string {
	if !s.loaded {
		return stamp(core.SearchLoading, time.Time{}, "")
	}
	return stamp(core.SearchSearched, s.readAt, "")
}

func (s *agentsSection) searchFeed() core.SearchFeed {
	switch {
	case !s.loaded:
		return core.SearchFeed{Domain: core.DomainAgents, State: core.SearchLoading}
	case s.report.State == core.NotConnected:
		return core.SearchFeed{Domain: core.DomainAgents, State: core.SearchNotConnected}
	}
	return core.SearchFeed{Domain: core.DomainAgents, ReadAt: s.readAt, PollEvery: agentsPollEvery, Docs: core.AgentsSearchDocs(s.report), Reason: s.report.Reason}
}

func (s *agentsSection) searchLoad() tea.Cmd {
	if s.loaded || s.busy {
		return nil
	}
	return s.fetch()
}

func (s *agentsSection) jumpTo(r core.SearchResult) (jumpResult, string) {
	id := r.Jump()
	find := func() int {
		for i, a := range s.visible() {
			if a.ID == id {
				return i
			}
		}
		return -1
	}
	res := jumpOK
	i := find()
	if i < 0 && (s.query != "" || s.state != "" || s.harness != "") { // the tab's own filters may hide it
		s.query, s.state, s.harness, s.typing = "", "", "", false
		if i = find(); i >= 0 {
			res = jumpCleared
		}
	}
	if i < 0 {
		return jumpGone, ""
	}
	s.cursor, s.drilled = i, false
	if l := s.visible(); s.cursor < len(l) {
		s.selected = l[s.cursor].ID
	}
	return res, ""
}
