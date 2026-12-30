package tui

import (
	"context"
	"fmt"
	"io"
	"math"
	"path"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

// The monitor is a btop-style full-screen view of one core.AgentsReport: host vitals, rate-limit
// gauges, a row per agent and the selected agent's detail. It reads through the same Agents feed as
// the tab and `abacus agents`, holds no facts of its own, and starts, drives and stops nothing.

// MonitorThemes are the names `t` cycles and --theme accepts. "auto" follows the terminal, "basic"
// is the 16-color palette, "mono" draws no color. NO_COLOR (or a dumb terminal) makes every one mono.
var MonitorThemes = core.MonitorThemes

const (
	monitorHistory = 60 // CPU samples kept for the sparkline: two minutes at the default interval
	monitorGapH    = 14 // body rows needed before the host strip is drawn
	monitorStackH  = 14 // main rows needed before the detail panel is drawn under the table
)

var (
	keyMonUp     = key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("j/k", "move"))
	keyMonDown   = key.NewBinding(key.WithKeys("down", "j"))
	keyMonTop    = key.NewBinding(key.WithKeys("g", "home"))
	keyMonBottom = key.NewBinding(key.WithKeys("G", "end"))
	keyMonTheme  = key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "theme"))
	keyMonQuit   = key.NewBinding(key.WithKeys("q", "esc", "ctrl+c"), key.WithHelp("q", "quit"))
)

// monitorTheme builds a theme by name. Anything but "auto" is forced onto its own renderer, and a
// terminal without color stays without color whatever the name.
func monitorTheme(name string) Theme {
	if name == "auto" || name == "" {
		return DefaultTheme()
	}
	profile := termenv.Ascii
	if name == "basic" && lipgloss.DefaultRenderer().ColorProfile() != termenv.Ascii {
		profile = termenv.ANSI
	}
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(profile)
	r.SetHasDarkBackground(lipgloss.DefaultRenderer().HasDarkBackground())
	return NewTheme(r)
}

type monitorMsg struct{ rep core.AgentsReport }
type monitorTickMsg struct{ gen int } // gen: which timer (0: not said)

type monitorModel struct {
	read     func(context.Context) core.AgentsReport
	interval time.Duration
	now      func() time.Time

	themeIdx int
	th       Theme

	rep    core.AgentsReport
	loaded bool
	busy   bool
	gen    int // the newest timer: r starts a read, and so a timer, while an older one still runs
	// notice is why the frame on screen is older than the last refresh: a refresh that came back
	// unusable must not replace a live machine with an empty screen.
	notice string
	readAt time.Time
	cpu    []float64
	sel    int
	selID  string
	top    int
	w, h   int
}

func newMonitorModel(read func(context.Context) core.AgentsReport, interval time.Duration, theme string, now func() time.Time) *monitorModel {
	m := &monitorModel{read: read, interval: interval, now: now}
	for i, n := range MonitorThemes {
		if n == theme {
			m.themeIdx = i
		}
	}
	m.th = monitorTheme(MonitorThemes[m.themeIdx])
	return m
}

func (m *monitorModel) Init() tea.Cmd { return m.fetch() }

func (m *monitorModel) fetch() tea.Cmd {
	m.busy = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*fetchTimeout)
		defer cancel()
		return monitorMsg{m.read(ctx)}
	}
}

func (m *monitorModel) tick() tea.Cmd {
	m.gen++
	gen := m.gen
	return tea.Tick(m.interval, func(time.Time) tea.Msg { return monitorTickMsg{gen: gen} })
}

func (m *monitorModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case monitorMsg:
		m.busy = false
		m.accept(msg.rep)
		return m, m.tick() // the next read is scheduled when this one ends, so reads never overlap
	case monitorTickMsg:
		if msg.gen != 0 && msg.gen != m.gen {
			return m, nil
		}
		if m.busy {
			return m, m.tick()
		}
		return m, m.fetch()
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.KeyMsg:
		if isBurst(msg) { // nothing here asks a question or takes text: each letter is its key
			var cmds []tea.Cmd
			for _, r := range msg.Runes {
				one := runeOf(r)
				_, c := m.Update(one)
				if cmds = append(cmds, c); key.Matches(one, keyMonQuit) {
					break
				}
			}
			return m, tea.Batch(cmds...)
		}
		switch {
		case key.Matches(msg, keyMonQuit):
			return m, tea.Quit
		case key.Matches(msg, keyMonUp):
			m.move(m.sel - 1)
		case key.Matches(msg, keyMonDown):
			m.move(m.sel + 1)
		case key.Matches(msg, keyMonTop):
			m.move(0)
		case key.Matches(msg, keyMonBottom):
			m.move(len(m.rep.Agents) - 1)
		case msg.Type == tea.KeyPgUp:
			m.move(m.sel - max(m.h/2, 1))
		case msg.Type == tea.KeyPgDown:
			m.move(m.sel + max(m.h/2, 1))
		case key.Matches(msg, keyMonTheme):
			m.themeIdx = (m.themeIdx + 1) % len(MonitorThemes)
			m.th = monitorTheme(MonitorThemes[m.themeIdx])
		case key.Matches(msg, keyReload):
			if !m.busy {
				return m, m.fetch()
			}
		}
	}
	return m, nil
}

// accept takes a finished read. A usable one replaces the frame; an unusable one after a good frame
// keeps the frame and says why.
func (m *monitorModel) accept(r core.AgentsReport) {
	if m.loaded && unusableAgents(r) {
		m.notice = "refresh failed: " + orDefault(r.Reason, r.State.Label())
		return
	}
	m.rep, m.loaded, m.notice, m.readAt = r, true, "", m.now()
	if h := r.Host; h != nil && h.CPUPercent != nil {
		if len(m.cpu) < monitorHistory {
			m.cpu = append(m.cpu, *h.CPUPercent)
		} else {
			copy(m.cpu, m.cpu[1:])
			m.cpu[monitorHistory-1] = *h.CPUPercent
		}
	}
	// keep the cursor on the same agent when a refresh reorders the list
	for i, a := range r.Agents {
		if a.ID == m.selID {
			m.sel = i
			return
		}
	}
	m.move(m.sel)
}

func unusableAgents(r core.AgentsReport) bool {
	return r.State == core.NotConnected || (r.State == core.Degraded && len(r.Agents) == 0)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (m *monitorModel) move(i int) {
	m.sel = max(0, min(i, len(m.rep.Agents)-1))
	m.selID = ""
	if m.sel < len(m.rep.Agents) {
		m.selID = m.rep.Agents[m.sel].ID
	}
}

func (m *monitorModel) View() string {
	if !m.loaded {
		return m.th.Text(KindMuted, m.th.GS(brand.Name+" monitor  reading the machine…"))
	}
	v := monitorView{th: m.th, theme: MonitorThemes[m.themeIdx], rep: m.rep, now: m.now(), readAt: m.readAt,
		cpu: m.cpu, sel: m.sel, top: &m.top, notice: m.notice, w: m.w, h: m.h}
	return v.render()
}

// RunMonitor starts the full-screen monitor on the alternate screen.
func RunMonitor(entries []core.Entry, interval time.Duration, theme string) error {
	if !validMonitorTheme(theme) {
		return fmt.Errorf("unknown theme %q (%s)", theme, strings.Join(MonitorThemes, ", "))
	}
	probeBackground()
	demo := isDemo(entries)
	m := newMonitorModel(func(ctx context.Context) core.AgentsReport {
		r := core.ReadAgents(ctx, entries)
		if demo {
			r.Source = "demo"
		}
		return r
	}, interval, theme, time.Now)
	return runWithStatus(m, tea.WithAltScreen())
}

// programStatus is what the Rex tab header shows: blocked when an agent waits for a person, working
// while a read is in flight, otherwise idle.
func (m *monitorModel) programStatus() progStatus {
	switch n := m.rep.Counts()[core.AgentWaiting]; {
	case n > 0:
		return progStatus{"blocked", "question", fmt.Sprintf("%d waiting for you", n)}
	case m.busy:
		return progStatus{state: "working", msg: "Refreshing"}
	}
	return progStatus{state: "idle"}
}

func validMonitorTheme(name string) bool {
	for _, n := range MonitorThemes {
		if n == name {
			return true
		}
	}
	return name == ""
}

// MonitorSnapshot is the frame as plain text for `monitor --once`: the same layout at w x h with no
// color, the first agent selected.
func MonitorSnapshot(r core.AgentsReport, w, h int, now time.Time) string {
	v := monitorView{th: monitorTheme("mono"), theme: "mono", rep: r, now: now, readAt: now, w: w, h: h, top: new(int)}
	return v.render()
}

// monitorView is everything one frame is drawn from, so a test can draw any state without a program.
type monitorView struct {
	th     Theme
	theme  string
	rep    core.AgentsReport
	now    time.Time
	readAt time.Time
	cpu    []float64
	sel    int
	top    *int // first table row shown, kept between frames so the list scrolls only at its edge
	notice string
	w, h   int
}

func (v monitorView) render() string {
	w, h := v.w, v.h
	if w <= 0 {
		w = defaultWidth
	}
	if h <= 0 {
		h = 30
	}
	th := v.th
	if tooSmall(w, h) {
		return v.th.Trunc(th.Text(KindMuted, fmt.Sprintf("terminal too small: %dx%d needs %dx%d", w, h, bpMin, hMin)), w)
	}
	head := v.header(w)
	foot := v.footer(w)
	body := h - len(head) - 1
	var lines []string
	lines = append(lines, head...)
	r := v.rep
	switch {
	case r.State == core.NotConnected:
		lines = append(lines, notConnectedBox(th, "Agents", r.Reason, r.HowToConnect, w, body)...)
	case r.State == core.Degraded && len(r.Agents) == 0:
		lines = append(lines, box(th, "Agents", unavailableBody(th, r.Reason, innerW(w)), w, body)...)
	default:
		lines = append(lines, v.main(w, body)...)
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines[:min(len(lines), h-1)], foot)
	return strings.Join(lines, "\n") // no trailing newline: a full-height frame must not scroll the screen
}

func (v monitorView) header(w int) []string {
	th, r := v.th, v.rep
	line := th.Title.Render(brand.Name+" monitor") + "  " + th.Text(KindMuted, san(r.Summarize()))
	if r.State != core.Connected && r.State != "" {
		line = th.Title.Render(brand.Name+" monitor") + "  " + th.Badge(KindWarn, r.State.Label())
	}
	if r.Source != "" {
		line += th.Text(KindMuted, " ("+san(r.Source)+")")
	}
	if r.TokenRate != nil {
		line += "  " + th.Text(KindAccent, fmt.Sprintf("%s tok/s", tokenText(int64(*r.TokenRate))))
	}
	out := []string{v.th.Trunc(line, w)}
	if v.notice != "" {
		out = append(out, v.th.Trunc(th.Text(KindWarn, san(v.notice)), w))
	}
	if v.h >= hSummary || v.h == 0 {
		if len(r.Notes) > 0 {
			n := "note: " + san(r.Notes[0])
			if len(r.Notes) > 1 {
				n += fmt.Sprintf(" (+%d more)", len(r.Notes)-1)
			}
			out = append(out, v.th.Trunc(th.Text(KindMuted, n), w))
		}
	}
	return out
}

func (v monitorView) footer(w int) string {
	theme := keyMonTheme
	theme.SetHelp("t", "theme ("+v.theme+")")
	out := shortHelp(newHelp(v.th), []key.Binding{keyMonUp, keyReload, theme, keyMonQuit}, w)
	if !v.readAt.IsZero() {
		age := max(0, v.now.Sub(v.readAt))
		read := "read " + shortDuration(age) + " ago"
		if age < time.Minute {
			read = fmt.Sprintf("read %ds ago", int(age.Seconds()))
		}
		if tail := v.th.GS(" · ") + read; lipgloss.Width(out)+lipgloss.Width(tail) <= w {
			out += v.th.Text(KindMuted, tail)
		}
	}
	return v.th.Trunc(out, w)
}

// main is the body under the header: the host strip, the rate limits, then the agent table with the
// selected agent's detail beside it (wide) or under it (when there is room).
func (v monitorView) main(w, h int) []string {
	var out []string
	if h >= monitorGapH {
		out = append(out, panel(v.th, "Host", v.hostLines(innerW(w)), w, 3, false)...)
	}
	rest := h - len(out)
	if lim := v.limitLines(); len(lim) > 0 && rest >= 16 {
		lim = lim[:min(len(lim), 3)]
		out = append(out, panel(v.th, "Limits", lim, w, len(lim)+panelChromeH, false)...)
	}
	rest = h - len(out)
	switch {
	case w >= bpWide:
		lw := w * 3 / 5
		left := v.tablePanel(lw, rest)
		right := fixedPanel(v.th, "Agent", v.detailLines(innerW(w-lw)), w-lw, rest)
		out = append(out, zip(left, right)...)
	case rest >= monitorStackH:
		th := max(6, min(len(v.rep.Agents)+3, rest-8))
		out = append(out, v.tablePanel(w, th)...)
		out = append(out, fixedPanel(v.th, "Agent", v.detailLines(innerW(w)), w, rest-th)...)
	default:
		out = append(out, v.tablePanel(w, rest)...)
	}
	return out
}

// zip sets two panels of one height side by side.
func zip(l, r []string) []string {
	out := make([]string, max(len(l), len(r)))
	for i := range out {
		if i < len(l) {
			out[i] = l[i]
		}
		if i < len(r) {
			out[i] += r[i]
		}
	}
	return out
}

// hostLines is the one-row host strip. Each part is shown only when the report has it; parts that
// do not fit are dropped from the right.
func (v monitorView) hostLines(iw int) []string {
	th, hv := v.th, v.rep.Host
	if hv == nil {
		return []string{th.Text(KindMuted, "no host reading")}
	}
	var parts []string
	if p := hv.CPUPercent; p != nil {
		s := th.Label.Render("CPU ") + gauge(th, p, 8) + fmt.Sprintf(" %3.0f%%", *p)
		if len(v.cpu) > 1 && iw >= bpCompact {
			s += " " + th.Text(KindAccent, th.GS(percentSpark(v.cpu, 16)))
		}
		parts = append(parts, s)
	}
	if hv.MemTotal != nil && hv.MemUsed != nil {
		pct := float64(*hv.MemUsed) / float64(*hv.MemTotal) * 100
		parts = append(parts, th.Label.Render("MEM ")+gauge(th, &pct, 8)+fmt.Sprintf(" %3.0f%% %s/%s", pct, byteText(*hv.MemUsed), byteText(*hv.MemTotal)))
	}
	if len(hv.Load) == 3 {
		parts = append(parts, th.Label.Render("LOAD ")+fmt.Sprintf("%.2f %.2f %.2f", hv.Load[0], hv.Load[1], hv.Load[2]))
	}
	if len(parts) == 0 {
		return []string{th.Text(KindMuted, "no host reading")}
	}
	line := parts[0]
	for _, p := range parts[1:] {
		if lipgloss.Width(line+"   "+p) > iw {
			break
		}
		line += "   " + p
	}
	return []string{v.th.Trunc(line, iw)}
}

// percentSpark draws 0..100 samples on an absolute scale, so a quiet machine looks quiet.
func percentSpark(pts []float64, w int) string {
	if len(pts) > w {
		pts = pts[len(pts)-w:]
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	out := make([]rune, len(pts))
	for i, p := range pts {
		if math.IsNaN(p) {
			p = 0
		}
		out[i] = blocks[max(0, min(len(blocks)-1, int(math.Max(0, math.Min(100, p))/100*float64(len(blocks)-1)+0.5)))]
	}
	return string(out)
}

// byteText is a byte count in binary units: 512M, 9.8G.
func byteText(n int64) string {
	switch {
	case n >= 1<<30:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/(1<<30)), ".0") + "G"
	case n >= 1<<20:
		return fmt.Sprintf("%dM", n>>20)
	}
	return fmt.Sprintf("%dK", n>>10)
}

func (v monitorView) limitLines() []string {
	th, r := v.th, v.rep
	var out []string
	for _, l := range r.RateLimits {
		parts := []string{th.Header.Render(quotaTitle(l))}
		if badge := quotaWarnBadge(th, l); badge != "" {
			parts = append(parts, badge)
		}
		if l.FiveHourPct != nil {
			parts = append(parts, v.limitPart(core.WindowLabel(l.ShortWindowMinutes, "5h"), l.FiveHourPct, l.FiveHourResets, l.Stale))
		}
		if l.SevenDayPct != nil {
			parts = append(parts, v.limitPart(core.WindowLabel(l.LongWindowMinutes, "7d"), l.SevenDayPct, l.SevenDayResets, l.Stale))
		}
		if len(parts) > 1 {
			if l.Stale {
				parts = append(parts, th.Text(KindMuted, "stale"))
			}
			out = append(out, strings.Join(parts, "  "))
		}
	}
	if n := len(r.OrphanPorts); n > 0 {
		out = append(out, th.Text(KindWarn, fmt.Sprintf("%s still open after their agent ended: %s", core.Plural(n, "port"), orphanList(r.OrphanPorts))))
	}
	return out
}

// limitPart is one window: label, gauge, share and, while fresh, the time to reset. A stale read is
// dim and has no countdown, since the window may have rolled over.
func (v monitorView) limitPart(label string, pct *float64, resets string, stale bool) string {
	if stale {
		return v.th.Text(KindMuted, label+" "+plainGauge(v.th, pct, quotaBarWidth)+" "+pctText(pct))
	}
	out := label + " " + quotaGauge(v.th, pct, quotaBarWidth) + " " + pctText(pct)
	if t, err := time.Parse(time.RFC3339, resets); err == nil {
		if d := t.Sub(v.now); d > 0 {
			out += " " + v.th.G("↻") + shortDuration(d)
		}
	}
	return out
}

// monitorCols: state, agent, where, task (flexible), age, context, turns, procs. A higher prio drops first.
var monitorCols = table{cols: []column{
	{min: 10, max: 10, prio: 0},
	{min: 11, max: 11, prio: 1},
	{min: 10, max: 24, prio: 0},
	{min: 10, prio: 5},
	{min: 4, max: 4, prio: 1, right: true},
	{min: 9, max: 9, prio: 2},
	{min: 8, max: 12, prio: 3},
	{min: 6, max: 14, prio: 4},
}, gap: 2}

var monitorHead = []string{"state", "agent", "where", "task", "age", "context", "turns", "ports"}

func (v monitorView) tablePanel(w, h int) []string {
	th := v.th
	iw := innerW(w)
	agents := v.rep.Agents
	title := fmt.Sprintf("Agents %d", len(agents))
	if len(agents) == 0 {
		return fixedPanel(th, title, wrap(th.Text(KindMuted, v.th.GS("no agents detected — start a local coding agent")), iw), w, h, true)
	}
	rows := max(h-panelChromeH-1, 1)
	top := 0
	if v.top != nil {
		top = *v.top
	}
	if v.sel < top {
		top = v.sel
	}
	if v.sel >= top+rows {
		top = v.sel - rows + 1
	}
	top = max(0, min(top, max(len(agents)-rows, 0)))
	if v.top != nil {
		*v.top = top
	}

	// Measure column widths up to each column's effective cap without allocating cell strings,
	// then format ONLY the visible viewport rows [top, top+rows).
	widest := monitorMeasureWidths(agents, v.now)
	widths := monitorCols.fitWidest(max(iw-2, 1), widest[:])
	end := min(top+rows, len(agents))
	body := make([]string, 0, 1+(end-top))
	body = append(body, th.Text(KindMuted, "  "+monitorCols.rowT(th, widths, monitorHead)))
	var cells [8]string
	for i := top; i < end; i++ {
		a := agents[i]
		st := string(a.State)
		if a.Guess() {
			st += "~"
		}
		turns := th.GS(spark(a.TurnTokens, 12))
		selected := i == v.sel
		if selected {
			cells = [8]string{
				th.G(agentGlyph(a.State)) + " " + st,
				san(a.Title()),
				orDash(agentWhere(a)),
				orDash(a.Task),
				orDash(a.Age(v.now)),
				plainGauge(th, a.ContextPct, 4) + " " + padTo(pctText(a.ContextPct), 3),
				turns,
				orDash(procText(a)),
			}
			body = append(body, th.Selected.Render(padTo(th.Trunc(th.GS("▸ ")+monitorCols.rowT(th, widths, cells[:]), iw), iw)))
		} else {
			kind := toneKind(a.State.Tone())
			cells = [8]string{
				th.Text(kind, th.G(agentGlyph(a.State))) + " " + th.Text(kind, st),
				san(a.Title()),
				orDash(agentWhere(a)),
				orDash(a.Task),
				orDash(a.Age(v.now)),
				gauge(th, a.ContextPct, 4) + " " + padTo(pctText(a.ContextPct), 3),
				th.Text(KindAccent, turns),
				orDash(procText(a)),
			}
			body = append(body, "  "+monitorCols.rowT(th, widths, cells[:]))
		}
	}
	return fixedPanel(th, title, body, w, h, true)
}

// fixedPanel is panel padded to exactly h rows, so two panels set side by side stay level.
func fixedPanel(th Theme, title string, body []string, w, h int, focused ...bool) []string {
	for len(body) < h-panelChromeH {
		body = append(body, "")
	}
	return panel(th, title, body, w, h, len(focused) > 0 && focused[0])
}

func monitorMeasureWidths(agents []core.Agent, now time.Time) [8]int {
	var widest [8]int
	for i, h := range monitorHead {
		widest[i] = len(h)
	}
	// Effective cap per column for fitWidest: max when bounded, min when unbounded.
	caps := [8]int{10, 11, 24, 10, 4, 9, 12, 14}
	done := 0
	for i := range widest {
		if widest[i] >= caps[i] {
			done++
		}
	}
	for idx := range agents {
		if done == len(widest) {
			break
		}
		a := &agents[idx]
		if widest[0] < caps[0] {
			w := 2 + len(a.State)
			if a.Guess() {
				w++
			}
			if w > widest[0] {
				widest[0] = min(w, caps[0])
				if widest[0] >= caps[0] {
					done++
				}
			}
		}
		if widest[1] < caps[1] {
			if w := sanWidth(a.Title()); w > widest[1] {
				widest[1] = min(w, caps[1])
				if widest[1] >= caps[1] {
					done++
				}
			}
		}
		if widest[2] < caps[2] {
			if w := monitorWhereWidth(*a); w > widest[2] {
				widest[2] = min(w, caps[2])
				if widest[2] >= caps[2] {
					done++
				}
			}
		}
		if widest[3] < caps[3] {
			w := 1
			if a.Task != "" {
				w = sanWidth(a.Task)
			}
			if w > widest[3] {
				widest[3] = min(w, caps[3])
				if widest[3] >= caps[3] {
					done++
				}
			}
		}
		if widest[4] < caps[4] {
			if w := monitorAgeWidth(a.LastActivity, now); w > widest[4] {
				widest[4] = min(w, caps[4])
				if widest[4] >= caps[4] {
					done++
				}
			}
		}
		if widest[5] < caps[5] {
			w := 8
			if a.ContextPct != nil && (*a.ContextPct >= 99.5 || *a.ContextPct <= -9.5) {
				w = 9
			}
			if w > widest[5] {
				widest[5] = min(w, caps[5])
				if widest[5] >= caps[5] {
					done++
				}
			}
		}
		if widest[6] < caps[6] {
			if w := min(len(a.TurnTokens), 12); w > widest[6] {
				widest[6] = min(w, caps[6])
				if widest[6] >= caps[6] {
					done++
				}
			}
		}
		if widest[7] < caps[7] {
			if w := monitorProcWidth(*a); w > widest[7] {
				widest[7] = min(w, caps[7])
				if widest[7] >= caps[7] {
					done++
				}
			}
		}
	}
	return widest
}

func sanWidth(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] > '~' {
			return cellWidth(san(s))
		}
	}
	return len(s)
}

func monitorWhereWidth(a core.Agent) int {
	if a.Repo != "" || a.Branch != "" {
		w := sanWidth(a.Repo)
		if a.Branch != "" {
			w += 1 + sanWidth(a.Branch)
		}
		return w
	}
	if a.Cwd != "" {
		return sanWidth(path.Base(a.Cwd))
	}
	return 1
}

func monitorAgeWidth(lastActivity string, now time.Time) int {
	if lastActivity == "" {
		return 1
	}
	t, err := time.Parse(time.RFC3339, lastActivity)
	if err != nil || t.IsZero() {
		return 1
	}
	d := now.Sub(t)
	switch {
	case d < 0:
		return 2
	case d < time.Minute:
		return intDigits(int(d.Seconds())) + 1
	case d < time.Hour:
		return intDigits(int(d.Minutes())) + 1
	case d < 48*time.Hour:
		return intDigits(int(d.Hours())) + 1
	}
	return intDigits(int(d.Hours()/24)) + 1
}

func monitorProcWidth(a core.Agent) int {
	if len(a.Ports) == 0 && len(a.Children) == 0 {
		return 1
	}
	w := 0
	if len(a.Ports) > 0 {
		w++ // ":"
		for i, p := range a.Ports {
			if i > 0 {
				w++ // ","
			}
			w += intDigits(p.Port)
		}
	}
	if n := len(a.Children); n > 0 {
		if w > 0 {
			w++ // " "
		}
		w += intDigits(n) + len(" proc")
	}
	return w
}

func intDigits(n int) int {
	if n < 0 {
		return 1 + intDigits(-n)
	}
	d := 1
	for n >= 10 {
		n /= 10
		d++
	}
	return d
}

// procText is the ports and child processes an agent holds: ":5173,3000 2 proc".
func procText(a core.Agent) string {
	var parts []string
	if len(a.Ports) > 0 {
		ps := make([]string, 0, len(a.Ports))
		for _, p := range a.Ports {
			ps = append(ps, fmt.Sprint(p.Port))
		}
		parts = append(parts, ":"+strings.Join(ps, ","))
	}
	if n := len(a.Children); n > 0 {
		parts = append(parts, fmt.Sprintf("%d proc", n))
	}
	return strings.Join(parts, " ")
}

func (v monitorView) detailLines(iw int) []string {
	th := v.th
	if v.sel < 0 || v.sel >= len(v.rep.Agents) {
		return []string{th.Text(KindMuted, "select an agent")}
	}
	a := v.rep.Agents[v.sel]
	field := func(label, s string) string { return th.Label.Render(padTo(label, 9)) + orDash(s) }
	out := []string{th.Header.Render(san(a.Title())) + " " + th.Badge(toneKind(a.State.Tone()), string(a.State))}
	if a.Task != "" {
		out = append(out, field("task", wrap(san(a.Task), max(iw-9, 8))[0]))
	}
	out = append(out, field("where", agentWhere(a)), field("agent", strings.TrimSpace(a.Model+pidText(a))), field("seen", agoText(a.Age(v.now))))
	if g := a.Git; g != nil {
		out = append(out, field("changes", fmt.Sprintf("%d added  %d modified", g.Added, g.Modified)))
	}
	tail := " " + pctText(a.ContextPct)
	if a.ContextTokens != nil && a.ContextWindow != nil {
		tail += "  " + tokenText(*a.ContextTokens) + "/" + tokenText(*a.ContextWindow)
	}
	out = append(out, v.th.Trunc(th.Label.Render(padTo("context", 9))+gauge(th, a.ContextPct, max(4, min(12, iw-9-len(tail))))+tail, iw))
	if n := len(a.TurnTokens); n >= 2 {
		peak := slicePeak(a.TurnTokens)
		note := fmt.Sprintf("  last %s  peak %s", tokenText(a.TurnTokens[n-1]), tokenText(peak))
		out = append(out, v.th.Trunc(th.Label.Render(padTo("turns", 9))+th.Text(KindAccent, th.GS(spark(a.TurnTokens, max(4, min(30, iw-9-len(note))))))+th.Text(KindMuted, note), iw))
	}
	if a.Term != nil && a.Term.Command != "" {
		out = append(out, th.Label.Render(padTo("go there", 9))+th.Text(KindAccent, san(a.Term.Command)))
	}
	for _, c := range a.Children {
		mem := ""
		if c.MemKB != nil {
			mem = fmt.Sprintf("  %d MB", *c.MemKB/1024)
		}
		out = append(out, v.th.Trunc(th.Label.Render(padTo("proc", 9))+san(c.Command)+th.Text(KindMuted, mem), iw))
	}
	for _, p := range a.Ports {
		out = append(out, v.th.Trunc(th.Label.Render(padTo("port", 9))+fmt.Sprintf("%d  %s", p.Port, san(p.Command)), iw))
	}
	for _, s := range a.Subs {
		out = append(out, v.th.Trunc(th.Label.Render(padTo("sub", 9))+san(s.Name)+"  "+th.Text(KindMuted, san(s.State)), iw))
	}
	return out
}

func pidText(a core.Agent) string {
	if a.PID > 0 {
		return fmt.Sprintf("  pid %d", a.PID)
	}
	return ""
}

func slicePeak(p []int64) int64 {
	var m int64
	for _, v := range p {
		m = max(m, v)
	}
	return m
}
