package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

type stubActor struct {
	sent   []core.ActionRequest
	fail   bool  // the next apply has an unknown outcome
	refuse error // every request is refused with this
}

func (a *stubActor) ActionsSupported(context.Context) error { return nil }
func (a *stubActor) ActionArgv(r core.ActionRequest) ([]string, error) {
	return []string{"lambe", "act", string(r.Action), r.Issue}, nil
}
func (a *stubActor) Act(_ context.Context, r core.ActionRequest) (core.ActionResult, error) {
	a.sent = append(a.sent, r)
	if a.refuse != nil {
		return core.ActionResult{}, a.refuse
	}
	if r.Action == core.ActionAdd && r.Workflow == "" {
		return core.ActionResult{}, &core.ActionError{Code: "unknown_workflow", Outcome: core.OutcomeNotApplied, Workflows: []string{"ship", "review"}}
	}
	if !r.DryRun && a.fail {
		a.fail = false
		return core.ActionResult{}, core.UnknownOutcome("timed out")
	}
	return core.ActionResult{Action: r.Action, Issue: r.Issue, StateBefore: "in_progress", StateAfter: "needs-human", Effects: []string{"park as needs-human"}}, nil
}

type nopAudit struct{}

func (nopAudit) Record(core.AuditEntry) error { return nil }

func actionSection(t *testing.T) (*factorySection, *stubActor) {
	t.Helper()
	s := factorySectionWith(sampleFactorySnapshot(), 100, 30)
	a := &stubActor{}
	s.actor, s.audit, s.canAct = a, nopAudit{}, true
	s.pane = factoryPaneAttention
	return s, a
}

// press sends a key and feeds the answer of the command it started back in.
func tapFactory(s *factorySection, k string) {
	msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
	if k == "enter" {
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	}
	if _, cmd := s.Update(msg); cmd != nil {
		if got := cmd(); got != nil {
			s.Update(got)
		}
	}
}

func TestFactoryStopPreviewsThenConfirmsThenResendsTheSameKey(t *testing.T) {
	s, a := actionSection(t)
	a.fail = true
	tapFactory(s, "s")
	v := s.View()
	for _, want := range []string{"stop ac-19", "park as needs-human", "apply this?"} {
		if !strings.Contains(v, want) {
			t.Fatalf("preview missing %q:\n%s", want, v)
		}
	}
	if len(a.sent) != 1 || !a.sent[0].DryRun || !s.Capturing() {
		t.Fatalf("nothing applies before a yes: %+v", a.sent)
	}
	tapFactory(s, "y")
	if v := s.View(); !strings.Contains(v, "resends this same request") {
		t.Fatalf("unknown outcome:\n%s", v)
	}
	tapFactory(s, "y") // not a resend
	if len(a.sent) != 2 {
		t.Fatalf("sent %d", len(a.sent))
	}
	tapFactory(s, "r")
	if len(a.sent) != 3 || a.sent[1].Key == "" || a.sent[1].Key != a.sent[2].Key {
		t.Fatalf("keys %+v", a.sent)
	}
	if s.act != nil || !strings.Contains(s.notice, "is now needs-human") {
		t.Errorf("done: %+v %q", s.act, s.notice)
	}
}

func TestFactoryAddPicksAWorkflowAndReadOnlyItemsRefuse(t *testing.T) {
	s, a := actionSection(t)
	tapFactory(s, "n")
	if v := s.View(); !strings.Contains(v, "choose a workflow") {
		t.Fatalf("picker:\n%s", v)
	}
	tapFactory(s, "j")
	tapFactory(s, "enter")
	if got := a.sent[len(a.sent)-1]; got.Workflow != "review" || !got.DryRun {
		t.Fatalf("preview %+v", got)
	}
	tapFactory(s, "n")
	if s.act != nil || len(a.sent) != 2 {
		t.Fatalf("cancel: %+v", a.sent)
	}
	s.snap.Attention[0].ReadOnly = "peer only"
	tapFactory(s, "s")
	if s.act != nil || s.notice != "peer only" {
		t.Errorf("read-only: %q", s.notice)
	}
}

func TestFactoryClippedPlanCannotBeApplied(t *testing.T) {
	s, a := actionSection(t)
	tapFactory(s, "s")
	s.h = 4
	_ = s.View()
	tapFactory(s, "y")
	if len(a.sent) != 1 {
		t.Fatalf("applied a plan that was not shown: %+v", a.sent)
	}
	s.h = 30
	_ = s.View()
	tapFactory(s, "y")
	if len(a.sent) != 2 {
		t.Fatalf("sent %d", len(a.sent))
	}
}
