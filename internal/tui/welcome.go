package tui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

// The first-run screen: shown over the tabs, once, when abacus finds no tracker to read (the Mac app's
// welcome, in the terminal). It lists what abacus found (the same setup report `abacus setup` prints), the
// trackers it can see in your project folders, and the ways forward: use one, look at demo data, carry on
// to the tabs, or quit and run the exact command. `:welcome` opens it again; ui.hidden_views=welcome
// turns the automatic opening off. It writes only through core.Setup (the confirm screen below).

var (
	keyWelcomeUse  = key.NewBinding(key.WithKeys("enter", "u"), key.WithHelp("enter", "use tracker"))
	keyWelcomeDemo = key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "demo data"))
	keyWelcomeGo   = key.NewBinding(key.WithKeys("c", "esc"), key.WithHelp("c/esc", "continue"))
	keyWelcomeMove = key.NewBinding(key.WithKeys("up", "k", "down", "j"), key.WithHelp("↑/↓", "choose"))
)

// welcomeMsg is the read behind the screen. forced is `:welcome`: it opens even when nothing is missing.
type welcomeMsg struct {
	steps  []core.StepInfo
	found  core.ProjectDiscovery
	forced bool
	inUse  bool // the home screen has something to show without any setup
}

// welcomeAppliedMsg is the end of the "use this tracker" step.
type welcomeAppliedMsg struct {
	msg string
	err error
}

type welcomeScreen struct {
	th      Theme
	steps   []core.StepInfo
	found   core.ProjectDiscovery
	cur     int
	plan    *core.SetupPlan // staged: waits for y
	busy    bool
	notice  string
	demo    bool // this session already shows demo data
	canDemo bool
}

// welcomeCmd reads what the screen shows, in the background.
func (m *Model) welcomeCmd(forced bool) tea.Cmd {
	s, home := m.setup, m.home
	if s == nil || home != nil && !forced && m.tabAsked {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		defer cancel()
		msg := welcomeMsg{steps: s.Steps(ctx), forced: forced}
		if home != nil && !forced {
			if msg.inUse = anySetUp(msg.steps) || home.hasWork(ctx); msg.inUse {
				return msg
			}
		}
		msg.found = s.Discover()
		return msg
	}
}

// needsTracker is whether the setup report says Tasks has nothing to read yet.
func needsTracker(steps []core.StepInfo) bool {
	for _, st := range steps {
		if st.Domain == core.DomainTasks && st.State != core.StepDone {
			return true
		}
	}
	return false
}

// anySetUp is whether any part of abacus has something to read already.
func anySetUp(steps []core.StepInfo) bool {
	for _, st := range steps {
		if st.State == core.StepDone {
			return true
		}
	}
	return false
}

// unavailableFix is the command that adds the tool a part of abacus needs.
func unavailableFix(d core.DomainID) string {
	tool := map[core.DomainID]string{core.DomainTasks: "bd", core.DomainQueues: "lambe", core.DomainLeases: "beads-lease"}[d]
	if tool == "" {
		return brand.Name + " doctor"
	}
	return brand.Name + " addon install " + tool
}

func (m *Model) welcomeRead(msg welcomeMsg) {
	if m.welcome != nil || m.settings != nil || m.search != nil || m.prompt != nil || m.showHelp || m.over != nil {
		return // never takes the screen from something the person opened
	}
	if !msg.forced && (msg.inUse || isDemo(m.entries) || !needsTracker(msg.steps) || m.welcomeSeen) {
		return
	}
	m.welcomeSeen = true
	m.welcome = &welcomeScreen{th: m.th, steps: msg.steps, found: msg.found, demo: isDemo(m.entries), canDemo: m.canSwitch(true) || isDemo(m.entries)}
}

func (w *welcomeScreen) bindings() []key.Binding {
	if w.plan != nil {
		return []key.Binding{keyYes, keyNo}
	}
	b := []key.Binding{keyWelcomeGo, keyQuit} // the ways out come first: a narrow footer keeps them
	if len(w.found.Projects) > 0 {
		b = append(b, keyWelcomeUse)
		if len(w.found.Projects) > 1 {
			b = append(b, keyWelcomeMove)
		}
	}
	if !w.demo && w.canDemo {
		b = append(b, keyWelcomeDemo)
	}
	return b
}

// welcomeKey handles a key while the screen is open. q still quits (the shell's own check runs first).
func (m *Model) welcomeKey(k tea.KeyMsg, hidden bool) (tea.Model, tea.Cmd) {
	w := m.welcome
	if w.busy {
		return m, nil
	}
	if w.plan != nil { // a decision is on screen: y or n, nothing else
		switch {
		case key.Matches(k, keyYes):
			if bw, bh := m.bodySize(); hidden || !confirmFits(w.th, "", w.plan.Lines, w.plan.Argv, bw, bh) {
				return m, nil // a hidden or clipped plan is not what was reviewed
			}
			p, setup := w.plan.Confirm(), m.setup
			w.busy = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
				defer cancel()
				msg, err := setup.Apply(ctx, p)
				return welcomeAppliedMsg{msg: msg, err: err}
			}
		case key.Matches(k, keyNo):
			w.plan, w.notice = nil, "cancelled: nothing was changed"
		}
		return m, nil
	}
	w.notice = ""
	n := len(w.found.Projects)
	switch {
	case hidden:
	case k.Type == tea.KeyUp || k.String() == "k":
		w.cur = max(w.cur-1, 0)
	case k.Type == tea.KeyDown || k.String() == "j":
		w.cur = min(w.cur+1, max(n-1, 0))
	case key.Matches(k, keyWelcomeUse):
		if n == 0 {
			w.notice = "no tracker found yet: see the commands below"
			return m, nil
		}
		p, err := m.setup.PlanUseTracker(w.found.Projects[w.cur].Dir)
		if err != nil {
			w.notice = san(err.Error())
			return m, nil
		}
		w.plan = &p
	case key.Matches(k, keyWelcomeDemo):
		if w.demo || !w.canDemo {
			return m, nil
		}
		m.welcome = nil
		return m, m.switchSession(true)
	case key.Matches(k, keyWelcomeGo):
		m.welcome = nil
	}
	return m, nil
}

// welcomeApplied is the end of the use-tracker step: on success the screen closes and the Tasks tab reads
// the tracker (the same message the guided tab uses); otherwise the reason stays on the screen.
func (m *Model) welcomeApplied(msg welcomeAppliedMsg) (tea.Model, tea.Cmd) {
	w := m.welcome
	if w == nil {
		return m, nil
	}
	w.busy, w.plan = false, nil
	if msg.err != nil {
		w.notice = core.DescribeWriteError(msg.err)
		return m, nil
	}
	m.welcome = nil
	m.note = msg.msg
	return m.Update(setupAppliedMsg{domain: core.DomainTasks, msg: msg.msg})
}

// view draws the screen in a body wd wide and h tall.
func (w *welcomeScreen) view(wd, h int) []string {
	th, in := w.th, innerW(wd)
	if w.plan != nil {
		title := "Confirm this setup step"
		if w.busy {
			title = "Applying this setup step"
		}
		return reviewBox(th, title, confirmBody(th, "", w.plan.Lines, w.plan.Argv, w.busy, in), wd, h)
	}
	var body []string
	body = append(body, wrap("abacus shows your tasks, your coding agents and your team board in one place.", in)...)
	body = append(body, "", th.Section("What abacus found"))
	for _, st := range w.steps {
		g, k, text := th.G("●"), KindOK, st.Message
		if st.State != core.StepDone {
			g, k = th.G("○"), KindWarn
			if st.State == core.StepUnavailable {
				g, k = th.G("⊘"), KindFail
			}
			if !strings.HasPrefix(text, st.Domain.Title()) {
				text = st.Domain.Title() + ": " + text
			}
		}
		if st.State == core.StepUnavailable {
			text = st.Domain.Title() + ": its tool is not installed. To add it: " + unavailableFix(st.Domain)
		}
		body = append(body, hang(th.Text(k, g)+" ", th.GS(san(text)), in)...)
	}
	if ps := w.found.Projects; len(ps) > 0 {
		body = append(body, "", th.Section("Trackers abacus can use"))
		for i, p := range ps {
			where := map[string]string{"recent": "opened recently", "root": "in your project folders"}[p.Source]
			line := san(p.Name) + th.Text(KindMuted, "  "+san(p.Dir)+"  "+where)
			if i == w.cur {
				line = th.Selected.Render(th.G("▸") + " " + san(p.Name) + "  " + san(p.Dir) + "  " + where)
			} else {
				line = "  " + line
			}
			body = append(body, th.Trunc(line, in))
		}
		if w.found.Truncated {
			body = append(body, th.Text(KindMuted, "  more exist: `"+brand.Name+" workspaces` lists them"))
		}
	} else {
		body = append(body, "", th.Section("No tracker found"))
		looked := "your project folders"
		if len(w.found.Roots) > 0 {
			looked = strings.Join(w.found.Roots, ", ")
		}
		body = append(body, wrap(th.Text(KindMuted, "abacus looked in "+san(looked)+" and does not create one for you."), in)...)
	}
	body = append(body, "", th.Section("Or, from your terminal"))
	for _, c := range []string{brand.Name + " config set roots ~/Code", brand.Name + " setup", brand.Name + " tui --demo"} {
		body = append(body, "  "+th.Text(KindAccent, c))
	}
	if w.notice != "" {
		body = append(body, "", th.Text(KindWarn, san(w.notice)))
	}
	return box(th, "Welcome to "+brand.Name, body, wd, h)
}
