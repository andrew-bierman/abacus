package tui

import (
	"context"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

// refresher is implemented by sections that can reload right now (after a setup step).
type refresher interface{ refresh() tea.Cmd }

const (
	guideEvery   = 5 * time.Second
	setupTimeout = 90 * time.Second // bd init creates a repository and a database
)

type guideMsg struct {
	domain  core.DomainID
	g       *core.Guide
	blocked error
	session uint64
	seq     int // which probe answers (0: not said)
}
type guideTickMsg struct {
	domain  core.DomainID
	gen     int
	session uint64
}
type setupAppliedMsg struct {
	domain  core.DomainID
	msg     string
	err     error
	session uint64
}

type guidedMode int

const (
	guidedList guidedMode = iota
	guidedConfirm
	guidedBusy
)

// guidedSection fronts a domain section. While the domain needs setup it shows the one guided
// line instead of the section, and the setup key opens a confirm screen with the exact command.
// Nothing runs until y on that screen; the step then goes through core.Setup (confirmed,
// single use, audited). Once nothing is needed it is transparent.
type guidedSection struct {
	domain core.DomainID
	inner  section
	setup  *core.Setup

	guide   *core.Guide
	blocked error
	active  bool // this tab is the visible one: only then is the (possibly slow) probe asked
	gen     int
	session uint64
	seq     int  // the newest probe asked for; an answer of an older one is dropped
	probing bool // that probe has not answered: the timer starts no other
	mode    guidedMode
	plan    core.SetupPlan
	notice  string
	tickFn  func() tea.Cmd // injectable so tests never sleep
	th      Theme
	geom
}

// stepKey is the key that starts a setup step; keys are a front-end choice, not data.
func stepKey(step core.StepID) string {
	switch step {
	case core.StepWorkspace:
		return "i"
	case core.StepRepair:
		return "r"
	}
	return "s"
}

// guideLine is the one guided sentence: "<message> — press <key> to <action>".
func guideLine(g core.Guide) string {
	return g.Message + " — press " + stepKey(g.Step) + " to " + g.Action
}

func newGuidedSection(d core.DomainID, inner section, setup *core.Setup) *guidedSection {
	s := &guidedSection{domain: d, inner: inner, setup: setup, th: DefaultTheme()}
	s.tickFn = s.tick
	return s
}

func (s *guidedSection) SetTheme(t Theme) { s.th = t; s.inner.SetTheme(t) }

// setSession tags the guard and the section behind it with the cockpit session they belong to.
func (s *guidedSection) setSession(id uint64) {
	s.session = id
	if set, ok := s.inner.(sessionSetter); ok {
		set.setSession(id)
	}
}

// setGen starts the guard's timer and the section behind it at gen.
func (s *guidedSection) setGen(gen int) {
	s.gen, s.seq = gen, gen
	if g, ok := s.inner.(genSetter); ok {
		g.setGen(gen)
	}
}

func (s *guidedSection) Capturing() bool {
	return s.mode != guidedList || (s.guide == nil && s.inner.Capturing())
}

func (s *guidedSection) setupKey() key.Binding {
	k := "s"
	if s.guide != nil {
		k = stepKey(s.guide.Step)
	}
	return key.NewBinding(key.WithKeys(k), key.WithHelp(k, "set up"))
}

func (s *guidedSection) Bindings() []key.Binding {
	switch {
	case s.mode == guidedConfirm:
		if !s.confirmWhole() {
			return []key.Binding{keyNo}
		}
		return []key.Binding{keyYes, keyNo}
	case s.mode == guidedBusy:
		return nil
	case s.guide != nil:
		if s.blocked != nil {
			return nil
		}
		return []key.Binding{s.setupKey()}
	}
	return s.inner.Bindings()
}

func (s *guidedSection) probe() tea.Cmd {
	s.seq++
	s.probing = true
	d, session, setup, seq := s.domain, s.session, s.setup, s.seq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		g := setup.Guide(ctx, d)
		var blocked error
		if g != nil && g.Step == core.StepQueues {
			_, blocked = setup.Plan(g.Step)
		}
		return guideMsg{domain: d, g: g, blocked: blocked, session: session, seq: seq}
	}
}

func (s *guidedSection) tick() tea.Cmd {
	d, gen, session := s.domain, s.gen, s.session
	return tea.Tick(guideEvery, func(time.Time) tea.Msg {
		return guideTickMsg{domain: d, gen: gen, session: session}
	})
}

// Init loads the inner section but does not probe: a hidden tab never runs a probe (the Queues
// one shells out to lambe doctor). The probe runs when the tab is first shown.
func (s *guidedSection) Init() tea.Cmd { return tea.Batch(s.inner.Init(), s.tickFn()) }

// activate runs when the tab becomes the visible one: probe now, and forward lazy loading.
func (s *guidedSection) activate() tea.Cmd {
	s.active = true
	cmds := []tea.Cmd{s.probe()}
	if a, ok := s.inner.(activator); ok {
		cmds = append(cmds, a.activate())
	}
	return tea.Batch(cmds...)
}

// deactivate runs when another tab is shown.
func (s *guidedSection) deactivate() {
	s.active = false
	if d, ok := s.inner.(deactivator); ok { // it polls too, and slower while nobody sees it
		d.deactivate()
	}
}

func (s *guidedSection) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case guideMsg:
		if m.session != 0 && m.session != s.session {
			return s, nil
		}
		if m.domain == s.domain && (m.seq == 0 || m.seq == s.seq) {
			s.guide, s.blocked, s.probing = m.g, m.blocked, false
		}
		return s, nil
	case guideTickMsg:
		if m.gen != s.gen || (m.session != 0 && m.session != s.session) {
			return s, nil
		}
		if m.domain == s.domain {
			if !s.active || s.probing {
				return s, s.tickFn()
			}
			return s, tea.Batch(s.probe(), s.tickFn())
		}
		return s, nil
	case setupAppliedMsg:
		if m.session != 0 && m.session != s.session {
			return s, nil
		}
		if m.domain != s.domain {
			return s, nil
		}
		s.mode = guidedList
		if m.err != nil {
			s.notice = core.DescribeWriteError(m.err)
			return s, s.probe()
		}
		s.notice, s.guide = m.msg, nil
		cmds := []tea.Cmd{s.probe()}
		if r, ok := s.inner.(refresher); ok {
			cmds = append(cmds, r.refresh())
		}
		return s, tea.Batch(cmds...)
	case tea.WindowSizeMsg:
		s.resize(m)
	case tea.KeyMsg:
		return s.key(m)
	}
	_, c := s.inner.Update(msg)
	return s, c
}

func (s *guidedSection) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch s.mode {
	case guidedConfirm:
		switch {
		case key.Matches(k, keyYes):
			if !s.confirmWhole() { // a clipped plan is not what was reviewed: y waits for room
				return s, nil
			}
			s.mode = guidedBusy
			return s, s.apply(s.plan.Confirm())
		case key.Matches(k, keyNo):
			s.mode, s.notice = guidedList, "cancelled: nothing was changed"
		}
		return s, nil
	case guidedBusy:
		return s, nil
	}
	if s.guide != nil {
		s.notice = ""
		if key.Matches(k, s.setupKey()) {
			p, err := s.setup.Plan(s.guide.Step)
			if err != nil {
				s.notice = core.Sanitize(err.Error())
				return s, nil
			}
			s.plan, s.mode = p, guidedConfirm
		}
		return s, nil // the section behind the guide is not interactive until it is set up
	}
	s.notice = ""
	_, c := s.inner.Update(k)
	return s, c
}

// confirmWhole is whether the confirm screen shows the whole plan and exact command at this size.
func (s *guidedSection) confirmWhole() bool {
	return confirmFits(s.th, "", s.plan.Lines, s.plan.Argv, s.width(), s.h)
}

func (s *guidedSection) apply(p core.SetupPlan) tea.Cmd {
	d, session, setup := s.domain, s.session, s.setup
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
		defer cancel()
		msg, err := setup.Apply(ctx, p)
		return setupAppliedMsg{domain: d, msg: msg, err: err, session: session}
	}
}

// panelLines is the screen while a setup step is being confirmed or applied, or while the domain
// still needs one: one framed panel either way.
func (s *guidedSection) panelLines() []string {
	th, w := s.th, s.width()
	inner := innerW(w)
	switch s.mode {
	case guidedConfirm, guidedBusy:
		title := "Confirm this setup step"
		if s.mode == guidedBusy {
			title = "Applying this setup step"
		}
		return reviewBox(th, title, confirmBody(th, "", s.plan.Lines, s.plan.Argv, s.mode == guidedBusy, inner), w, s.h)
	}
	g := s.guide
	body := []string{th.Badge(KindWarn, "needs setup"), ""}
	if s.blocked != nil {
		body = append(body, wrap(san(g.Message), inner)...)
		body = append(body, "")
		body = append(body, wrap(th.Text(KindAccent, san(s.blocked.Error())), inner)...)
	} else {
		body = append(body, wrap(th.Text(KindAccent, th.GS(san(guideLine(*g)))), inner)...)
	}
	if s.blocked == nil && g.Detail != "" {
		body = append(body, "")
		body = append(body, wrap(th.Text(KindMuted, san(g.Detail)), inner)...)
	}
	if s.notice != "" {
		body = append(body, "")
		body = append(body, wrap(th.Text(KindWarn, san(s.notice)), inner)...)
	}
	return box(th, san(g.Domain.Title()), body, w, s.h)
}

func (s *guidedSection) View() string {
	if s.mode != guidedList || s.guide != nil {
		return joinLines(s.panelLines())
	}
	v := s.inner.View()
	if s.notice != "" {
		return s.th.Trunc(s.th.Text(KindWarn, san(s.notice)), s.width()) + "\n" + v
	}
	return v
}
