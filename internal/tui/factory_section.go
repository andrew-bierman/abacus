package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

const factoryPollEvery = 5 * time.Second

var (
	keyFactoryAttention = key.NewBinding(key.WithKeys("!"), key.WithHelp("!", "attention only"))
	keyFactoryJumpAttn  = key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "next attention"))
)

type factoryMsg struct {
	snap    core.FactorySnapshot
	err     error
	session uint64
	seq     int
}

type factoryTickMsg struct {
	gen     int
	session uint64
}

// factorySection renders the OpenFactory/Beam-style Factory tab:
//  1. Needs You / Blocked rail pinned at the top
//  2. Live Host Lanes grouped by host (nucbox, macmini, VPSs, local)
//  3. Moving Cards / Event Stream alongside the selected lane's detail
//
// It reads from existing Queues (Lambe) and Agents/quota feeds with zero bundled
// host CLIs or shell-outs.
type factorySection struct {
	read          func(context.Context) (core.FactorySnapshot, error)
	readHostSpend func(context.Context) map[string]string
	rexArgv       func(machine string) []string
	handoff       func(argv []string) tea.Cmd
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
	filter        string
	typing        bool
	attentionOnly bool
	notice        string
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
		demo:    demo,
	}
	if lm != nil {
		s.rexArgv = lm.RexArgv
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
			v, lmErr = lm.Read(ctx)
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
func (s *factorySection) Capturing() bool      { return s.typing }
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
	session, seq, read := s.session, s.seq, s.read
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		snap, err := read(ctx)
		return factoryMsg{snap: snap, err: err, session: session, seq: seq}
	}
}

func (s *factorySection) refresh() tea.Cmd { return s.fetch() }

func (s *factorySection) Bindings() []key.Binding {
	items := s.visibleItems()
	enter, back := s.bindings(s.width(), len(items))
	back.SetEnabled(s.drilled || s.filter != "" || s.attentionOnly)
	out := append(moveBindings(), enter, back, keyFilter, keyFactoryAttention, keyFactoryJumpAttn, keyReload)
	if s.rexArgv != nil && len(items) > 0 {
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

// filteredLanes returns host lanes matching the active `/` filter and `!` attention toggle.
func (s *factorySection) filteredLanes() []core.FactoryHostLane {
	needle := strings.ToLower(s.filter)
	var out []core.FactoryHostLane
	for _, l := range s.snap.Lanes {
		if s.attentionOnly && !l.Offline && l.StalledCount == 0 && l.BlockedCount == 0 {
			hasAttn := false
			for _, it := range l.Items {
				if isAttentionLaneItem(it) {
					hasAttn = true
					break
				}
			}
			if !hasAttn {
				continue
			}
		}
		if needle == "" && !s.attentionOnly {
			out = append(out, l)
			continue
		}
		hostMatches := needle != "" && strings.Contains(strings.ToLower(l.Host), needle)
		if hostMatches && !s.attentionOnly {
			out = append(out, l)
			continue
		}
		var kept []core.FactoryLaneItem
		for _, it := range l.Items {
			if s.attentionOnly && !isAttentionLaneItem(it) {
				continue
			}
			if needle != "" && !hostMatches {
				hay := strings.ToLower(strings.Join([]string{it.ID, it.Title, it.Host, it.Step, it.State, it.Workflow, it.Actor}, " "))
				if !strings.Contains(hay, needle) {
					continue
				}
			}
			kept = append(kept, it)
		}
		if len(kept) > 0 || (l.Offline && (needle == "" || hostMatches)) {
			cp := l
			cp.Items = kept
			out = append(out, cp)
		}
	}
	return out
}

func (s *factorySection) visibleItems() []core.FactoryLaneItem {
	lanes := s.filteredLanes()
	var out []core.FactoryLaneItem
	for _, l := range lanes {
		out = append(out, l.Items...)
	}
	return out
}

func (s *factorySection) filteredAttention() []core.FactoryAttentionItem {
	if s.filter == "" {
		return s.snap.Attention
	}
	needle := strings.ToLower(s.filter)
	var out []core.FactoryAttentionItem
	for _, a := range s.snap.Attention {
		hay := strings.ToLower(strings.Join([]string{a.Kind, a.ID, a.Host, a.Reason, a.Detail}, " "))
		if strings.Contains(hay, needle) {
			out = append(out, a)
		}
	}
	return out
}

func (s *factorySection) filteredEvents() []core.FactoryEvent {
	if s.filter == "" {
		return s.snap.Events
	}
	needle := strings.ToLower(s.filter)
	var out []core.FactoryEvent
	for _, ev := range s.snap.Events {
		hay := strings.ToLower(strings.Join([]string{ev.ID, ev.Title, ev.FromStage, ev.ToStage, ev.Host, ev.Detail}, " "))
		if strings.Contains(hay, needle) {
			out = append(out, ev)
		}
	}
	return out
}

func (s *factorySection) ids() []string {
	items := s.visibleItems()
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Key
	}
	return out
}

func (s *factorySection) idAt(i int) string {
	items := s.visibleItems()
	if i < 0 || i >= len(items) {
		return ""
	}
	return items[i].Key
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
		s.snap, s.err, s.loaded = msg.snap, msg.err, true
		s.reanchor(s.ids(), false)
		s.settle(len(s.visibleItems()))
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
		s.fit(s.width())
	case tea.KeyMsg:
		s.notice = ""
		if s.typing {
			s.typeKey(msg)
			return s, nil
		}
		items := s.visibleItems()
		switch {
		case key.Matches(msg, keyUp):
			s.up(s.ids())
		case key.Matches(msg, keyDown):
			s.down(s.ids())
		case key.Matches(msg, keyPage):
			s.step(pageStep(msg, s.h/2), len(items), s.idAt)
		case key.Matches(msg, keyEnter):
			s.enter(s.width(), len(items))
		case key.Matches(msg, keyBack):
			if !s.back() {
				if s.filter != "" {
					s.filter = ""
					s.reanchor(s.ids(), false)
				} else if s.attentionOnly {
					s.attentionOnly = false
					s.reanchor(s.ids(), false)
				}
			}
		case key.Matches(msg, keyFilter):
			s.typing, s.drilled = true, false
		case key.Matches(msg, keyFactoryAttention):
			s.attentionOnly = !s.attentionOnly
			s.reanchor(s.ids(), false)
			s.settle(len(s.visibleItems()))
		case key.Matches(msg, keyFactoryJumpAttn):
			s.jumpNextAttention(items)
		case key.Matches(msg, keyReload):
			return s, s.fetch()
		case key.Matches(msg, keyOpen):
			if s.cursor >= len(items) || s.rexArgv == nil {
				return s, nil
			}
			host := items[s.cursor].Host
			if host == "" || host == "local" {
				s.notice = "selected item is local; no remote host session to open"
				return s, nil
			}
			if !core.ValidHandoffHost(host) {
				s.notice = "host name is not safe to pass to rex"
				return s, nil
			}
			if s.demo {
				s.notice = "Demo data: " + strings.Join(s.rexArgv(host), " ")
				return s, nil
			}
			if s.handoff != nil {
				return s, s.handoff(s.rexArgv(host))
			}
		}
	}
	return s, nil
}

func (s *factorySection) jumpNextAttention(items []core.FactoryLaneItem) {
	if len(items) == 0 {
		s.notice = "no lane items"
		return
	}
	for off := 1; off <= len(items); off++ {
		idx := (s.cursor + off) % len(items)
		if isAttentionLaneItem(items[idx]) {
			s.cursor = idx
			s.selected = items[idx].Key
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
	case tea.KeyRunes, tea.KeySpace:
		s.filter = typedQuery(s.filter, msg)
	}
	s.reanchor(s.ids(), false)
}

func (s *factorySection) describeSelected() (describeItem, string) {
	items := s.visibleItems()
	if s.cursor < 0 || s.cursor >= len(items) {
		return describeItem{}, "no factory lane item selected"
	}
	it := items[s.cursor]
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

func (s *factorySection) View() string {
	w := s.width()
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
	lanes := s.filteredLanes()
	items := s.visibleItems()
	events := s.filteredEvents()

	laneTitle := fmt.Sprintf("Live Lanes %d %s %d hosts", len(items), s.th.G("·"), len(lanes))
	if s.demo {
		laneTitle += " " + s.th.G("·") + " demo data"
	}
	laneBody := s.renderLanesBody(lanes, g.listInner(), g.inner)

	rightTitle := fmt.Sprintf("Moving Cards %d", len(events))
	var selected *core.FactoryLaneItem
	if s.cursor >= 0 && s.cursor < len(items) {
		it := items[s.cursor]
		selected = &it
	}
	rightBody := s.renderRightPane(selected, events, max(g.detail-panelChromeW, 1), g.inner)

	body := g.draw(s.th, laneTitle, laneBody, rightTitle, rightBody, s.drilled)
	out = append(out, body...)
	if s.h > 0 && len(out) > s.h {
		out = out[:s.h]
	}
	return joinLines(out)
}

func (s *factorySection) renderNeedsYouRail(attn []core.FactoryAttentionItem, w int) []string {
	if len(attn) == 0 {
		line := s.th.Badge(KindOK, "clear") + " " + s.th.Text(KindMuted, "0 needs you / blocked")
		return []string{s.th.Trunc(line, w)}
	}
	// Compact 1-line rail when body height is tight.
	if s.h > 0 && s.h < hRule {
		first := attn[0]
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
	rows := make([]string, 0, maxRows+1)
	for i := 0; i < maxRows; i++ {
		a := attn[i]
		badge := s.th.Badge(toneKind(a.Tone), a.Kind)
		host := ""
		if a.Host != "" {
			host = " @" + san(a.Host)
		}
		detail := san(a.Reason)
		if a.Detail != "" {
			detail += " " + s.th.G("·") + " " + san(a.Detail)
		}
		line := fmt.Sprintf("%s %s%s  %s", badge, san(a.ID), host, detail)
		rows = append(rows, s.th.Trunc(line, inner))
	}
	if len(attn) > maxRows {
		rows = append(rows, s.th.moreMarker(len(attn)-maxRows))
	}
	title := fmt.Sprintf("Needs You / Blocked (%d)", len(attn))
	return panel(s.th, title, rows, w, len(rows)+panelChromeH, false)
}

func (s *factorySection) renderLanesBody(lanes []core.FactoryHostLane, innerW, innerH int) []string {
	if len(lanes) == 0 {
		msg := "no active host lanes"
		if s.filter != "" {
			msg = fmt.Sprintf("no lanes matching %q", s.filter)
		} else if s.err != nil {
			msg = "sources unavailable: " + san(s.err.Error())
		}
		return []string{s.th.Text(KindMuted, s.th.Trunc(msg, innerW))}
	}
	var all []string
	cursorLine := 0
	itemIdx := 0
	for _, lane := range lanes {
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
		hdrStyle := s.th.Header
		if lane.Offline {
			all = append(all, s.th.Text(KindFail, s.th.Trunc(hdr, innerW)))
		} else {
			all = append(all, hdrStyle.Render(s.th.Trunc(hdr, innerW)))
		}
		for _, it := range lane.Items {
			prefix := "  "
			if itemIdx == s.cursor {
				prefix = s.th.G("▸") + " "
				cursorLine = len(all)
			}
			badge := s.th.Badge(toneKind(it.Tone), it.State)
			if it.Stalled {
				badge = s.th.Badge(KindFail, "stalled")
			}
			parts := []string{prefix + san(it.ID), badge}
			if it.Step != "" {
				parts = append(parts, san(it.Step))
			}
			if it.Duration != "" {
				parts = append(parts, s.th.Text(KindMuted, san(it.Duration)))
			}
			row := strings.Join(parts, "  ")
			if itemIdx == s.cursor {
				row = s.th.Selected.Render(s.th.fitTo(row, innerW))
			} else {
				row = s.th.Trunc(row, innerW)
			}
			all = append(all, row)
			itemIdx++
		}
	}
	if innerH > 0 && len(all) > innerH {
		vis, _, hidden := windowMore(all, cursorLine, innerH, 0)
		if hidden > 0 {
			vis = append(vis, s.th.moreMarker(hidden))
		}
		return vis
	}
	return all
}

func (s *factorySection) renderRightPane(selected *core.FactoryLaneItem, events []core.FactoryEvent, innerW, innerH int) []string {
	var lines []string
	if selected != nil {
		lines = append(lines, s.th.Header.Render(s.th.Trunc("Selected: "+san(selected.ID), innerW)))
		lines = append(lines, s.detailLines(*selected, innerW)...)
		lines = append(lines, "")
	}
	lines = append(lines, s.th.Header.Render(s.th.Trunc("Card Stream", innerW)))
	if len(events) == 0 {
		lines = append(lines, s.th.Text(KindMuted, s.th.Trunc("no recent card transitions", innerW)))
	} else {
		arrow := s.th.G("→")
		for _, ev := range events {
			stage := fmt.Sprintf("%s %s %s", san(ev.FromStage), arrow, san(ev.ToStage))
			row := fmt.Sprintf("%s  %s", san(ev.ID), s.th.Text(toneKind(ev.Tone), stage))
			if ev.Host != "" {
				row += "  " + s.th.Text(KindMuted, "@"+san(ev.Host))
			}
			if ev.At != "" {
				row += "  " + s.th.Text(KindMuted, san(ev.At))
			}
			lines = append(lines, s.th.Trunc(row, innerW))
		}
	}
	if innerH > 0 && len(lines) > innerH {
		vis, _, hidden := windowMore(lines, 0, innerH, 0)
		if hidden > 0 {
			vis = append(vis, s.th.moreMarker(hidden))
		}
		return vis
	}
	return lines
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
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = s.th.Trunc(r, w)
	}
	return out
}
