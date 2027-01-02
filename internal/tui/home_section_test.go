package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/pulls"
)

var homeNow = time.Date(2026, 5, 4, 15, 0, 0, 0, time.Local)

// stubPulls is a GitHub with invented pull requests. Nothing is merged unless Merge is called.
type stubPulls struct {
	err    error // MergedToday
	refuse error // PlanMerge
	late   error // Merge
	merged []pulls.MergePlan
}

func (p *stubPulls) MergedToday(context.Context) ([]core.MergedPull, int, error) {
	if p.err != nil {
		return nil, 0, p.err
	}
	out := demoMerged(homeNow)
	return out, len(out), nil
}
func (p *stubPulls) States(context.Context, []core.PullRef) map[string]core.PullState { return nil }
func (p *stubPulls) PlanMerge(_ context.Context, ref core.PullRef) (pulls.MergePlan, error) {
	return pulls.MergePlan{Pull: ref, Method: "squash", Lines: []string{"Squash and merge #31 in demo/api", "Cap the page size", "This deploys to production (Cloudflare: api)"}}, p.refuse
}
func (p *stubPulls) Merge(_ context.Context, m pulls.MergePlan) error {
	if p.late != nil {
		return p.late
	}
	p.merged = append(p.merged, m)
	return nil
}

func homeFactory() core.FactoryInput {
	return core.FactoryInput{
		Queues: core.QueuesReport{
			Header: core.Header{State: core.Connected},
			Runs:   []core.QueueRun{{Issue: "shop-7", Title: "Add a wish list", Repo: "shop", State: core.RunRunning, Phase: "review"}},
			Queue:  []core.QueueItem{{ID: "shop-8"}},
			Attention: []core.Attention{
				{Issue: "api-3", Title: "Cap the page size", Repo: "api", Detail: "approved, ready to merge: https://github.com/demo/api/pull/31 at 0123456789abcdef"},
				{Issue: "shop-4", Title: "Rebuild the checkout so that every step can be paid for later and the basket is kept", Repo: "shop", Reason: "split this: three parts", Parts: []string{"1. Keep the basket", "2. Save the address", "3. Pay later"}, Origin: core.Origin{Instance: "shop"}},
				{Issue: "api-9", Title: "Retry failed webhooks", Repo: "api", Reason: "attempt cap reached"},
			},
		},
		Agents: core.AgentsReport{Agents: []core.Agent{
			{ID: "claude-code:1", Name: "Plan the release", Harness: core.HarnessClaude, Cwd: "/work/shop", State: core.AgentRunning, Background: []core.Subagent{
				{Name: "Write the release notes", Started: homeNow.Add(-25 * time.Minute).UTC().Format(time.RFC3339)},
				{Name: "Check the prices", Started: homeNow.Add(-4 * time.Minute).UTC().Format(time.RFC3339)}}},
			{ID: "codex:2", Name: "Old question", Harness: core.HarnessCodex, Cwd: "/work/api", State: core.AgentIdle},
		}},
	}
}

func homeRig(t *testing.T, w, h int, in core.FactoryInput, p *stubPulls) (*homeSection, *stubActor) {
	t.Helper()
	old := nowFn
	nowFn = func() time.Time { return homeNow }
	t.Cleanup(func() { nowFn = old })
	a := &stubActor{}
	s := newHomeSection(func(context.Context, time.Time) (core.FactoryInput, []core.FactorySourceRead) { return in, nil }, p, nil, nopAudit{}, false)
	s.actor, s.dismissed, s.th = a, core.Dismissed{Path: filepath.Join(t.TempDir(), "d.json")}, asciiTheme()
	s.openURL = func(string) error { return nil }
	s.resize(tea.WindowSizeMsg{Width: w, Height: h})
	homeRun(s, s.refresh())
	return s, a
}

// homeRun delivers a command's messages, and those of the commands they start.
func homeRun(s *homeSection, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			homeRun(s, c)
		}
	default:
		_, next := s.Update(msg)
		homeRun(s, next)
	}
}

func homePress(s *homeSection, keys ...string) {
	for _, k := range keys {
		_, cmd := s.Update(runeOrKey(k))
		homeRun(s, cmd)
	}
}

var homeGoldens = map[string][2]int{"home-130x30.ascii.golden": {130, 30}, "home-80x22.ascii.golden": {80, 22}}

func TestHomeGolden(t *testing.T) {
	for file, size := range homeGoldens {
		s, _ := homeRig(t, size[0], size[1], homeFactory(), &stubPulls{})
		v := s.View()
		for i, l := range strings.Split(v, "\n") {
			if len([]rune(l)) > size[0] {
				t.Errorf("%s: line %d is %d wide", file, i, len([]rune(l)))
			}
		}
		if n := strings.Count(v, "\n") + 1; n > size[1] {
			t.Errorf("%s: %d lines", file, n)
		}
		lines := strings.Split(v, "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " ")
		}
		checkGolden(t, file, strings.Join(lines, "\n")+"\n", true)
	}
}

func TestHomeStartsOnTheFirstNeedHoweverLateItCame(t *testing.T) {
	s, _ := homeRig(t, 130, 30, homeFactory(), &stubPulls{})
	r, ok := s.current()
	if !ok || r.kind != homeRowNeed || r.need.ID != "api-3" {
		t.Fatalf("selected %+v", r)
	}
}

func TestHomeSaysPlainlyWhenNothingNeedsYou(t *testing.T) {
	s, _ := homeRig(t, 100, 24, core.FactoryInput{}, &stubPulls{err: errors.New("gh is not signed in")})
	v := s.View()
	for _, want := range []string{"Nothing needs you.", "Nothing is running.", "could not be read", "gh is not signed in"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "Nothing merged yet today") {
		t.Errorf("a failed read looks like a quiet day:\n%s", v)
	}
}

func TestHomeMergesOnlyAfterAYesThatSaysWhatHappens(t *testing.T) {
	p := &stubPulls{}
	s, _ := homeRig(t, 120, 30, homeFactory(), p)
	homePress(s, "m")
	v := s.View()
	for _, want := range []string{"#31 in demo/api", "Cap the page size", "This deploys to production"} {
		if !strings.Contains(v, want) {
			t.Errorf("confirmation is missing %q:\n%s", want, v)
		}
	}
	homePress(s, "n")
	if len(p.merged) != 0 {
		t.Fatal("n merged it")
	}
	homePress(s, "m", "y")
	if len(p.merged) != 1 || p.merged[0].Pull.Number != 31 || p.merged[0].Pull.SHA != "0123456789abcdef" {
		t.Fatalf("merged = %+v", p.merged)
	}
	if !strings.Contains(s.View(), "Merged #31 in api.") {
		t.Errorf("no word of the result:\n%s", s.View())
	}
	p.refuse = errors.New("it has changed since it was approved, so it needs another review")
	homePress(s, "m", "y")
	if len(p.merged) != 1 || !strings.Contains(s.View(), "Nothing was changed") {
		t.Errorf("a refused merge: %d merges\n%s", len(p.merged), s.View())
	}
}

// GitHub refused after the yes: the screen must not say that it was merged.
func TestHomeSaysWhenTheMergeItselfWasRefused(t *testing.T) {
	p := &stubPulls{late: errors.New("nothing was merged: the pull request has changed since it was approved")}
	s, _ := homeRig(t, 120, 30, homeFactory(), p)
	homePress(s, "m", "y")
	if v := s.View(); len(p.merged) != 0 || strings.Contains(v, "Merged #31 in api.") || !strings.Contains(v, "changed since it was approved") {
		t.Errorf("merged %d:\n%s", len(p.merged), v)
	}
}

func TestHomeDoesNotApplyAConfirmationThatIsNotWhollyShown(t *testing.T) {
	p := &stubPulls{}
	s, _ := homeRig(t, 120, 30, homeFactory(), p)
	homePress(s, "m")
	s.resize(tea.WindowSizeMsg{Width: 120, Height: 5})
	homePress(s, "y")
	if len(p.merged) != 0 {
		t.Fatal("merged from a clipped confirmation")
	}
}

func TestHomeSplitListsThePartsAndHandsTheTaskBack(t *testing.T) {
	s, a := homeRig(t, 120, 30, homeFactory(), &stubPulls{})
	homePress(s, "j", "j")
	if r, _ := s.current(); r.need.ID != "shop-4" {
		t.Fatalf("selected %+v", r.need)
	}
	homePress(s, "s")
	v := s.View()
	for _, want := range []string{"3 issues", "1. Keep the basket", "3. Pay later", "abacus files nothing itself"} {
		if !strings.Contains(v, want) {
			t.Errorf("confirmation is missing %q:\n%s", want, v)
		}
	}
	for _, r := range a.sent {
		if !r.DryRun {
			t.Fatalf("sent before the yes: %+v", r)
		}
	}
	homePress(s, "y")
	last := a.sent[len(a.sent)-1]
	if last.DryRun || last.Action != core.ActionRetry || last.Issue != "shop-4" || last.Instance != "shop" {
		t.Errorf("sent %+v", last)
	}
}

func TestHomeSaysHowToLetTheFactoryTakeCommands(t *testing.T) {
	s, a := homeRig(t, 120, 30, homeFactory(), &stubPulls{})
	a.refuse = core.NotApplied("unsupported", "operator actions are off; set stateapi.actions: true")
	homePress(s, "j", "j", "s")
	if v := s.View(); !strings.Contains(v, "does not take commands yet") || !strings.Contains(v, "actions: true") {
		t.Errorf("no way forward:\n%s", v)
	}
	// There is nothing to say yes to, and y sends nothing.
	homePress(s, "y")
	for _, r := range a.sent {
		if !r.DryRun {
			t.Errorf("sent %+v to a factory that takes no commands", r)
		}
	}
	// The factory allows it from now on: the same key works without a restart.
	a.refuse = nil
	homePress(s, "esc", "s")
	if v := s.View(); !strings.Contains(v, "Split this task?") {
		t.Errorf("still refused:\n%s", v)
	}
}

func TestHomeDismissesAndBringsBack(t *testing.T) {
	s, _ := homeRig(t, 120, 30, homeFactory(), &stubPulls{})
	homePress(s, "x")
	if len(s.data.Needs) != 2 || !strings.Contains(s.View(), "Dismissed") {
		t.Fatalf("%d needs:\n%s", len(s.data.Needs), s.View())
	}
	homePress(s, "i")
	for range 2 {
		homePress(s, "j")
	}
	if r, _ := s.current(); r.kind != homeRowAside {
		t.Fatalf("selected %+v\n%s", r, s.View())
	}
	homePress(s, "x")
	if len(s.data.Needs) != 3 {
		t.Errorf("not brought back: %+v", s.data.Needs)
	}
}

func homeShell(t *testing.T, opts ...Option) *Model {
	t.Helper()
	m := New(demoEntries(), append([]Option{WithTheme(asciiTheme()), WithHome(func(core.Audit) PullClient { t.Error("a demo asked for GitHub"); return nil })}, opts...)...)
	return sized(m, 120, 30).(*Model)
}

func TestHomeIsFirstAndTheTabsAreOneKeyAway(t *testing.T) {
	m := homeShell(t)
	run(t, m, m.home.fetch())
	if v := m.View(); !strings.Contains(v, "Needs you") || !strings.Contains(v, "other views") {
		t.Fatalf("home is not first:\n%s", v)
	}
	press(m, "v")
	if v := m.View(); m.atHome || !strings.Contains(v, "0 home") || strings.Contains(v, "Needs you ") {
		t.Fatalf("v did not open the tabs:\n%s", v)
	}
	press(m, "0")
	if !m.atHome {
		t.Fatal("0 did not come back")
	}
	press(m, "2")
	if m.atHome || m.sel != 1 {
		t.Errorf("2 opened tab %d, home %v", m.sel, m.atHome)
	}
	if got := m.programStatus(); got.state == "blocked" {
		t.Errorf("status on a tab nobody read = %+v", got)
	}
	m = homeShell(t)
	run(t, m, m.home.fetch())
	if got := m.programStatus(); got.state != "blocked" {
		t.Errorf("status with %d needs = %+v", len(m.home.data.Needs), got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.atHome || m.sel != 0 {
		t.Errorf("right opened tab %d, home %v", m.sel, m.atHome)
	}
	if m := homeShell(t, WithTab("queues")); m.atHome || m.tabs[m.sel].name != "Queues" {
		t.Error("a named tab was not opened")
	}
}

func TestOtherViewsOpenOnOneThatIsConnected(t *testing.T) {
	m := New(demoEntries()[:1], WithTheme(asciiTheme()), WithHome(func(core.Audit) PullClient { return nil })) // only Queues
	if m.tabs[0].name != "Board" || m.tabs[m.sel].name != "Queues" {
		t.Errorf("v opens %s", m.tabs[m.sel].name)
	}
}

func TestWelcomeStaysAwayWhenThereIsSomethingToShow(t *testing.T) {
	home := WithHome(func(core.Audit) PullClient { return nil })
	r := newWelcomeRig(t, true, home)
	m := r.m.(*Model)
	m.home.readLocal = func(context.Context, time.Time) (core.FactoryInput, []core.FactorySourceRead) {
		return homeFactory(), nil
	}
	r.open(t)
	if m.welcome != nil {
		t.Fatalf("the welcome screen covers the work:\n%s", m.View())
	}
	m.home.readLocal = func(context.Context, time.Time) (core.FactoryInput, []core.FactorySourceRead) {
		return core.FactoryInput{}, nil
	}
	r.open(t)
	if m.welcome == nil {
		t.Error("nothing at all is set up, and no welcome")
	}
	r = newWelcomeRig(t, true, home, WithTab("tasks"))
	r.open(t)
	if r.m.(*Model).welcome != nil {
		t.Error("the welcome screen covers the tab that was asked for")
	}
}

func TestWelcomeListsNoWorktreesAndSaysHowToAddATool(t *testing.T) {
	r := newWelcomeRig(t, true)
	wt := filepath.Join(filepath.Dir(r.proj), "repo-topic")
	if err := os.MkdirAll(filepath.Join(wt, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{".beads/metadata.json": "{}", ".git": "gitdir: " + r.proj + "/.git/worktrees/repo-topic\n"} {
		if err := os.WriteFile(filepath.Join(wt, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.open(t)
	v := r.m.View()
	if !strings.Contains(v, "Welcome to abacus") || strings.Contains(v, "repo-topic") {
		t.Errorf("worktrees in the list:\n%s", v)
	}
	if !strings.Contains(v, "abacus addon install lambe") {
		t.Errorf("a missing tool has no fix:\n%s", v)
	}
}

// A factory that could not be read, or only in part, is never "ok", and never "nothing needs you".
func TestHomeNeverCallsAnUnreadFactoryOK(t *testing.T) {
	nothing := core.FactoryInput{Queues: core.QueuesReport{Header: core.Header{State: core.Connected}}}
	stopped := nothing
	stopped.Queues.Source = core.SourceTracker
	for _, c := range []struct {
		name  string
		in    core.FactoryInput
		reads []core.FactorySourceRead
		want  []string
	}{
		{"healthy", nothing, nil, []string{"factory ok", "Nothing needs you."}},
		{"not running", stopped, nil, []string{"factory not running"}},
		{"not read", core.FactoryInput{}, []core.FactorySourceRead{{Name: "lambe", Err: errors.New("status 401")}}, []string{"factory not read", "cannot read the factory"}},
		{"partly read", nothing, []core.FactorySourceRead{{Name: "lambe", Err: errors.New("1 of 2 stores"), Partial: true}}, []string{"factory partly read", "cannot read all of the factory"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := homeRig(t, 120, 30, core.FactoryInput{}, &stubPulls{})
			s.readLocal = func(context.Context, time.Time) (core.FactoryInput, []core.FactorySourceRead) { return c.in, c.reads }
			homeRun(s, s.refresh())
			v := s.headline(120) + s.View()
			for _, w := range c.want {
				if !strings.Contains(v, w) {
					t.Errorf("no %q in:\n%s", w, v)
				}
			}
			if c.name != "healthy" && (strings.Contains(v, "factory ok") || c.reads != nil && strings.Contains(v, "Nothing needs you")) {
				t.Errorf("reads as healthy:\n%s", v)
			}
		})
	}
}
