package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// welcomeRig is a cockpit whose Tasks has no tracker, over a project folder that holds one tracker (found: true)
// or none. Nothing of the machine is read: the config, the folders and the audit are all temporary.
type welcomeRig struct {
	m     tea.Model
	store core.ConfigStore
	bd    *freshBd
	proj  string
}

func newWelcomeRig(t *testing.T, found bool, opts ...Option) welcomeRig {
	t.Helper()
	t.Chdir(t.TempDir())
	root := t.TempDir()
	proj, _ := filepath.EvalSymlinks(root)
	proj = filepath.Join(proj, "repo")
	if found {
		if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proj, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store := core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}
	if err := store.Update(func(c *core.Config) error { return c.Set("roots", filepath.Dir(proj)) }); err != nil {
		t.Fatal(err)
	}
	bd := &freshBd{Fake: &modtest.Fake{IDStr: "bd"}}
	en := []core.Entry{{Module: bd, Detection: core.Detection{State: core.Ready}}}
	au := &tuiAudit{}
	setup := core.NewSetup(en, core.SetupOptions{Config: store, Audit: au, Workspace: filepath.Join(t.TempDir(), "ws")})
	all := append([]Option{WithTheme(asciiTheme()), WithAudit(au), WithSetup(setup), WithConfigStore(store), WithUI(core.UIConfig{})}, opts...)
	m := New(en, all...)
	return welcomeRig{m: sized(m, 100, 30), store: store, bd: bd, proj: proj}
}

// open delivers the read the cockpit starts with (Init would start it; a test must not run Init's ticks).
func (r *welcomeRig) open(t *testing.T) {
	t.Helper()
	cmd := r.m.(*Model).welcomeCmd(false)
	r.m = run(t, r.m, cmd)
}

func TestFirstRunScreenOpensWhenNoTrackerIsFoundAndSaysWhatToDo(t *testing.T) {
	r := newWelcomeRig(t, false)
	r.open(t)
	v := r.m.View()
	for _, want := range []string{"Welcome to abacus", "What abacus found", "No tracker found", "abacus config set roots ~/Code", "abacus setup", "abacus tui --demo", "q quit", "c/esc continue"} {
		if !strings.Contains(v, want) {
			t.Errorf("first-run screen missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "Trackers abacus can use") {
		t.Errorf("no tracker was found, none may be listed:\n%s", v)
	}
	r.m = press(r.m, "c")
	if strings.Contains(r.m.View(), "Welcome to abacus") {
		t.Fatalf("c continues to the tabs:\n%s", r.m.View())
	}
	r.open(t) // it opens by itself once per session
	if strings.Contains(r.m.View(), "Welcome to abacus") {
		t.Fatalf("the screen opened again by itself:\n%s", r.m.View())
	}
}

func TestFirstRunScreenStaysAwayWhenATrackerIsAlreadyInUse(t *testing.T) {
	r := newWelcomeRig(t, true)
	r.bd.made = true
	r.open(t)
	if strings.Contains(r.m.View(), "Welcome to abacus") {
		t.Fatalf("a set-up workspace needs no first-run screen:\n%s", r.m.View())
	}
	r = newWelcomeRig(t, false)
	r.m = New(demoEntries(), WithTheme(asciiTheme())) // a demo session never shows it either
	r.m = run(t, r.m, r.m.(*Model).welcomeCmd(false))
	if strings.Contains(r.m.View(), "Welcome to abacus") {
		t.Fatalf("demo data needs no first-run screen:\n%s", r.m.View())
	}
}

func TestFirstRunScreenUsesAFoundTrackerOnlyAfterY(t *testing.T) {
	r := newWelcomeRig(t, true)
	r.open(t)
	v := r.m.View()
	for _, want := range []string{"Trackers abacus can use", "repo", "enter use tracker"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q:\n%s", want, v)
		}
	}
	r.m = press(r.m, "enter")
	v = r.m.View()
	for _, want := range []string{"Confirm this setup step", "config set tracker_dir"} {
		if !strings.Contains(v, want) {
			t.Fatalf("confirm screen missing %q:\n%s", want, v)
		}
	}
	if c, _ := r.store.Load(); c.TrackerDir != "" {
		t.Fatalf("nothing may be saved before y: %q", c.TrackerDir)
	}
	r.m = press(r.m, "n")
	if c, _ := r.store.Load(); c.TrackerDir != "" || !strings.Contains(r.m.View(), "cancelled") {
		t.Fatalf("n cancels and saves nothing (%q):\n%s", c.TrackerDir, r.m.View())
	}
	r.m = press(r.m, "enter")
	r.m = pressRun(t, r.m, "y")
	if c, _ := r.store.Load(); c.TrackerDir != r.proj {
		t.Fatalf("y remembers the tracker: tracker_dir=%q", c.TrackerDir)
	}
	if strings.Contains(r.m.View(), "Welcome to abacus") {
		t.Fatalf("the screen closes once the tracker is in use:\n%s", r.m.View())
	}
}

func TestFirstRunScreenQuitsAndIsReachableAsACommand(t *testing.T) {
	r := newWelcomeRig(t, false)
	r.open(t)
	if _, cmd := r.m.Update(runeOrKey("q")); cmd == nil || cmd() != tea.Quit() {
		t.Fatal("q quits from the first-run screen")
	}
	r = newWelcomeRig(t, false)
	r.bd.made = true
	r.m = press(r.m, ":")
	r.m = typeText(r.m, "welcome")
	m, cmd := r.m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	r.m = run(t, m, cmd)
	if !strings.Contains(r.m.View(), "Welcome to abacus") || !strings.Contains(r.m.View(), "Tasks is set up") {
		t.Fatalf(":welcome opens it even when set up, and says so:\n%s", r.m.View())
	}
}

func TestSwitchingToDemoDataAndBack(t *testing.T) {
	demoFn := func() []core.Entry { return demoEntries() }
	r := newWelcomeRig(t, true, WithSessions(demoFn, nil))
	r.open(t)
	if !strings.Contains(r.m.View(), "d demo data") {
		t.Fatalf("the first-run screen offers demo data:\n%s", r.m.View())
	}
	r.m = pressRun(t, r.m, "d")
	m := r.m.(*Model)
	if !isDemo(m.entries) || strings.Contains(m.View(), "Welcome to abacus") || !strings.Contains(m.View(), "demo data") {
		t.Fatalf("d switches to demo data and says so:\n%s", m.View())
	}
	if len(m.tabs) != len(core.DomainOrder) || m.w != 100 || m.h != 30 {
		t.Fatalf("the demo shows every tab at the same size: %d tabs, %dx%d", len(m.tabs), m.w, m.h)
	}
	if !strings.Contains(strings.Join(helpKeys2(m), "\n"), "your data") {
		t.Fatalf("the help names the way back:\n%s", strings.Join(helpKeys2(m), "\n"))
	}
	r.m = pressRun(t, r.m, "ctrl+d")
	m = r.m.(*Model)
	if isDemo(m.entries) || !strings.Contains(m.View(), "your own data") {
		t.Fatalf("ctrl+d comes back to your own data:\n%s", m.View())
	}
	if m.bdTab() < 0 {
		t.Fatal("your own tabs are back")
	}
	r.m = run(t, r.m, m.welcomeCmd(false))
	if strings.Contains(r.m.View(), "Welcome to abacus") {
		t.Fatalf("the first-run screen does not come back by itself after a switch:\n%s", r.m.View())
	}
}

// helpKeys2 is the global help text of a model, one line a key.
func helpKeys2(m *Model) []string {
	var out []string
	for _, b := range m.FullHelp()[1] {
		if b.Enabled() {
			out = append(out, b.Help().Key+" "+b.Help().Desc)
		}
	}
	return out
}

func (m *Model) bdTab() int { return m.tabIndex(core.DomainTasks.Title()) }

func TestSwitchCommandsAndTheirRefusals(t *testing.T) {
	r := newWelcomeRig(t, false) // no sessions given: the key and the commands say it is not available
	if m := r.m.(*Model); m.demoKey().Enabled() {
		t.Fatal("ctrl+d is not offered when the session cannot switch")
	}
	r.m = pressRun(t, r.m, "ctrl+d")
	if !strings.Contains(r.m.View(), "not available") && isDemo(r.m.(*Model).entries) {
		t.Fatalf("without demo providers nothing switches:\n%s", r.m.View())
	}
	r = newWelcomeRig(t, false, WithSessions(func() []core.Entry { return demoEntries() }, nil))
	for _, c := range []string{"live", "demo"} {
		r.m = press(r.m, ":")
		r.m = typeText(r.m, c)
		m, cmd := r.m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		r.m = run(t, m, cmd)
		if c == "live" && !strings.Contains(r.m.View(), "already showing your own data") {
			t.Fatalf(":live on your own data says so:\n%s", r.m.View())
		}
	}
	if !isDemo(r.m.(*Model).entries) {
		t.Fatalf(":demo switches to demo data:\n%s", r.m.View())
	}
	_ = context.Background()
}

// The first-run screen is one framed panel at every size and keeps the header and footer rules. The
// scenarios feed the screen a fixed read (no folders), so the goldens hold no machine path.
func welcomeScenarios() []scenario {
	steps := []core.StepInfo{
		{Step: core.StepWorkspace, Domain: core.DomainTasks, State: core.StepNeeded, Message: "No tracker here — run `abacus setup` to use the tracker that is already in /demo/projects/fleet"},
		{Step: core.StepQueues, Domain: core.DomainQueues, State: core.StepBlocked, Message: "Queues needs a supervisor config: create your fleet workspace first"},
		{Step: core.StepActor, Domain: core.DomainLeases, State: core.StepDone, Message: "Leases is set up"},
	}
	build := func(found bool) func(t *testing.T, th Theme) tea.Model {
		return func(t *testing.T, th Theme) tea.Model {
			d := core.ProjectDiscovery{Roots: []string{"/demo/projects"}}
			if found {
				d.Projects = []core.Project{{Name: "fleet", Dir: "/demo/projects/fleet", Source: "root"}, {Name: "web", Dir: "/demo/projects/web", Source: "recent"}}
			}
			m, _ := load(t, th, nil).Update(welcomeMsg{steps: steps, found: d, forced: true})
			return m
		}
	}
	return []scenario{
		{name: "welcome-found", build: build(true), tab: "Board", overlay: true, footHas: []string{"c/esc continue"}, extra: framedSizes},
		{name: "welcome-empty", build: build(false), tab: "Board", overlay: true, footHas: []string{"c/esc continue"}, extra: framedSizes},
	}
}
