package tui

// Stop, retry and add from the Factory tab: a preview from the backend, then a yes, then apply, then a
// fresh read. An unknown outcome can only be resent with the same key.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

var (
	keyFactoryStop  = key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "stop"))
	keyFactoryRetry = key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "retry"))
	keyFactoryAdd   = key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "add to queue"))
	keyFactoryPick  = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "preview"))
	keyFactorySend  = key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "resend same request"))
	keyFactoryShut  = key.NewBinding(key.WithKeys("esc", "n"), key.WithHelp("esc", "close"))
)

const actionTimeout = 60 * time.Second

type actionStage int

const (
	actionPreviewing actionStage = iota
	actionPicking
	actionConfirming
	actionApplying
	actionUnknown
	actionFailed
)

type factoryAction struct {
	n         int // which flow a late answer belongs to
	stage     actionStage
	req       core.ActionRequest
	plan      core.ActionPlan
	applier   *core.ActionApplier
	workflows []string
	pick      int
	message   string
	whole     bool // the last draw showed the whole plan
}

type factoryPlanMsg struct {
	plan    core.ActionPlan
	err     error
	session uint64
	n       int
}

type factoryAppliedMsg struct {
	res     core.ActionResult
	err     error
	session uint64
	n       int
}

// actionTarget is the selected item as something an action can name, or why it cannot.
func (s *factorySection) actionTarget() (id string, o core.Origin, why string) {
	switch s.pane {
	case factoryPaneAttention:
		attn := s.filteredAttention()
		if i := s.attnNav.cursor; i >= 0 && i < len(attn) {
			if a := attn[i]; a.Kind != "quota" && a.Kind != "unreachable" {
				return a.ID, a.Origin, a.ReadOnly
			}
		}
	case factoryPaneEvents:
		evs := s.filteredEvents()
		if i := s.eventNav.cursor; i >= 0 && i < len(evs) {
			return evs[i].ID, evs[i].Origin, evs[i].ReadOnly
		}
	default:
		rows := s.laneRows()
		if i := s.cursor; i >= 0 && i < len(rows) && !rows[i].isHeader {
			it := rows[i].item
			if it.Kind == "agent" {
				return "", core.Origin{}, "a coding agent is not a queued run: nothing to stop or retry"
			}
			return it.ID, it.Origin, it.ReadOnly
		}
	}
	return "", core.Origin{}, "select a run or an issue first"
}

func (s *factorySection) startAction(verb core.QueueVerb) tea.Cmd {
	if s.actor == nil || !s.canAct {
		return nil
	}
	id, o, why := s.actionTarget()
	if why != "" {
		s.notice = san(why)
		return nil
	}
	s.actions++
	s.act = &factoryAction{n: s.actions, req: core.ActionRequest{Action: verb, Issue: id, Host: o.SSHHost, Instance: o.Instance, Via: core.ActionVia("tui")}}
	return s.preview()
}

func (s *factorySection) preview() tea.Cmd {
	s.act.stage = actionPreviewing
	actor, req, session, n := s.actor, s.act.req, s.session, s.act.n
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		plan, err := core.PlanAction(ctx, actor, req)
		return factoryPlanMsg{plan: plan, err: err, session: session, n: n}
	}
}

func (s *factorySection) applyAction() tea.Cmd {
	s.act.stage = actionApplying
	applier, plan, session, n := s.act.applier, s.act.plan.Confirm(), s.session, s.act.n
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		res, err := applier.Apply(ctx, plan)
		return factoryAppliedMsg{res: res, err: err, session: session, n: n}
	}
}

func (s *factorySection) planned(msg factoryPlanMsg) {
	if s.act == nil || msg.n != s.act.n || msg.session != s.session {
		return
	}
	var ae *core.ActionError
	switch {
	case errors.As(msg.err, &ae) && len(ae.Workflows) > 0:
		s.act.stage, s.act.workflows, s.act.pick = actionPicking, ae.Workflows, 0
	case msg.err != nil:
		s.act.stage, s.act.message = actionFailed, core.Sanitize(msg.err.Error())
	default:
		s.act.stage, s.act.plan = actionConfirming, msg.plan
		s.act.applier = core.NewActionApplier(s.actor, s.audit)
	}
}

func (s *factorySection) applied(msg factoryAppliedMsg) tea.Cmd {
	if s.act == nil || msg.n != s.act.n || msg.session != s.session {
		return nil
	}
	switch {
	case errors.Is(msg.err, core.ErrOutcomeUnknown):
		s.act.stage, s.act.message = actionUnknown, core.Sanitize(msg.err.Error())
	case msg.err != nil:
		s.act.stage, s.act.message = actionFailed, core.DescribeWriteError(msg.err)
	default:
		done := "done: " + string(msg.res.Action) + " " + msg.res.Issue + " is now " + msg.res.StateAfter
		if msg.res.Replayed {
			done += " (already applied earlier)"
		}
		s.act, s.notice = nil, san(done)
		return s.fetch()
	}
	return s.fetch()
}

// actionKey handles every key while a flow is open.
func (s *factorySection) actionKey(msg tea.KeyMsg) tea.Cmd {
	a := s.act
	switch a.stage {
	case actionPicking:
		switch {
		case key.Matches(msg, keyUp):
			a.pick = max(a.pick-1, 0)
		case key.Matches(msg, keyDown):
			a.pick = min(a.pick+1, len(a.workflows)-1)
		case key.Matches(msg, keyFactoryPick):
			a.req.Workflow = a.workflows[a.pick]
			return s.preview()
		case key.Matches(msg, keyFactoryShut):
			s.act = nil
		}
	case actionConfirming:
		switch {
		case key.Matches(msg, keyYes):
			if !a.whole { // a clipped plan is not what was reviewed: y waits for room
				return nil
			}
			return s.applyAction()
		case key.Matches(msg, keyNo):
			s.act, s.notice = nil, "not applied: canceled"
		}
	case actionUnknown:
		switch {
		case key.Matches(msg, keyFactorySend):
			a.plan = a.plan.Resend()
			return s.applyAction()
		case key.Matches(msg, keyFactoryShut):
			s.act, s.notice = nil, "result unknown: check the run before doing anything else"
		}
	case actionApplying: // nothing: the write is on its way
	default:
		if key.Matches(msg, keyFactoryShut) {
			s.act = nil
		}
	}
	return nil
}

func (s *factorySection) actionBindings() []key.Binding {
	switch s.act.stage {
	case actionPicking:
		return append(moveBindings(), keyFactoryPick, keyFactoryShut)
	case actionConfirming:
		return []key.Binding{keyYes, keyNo}
	case actionUnknown:
		return []key.Binding{keyFactorySend, keyFactoryShut}
	case actionApplying:
		return nil
	}
	return []key.Binding{keyFactoryShut}
}

// renderAction is the preview panel: host, issue, effects, and what the next key does.
func (s *factorySection) renderAction(w, h int) []string {
	a := s.act
	host := a.req.Host
	if host == "" {
		host = "this machine"
	}
	inner := max(w-panelChromeW, 1)
	var rows []string
	add := func(kind Kind, text string) {
		for _, l := range wrap(san(text), inner) {
			rows = append(rows, s.th.Text(kind, l))
		}
	}
	switch a.stage {
	case actionPreviewing:
		add(KindMuted, "previewing on "+host+"...")
	case actionPicking:
		add(KindMuted, "choose a workflow")
		for i, name := range a.workflows {
			line := "  " + san(name)
			if i == a.pick {
				line = s.th.Selected.Render(s.th.fitTo(s.th.G("▸")+" "+san(name), inner))
			}
			rows = append(rows, line)
		}
	default:
		for _, l := range a.plan.Lines {
			add(KindMuted, l)
		}
		switch a.stage {
		case actionConfirming:
			add(KindWarn, "apply this? y apply, n cancel")
		case actionApplying:
			add(KindWarn, "applying...")
		case actionUnknown:
			add(KindFail, a.message)
			add(KindWarn, "r resends this same request (same key), esc closes")
		case actionFailed:
			add(KindFail, a.message)
		}
	}
	title := strings.Join([]string{string(a.req.Action), san(a.req.Issue), "on", san(host)}, " ")
	height := len(rows) + panelChromeH
	a.whole = h <= 0 || height <= h
	if !a.whole {
		height = h
		if a.stage == actionConfirming {
			warn := s.th.Text(KindWarn, s.th.Trunc("enlarge the window to apply (n cancels)", inner))
			rows = append([]string{warn}, rows...)
		}
	}
	return panel(s.th, title, rows, w, height, true)
}
