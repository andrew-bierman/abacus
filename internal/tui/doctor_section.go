package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
)

// doctorMsg carries core's typed doctor report; the panel only draws it.
type doctorMsg struct {
	report core.Report
	seq    int // which fetch produced it; only the latest is applied
}

// healthMsg is the header indicator's own cheap read (core.BuildOverview), run at startup and after
// a setup step and on a timer, so the dot is right on every tab without opening Doctor.
type healthMsg struct {
	level core.HealthLevel
	n     int
	seq   int // which read produced it (Model.healthSeq); only the newest is applied
}

var keyDoctor = key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "diagnostics"))

// keyAdvanced shows or hides the built-in components (the tools behind the areas, with versions and paths).
var keyAdvanced = key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "components"))

// keyDoctorClose closes the Diagnostics pane of Settings; the scroll keys are the viewer's.
var keyDoctorClose = key.NewBinding(key.WithKeys("esc", "q", "D"), key.WithHelp("esc", "close"))

// doctorSection is the Diagnostics pane of Settings (not a tab): core.DoctorReport for every detected module. It
// loads each time the panel opens and on `r`, never on a timer, because doctor shells out to each tool.
type doctorSection struct {
	entries  []core.Entry
	demo     bool
	report   core.Report
	loaded   bool
	advanced bool // the built-in components (tools, versions, paths) are shown
	pending  bool // a fetch is in flight: r is ignored until its report arrives
	seq      int
	th       Theme
	geom
	off  int // scroll
	rows int // visible rows at the last draw, for page keys
}

func newDoctorSection(entries []core.Entry) *doctorSection {
	return &doctorSection{entries: entries, demo: isDemo(entries), th: DefaultTheme()}
}

// Bindings are the panel's keys, for the footer.
func (s *doctorSection) Bindings() []key.Binding {
	b := []key.Binding{keyDoctorClose, keySettingsPane, keyAdvanced, keyViewerScroll}
	if !s.demo {
		b = append(b, keyReload)
	}
	return b
}

func (s *doctorSection) Init() tea.Cmd    { return nil }
func (s *doctorSection) Capturing() bool  { return false }
func (s *doctorSection) SetTheme(t Theme) { s.th = t }

func (s *doctorSection) fetch() tea.Cmd {
	s.seq++
	s.pending = true
	seq, entries := s.seq, s.entries
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), doctorTimeout)
		defer cancel()
		return doctorMsg{report: core.DoctorReport(ctx, "", entries), seq: seq}
	}
}

// open starts a visit: every visit re-runs doctor, so what you set up elsewhere shows up here.
func (s *doctorSection) open() tea.Cmd {
	s.off = 0
	if s.demo || s.pending { // a run is already in flight
		return nil
	}
	return s.fetch()
}

func (s *doctorSection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case doctorMsg:
		if m.seq == s.seq { // a report from an older fetch must not overwrite a newer one
			s.report, s.loaded, s.pending = m.report, true, false
		}
	case tea.WindowSizeMsg:
		s.resize(m)
	case tea.KeyMsg:
		return s, s.key(m)
	}
	return s, nil
}

// key scrolls or refreshes; closing is the shell's.
func (s *doctorSection) key(k tea.KeyMsg) tea.Cmd {
	switch {
	case k.Type == tea.KeyUp || k.String() == "k":
		s.off = max(s.off-1, 0)
	case k.Type == tea.KeyDown || k.String() == "j":
		s.off++
	case k.Type == tea.KeyPgUp:
		s.off = max(s.off-max(s.rows-1, 1), 0)
	case k.Type == tea.KeyPgDown:
		s.off += max(s.rows-1, 1)
	case k.Type == tea.KeyHome || k.String() == "g":
		s.off = 0
	case k.Type == tea.KeyEnd || k.String() == "G":
		s.off = 1 << 30
	case key.Matches(k, keyAdvanced):
		s.advanced = !s.advanced
	case key.Matches(k, keyReload) && !s.demo && !s.pending:
		return s.fetch()
	}
	if s.h > 0 { // clamp now, not at the next draw, so one k after hammering j moves
		s.off = max(0, min(s.off, len(s.lines(max(innerW(s.width()), 1)))-max(s.h-panelChromeH, 1)))
	}
	return nil
}

// View draws the panel in the body the shell gave it.
func (s *doctorSection) View() string {
	return strings.Join(s.view(s.width(), s.h), "\n") + "\n"
}

// view draws the panel in a body w wide and h tall (h <= 0: as tall as the content).
func (s *doctorSection) view(w, h int) []string {
	all := s.lines(max(innerW(w), 1))
	rows := 0
	if h > 0 {
		rows = max(h-panelChromeH, 1)
	}
	s.rows = rows
	vis, off := scrollWindow(s.th, all, s.off, rows)
	s.off = off
	return panel(s.th, "Settings - Diagnostics", vis, w, h, true)
}

func checkKind(c core.CheckStatus) Kind {
	switch c.Normalize() {
	case core.StatusOK:
		return KindOK
	case core.StatusFail:
		return KindFail
	case core.StatusSkip:
		return KindSkip
	}
	return KindWarn
}

func stateKindOf(st core.State) Kind {
	switch st {
	case core.Ready:
		return KindOK
	case core.Broken:
		return KindFail
	case core.Incompatible:
		return KindWarn
	}
	return KindSkip
}

func (s *doctorSection) lines(w int) []string {
	th := s.th
	if s.demo {
		width := max(w-panelChromeW, 1)
		body := wrap("You're exploring sample data.", width)
		body = append(body, "")
		body = append(body, wrap("Run abacus doctor outside demo mode to check Tasks, Board, Leases, and Queues.", width)...)
		return panel(th, "Demo mode", body, w, 0, false)
	}
	if !s.loaded {
		return []string{th.Text(KindMuted, s.th.GS("running checks…"))}
	}
	var out []string
	if s.pending {
		out = append(out, th.Text(KindMuted, s.th.GS("running checks…")), "")
	}
	if ov := s.report.Overview; ov != nil {
		out = append(out, s.statusLine(*ov), "")
		out = append(out, s.overviewPanels(*ov, w)...)
	}
	if len(s.report.Modules) == 0 {
		return append(out, th.Text(KindMuted, "nothing to check"))
	}
	for _, m := range s.report.Modules {
		out = append(out, s.modulePanel(m, w)...)
	}
	return out
}

func (s *doctorSection) modulePanel(m core.ModuleReport, w int) []string {
	th := s.th
	iw := max(w-panelChromeW, 1)
	head := th.Badge(stateKindOf(m.Detection.State), string(m.Detection.State))
	if v := san(m.Detection.Version); v != "" && s.advanced {
		head += " " + th.Text(KindMuted, v)
	}
	body := []string{head}
	nameW := 0
	for _, c := range m.Checks {
		nameW = max(nameW, min(lipgloss.Width(san(core.ProductCheckName(c.Name))), 22))
	}
	for _, c := range m.Checks {
		st := c.Status.Normalize()
		prefix := th.Badge(checkKind(st), string(st)) + " " + padTo(s.th.Trunc(san(core.ProductCheckName(c.Name)), nameW), nameW) + "  "
		body = append(body, hang(prefix, th.Text(KindMuted, san(c.Detail)), iw)...)
		if c.Fix != "" {
			body = append(body, hang("    "+th.Text(KindAccent, "fix:")+" ", san(c.Fix), iw)...)
		}
	}
	return panel(th, san(core.ProductTitle(m.ID, m.Name)), body, w, 0, false)
}

// statusLine leads Doctor: ready or needs attention in plain language.
func (s *doctorSection) statusLine(ov core.Overview) string {
	th := s.th
	todo := 0
	for _, l := range ov.Domains {
		if l.Domain != core.DomainBoard && l.State != core.Connected {
			todo++
		}
	}
	todo = max(todo, len(ov.Attention))
	switch {
	case ov.Onboarding:
		return th.Badge(KindAccent, "Finish setup") + " " + th.Text(KindMuted, "nothing is broken; the steps below are not set up yet")
	case ov.Ready && todo == 0:
		return th.Badge(KindOK, "Ready")
	case ov.Ready:
		return th.Badge(KindOK, "Ready") + " " + th.Text(KindMuted, strings.TrimSpace(strings.TrimPrefix(ov.Headline, "Ready")))
	}
	return th.Badge(KindWarn, "Needs attention") + " " + th.Text(KindMuted, fmt.Sprintf("%d to set up, see below", todo))
}

// overviewPanels draws the areas and the tools, side by side from bpWide columns of screen (w is the
// panel's inner width) and stacked below it, each in its own panel.
func (s *doctorSection) overviewPanels(ov core.Overview, w int) []string {
	th := s.th
	lw, rw := w, w
	wide := w+panelChromeW >= bpWide
	if wide {
		lw = (w - 1) / 2
		rw = w - 1 - lw
	}
	areas := s.areaLines(ov, max(lw-panelChromeW, 1))
	if !s.advanced && !componentsNeedALook(ov) { // the tools behind the areas stay out of sight unless they are broken or asked for
		return append(panel(th, "Areas", areas, w, 0, false), s.componentsLine(ov, w)...)
	}
	tools := s.toolLines(ov, max(rw-panelChromeW, 1))
	if !wide {
		return append(panel(th, "Areas", areas, lw, 0, false), panel(th, "Built-in components", tools, rw, 0, false)...)
	}
	rows := max(len(areas), len(tools))
	pad := func(l []string) []string {
		return append(append([]string(nil), l...), make([]string, rows-len(l))...)
	}
	left := panel(th, "Areas", pad(areas), lw, 0, false)
	right := panel(th, "Built-in components", pad(tools), rw, 0, false)
	return sideBySide(left, right)
}

func (s *doctorSection) areaLines(ov core.Overview, iw int) []string {
	th := s.th
	var out []string
	for _, l := range ov.Domains {
		kind := KindMuted
		switch l.State {
		case core.Connected:
			kind = KindOK
		case core.NeedsSetup, core.Degraded:
			kind = KindWarn
		}
		out = append(out, hang(th.Label.Render(padTo(san(l.Title), 7))+" ", th.Text(kind, th.GS(san(tuiLine(l)))), iw)...)
	}
	return out
}

// componentsNeedALook is whether a built-in component has a problem (then its details open by themselves).
func componentsNeedALook(ov core.Overview) bool {
	for _, t := range ov.Tools {
		if t.Note != "" {
			return true
		}
	}
	return len(ov.Bundled.Unusable) > 0 || len(ov.Bundled.Preparing) > 0
}

// componentsLine is the collapsed built-in components: the summary, muted, and how to open the details.
func (s *doctorSection) componentsLine(ov core.Overview, w int) []string {
	th := s.th
	if !ov.Bundled.NeedsLook() { // all ready is not news; the a key still opens the components
		return nil
	}
	var out []string
	for _, l := range wrap(san(ov.Bundled.Line)+" (a: details)", max(w, 1)) {
		out = append(out, th.Text(KindMuted, l))
	}
	return append(out, "")
}

// toolLines is each tool with where it was found and its version; a note wraps under it.
func (s *doctorSection) toolLines(ov core.Overview, iw int) []string {
	th := s.th
	var out []string
	for _, l := range wrap(san(ov.Bundled.Line), iw) {
		out = append(out, th.Text(KindMuted, l))
	}
	for _, t := range ov.Tools {
		where := th.Badge(KindSkip, san(t.Label()))
		if t.Where == "missing" && t.Bundled {
			where = th.Badge(KindWarn, san(t.Label())) // abacus's own copy is the problem, not the user
		}
		switch t.Where {
		case "bundled", string(core.SourceEmbedded):
			where = th.Badge(KindOK, san(t.Label()))
		case "PATH", "override":
			where = th.Badge(KindMuted, san(t.Where))
		case string(core.SourceDemo):
			where = th.Badge(KindAccent, "demo")
		}
		version := san(t.Version)
		if t.Where == string(core.SourceDemo) {
			version = "" // the badge already says it
		}
		out = append(out, s.th.Trunc(th.Label.Render(padTo(san(t.ID), 12))+" "+where+" "+th.Text(KindMuted, version), iw))
		if t.Note != "" {
			out = append(out, hang("  ", th.Text(KindWarn, san(t.Note)), iw)...)
		}
	}
	return out
}

// doctorTimeout is Doctor's own deadline: it runs every tool's doctor, which can take far longer
// than the 8s a single section read gets.
const doctorTimeout = 30 * time.Second

// tuiLine is a domain's one-liner in front-end words: the setup key, not the CLI command.
func tuiLine(l core.DomainLine) string {
	if l.Guide != nil {
		return l.Guide.Message + " — press " + stepKey(l.Guide.Step) + " on the " + l.Title + " tab"
	}
	return l.Line
}

// hang wraps text to w cells with a hanging indent, so a wrapped line stays under its label.
func hang(prefix, text string, w int) []string {
	pw := lipgloss.Width(prefix)
	parts := wrap(text, max(w-pw, 8))
	for i := range parts {
		if i == 0 {
			parts[i] = prefix + parts[i]
		} else {
			parts[i] = strings.Repeat(" ", pw) + parts[i]
		}
	}
	return parts
}
