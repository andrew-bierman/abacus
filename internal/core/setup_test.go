package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

type recAudit struct{ entries []core.AuditEntry }

func (r *recAudit) Record(e core.AuditEntry) error { r.entries = append(r.entries, e); return nil }

type failAudit struct{}

func (failAudit) Record(core.AuditEntry) error { return errors.New("disk full") }

// fakeBd is a Tasks module that can create the workspace: it counts what actually ran.
type fakeBd struct {
	*modtest.Fake
	initDir    string
	trackerDir string
	ran        [][]string
	guide      *core.Guide // overrides the default workspace guide
	noGuide    bool        // trackers are found and shown together: nothing to ask
	preflight  error       // what InitPreflight reports (the tool missing or rejected)
	runErr     error       // what the init run fails with
}

func (f *fakeBd) InitPreflight() error { return f.preflight }

func (f *fakeBd) Domain() core.DomainID { return core.DomainTasks }
func (f *fakeBd) Guide(context.Context) *core.Guide {
	if f.noGuide {
		return nil
	}
	if f.guide != nil {
		return f.guide
	}
	return &core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "No tracker here", Action: "create your fleet workspace (bd init)"}
}
func (f *fakeBd) TrackerDir() string { return f.trackerDir }
func (f *fakeBd) InitDir() string    { return f.initDir }
func (f *fakeBd) BuildTaskArgv(ch core.TaskChange) ([]string, error) {
	return []string{"bd", "init", "--prefix=x"}, nil
}
func (f *fakeBd) RunTask(_ context.Context, argv []string) (core.TaskResult, error) {
	f.ran = append(f.ran, argv)
	if f.runErr != nil {
		return core.TaskResult{}, f.runErr
	}
	return core.TaskResult{Title: "fleet workspace in " + f.initDir, Status: "initialized"}, nil
}

type fakeLambe struct {
	*modtest.Fake
	needs bool
	ran   []string
}

func (f *fakeLambe) Domain() core.DomainID { return core.DomainQueues }
func (f *fakeLambe) Guide(context.Context) *core.Guide {
	if f.needs {
		return &core.Guide{Domain: core.DomainQueues, Step: core.StepQueues, Message: "Queues need a supervisor config", Action: "set up"}
	}
	return nil
}
func (f *fakeLambe) BuildInitArgv(cfg string) ([]string, error) {
	return []string{"lambe", "init", "-non-interactive", "-config", cfg}, nil
}
func (f *fakeLambe) RunInit(_ context.Context, dir, cfg string) error {
	f.ran = []string{dir, cfg}
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		return err
	}
	return os.WriteFile(cfg, []byte("harness: pi\n"), 0o600)
}

type fakeLeases struct {
	*modtest.Fake
	needs bool
}

func (f *fakeLeases) Domain() core.DomainID { return core.DomainLeases }
func (f *fakeLeases) Guide(context.Context) *core.Guide {
	if f.needs {
		return &core.Guide{Domain: core.DomainLeases, Step: core.StepActor, Message: "Leases need an actor name", Action: "choose one"}
	}
	return nil
}

func ready(m core.Module) core.Entry {
	return core.Entry{Module: m, Detection: core.Detection{State: core.Ready}}
}

func mkOwnTracker(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

type setupEnv struct {
	s      *core.Setup
	bd     *fakeBd
	lambe  *fakeLambe
	leases *fakeLeases
	audit  *recAudit
	cfg    core.ConfigStore
	ws, lc string
}

func newSetupEnv(t *testing.T) setupEnv {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "xdg"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "data"))
	t.Chdir(t.TempDir()) // a cwd with no tracker above it
	root := t.TempDir()
	e := setupEnv{
		bd:    &fakeBd{Fake: &modtest.Fake{IDStr: "bd"}, initDir: filepath.Join(root, "ws")},
		lambe: &fakeLambe{Fake: &modtest.Fake{IDStr: "lambe"}, needs: true},
		audit: &recAudit{},
		cfg:   core.ConfigStore{Path: filepath.Join(root, "c", "config.json")},
		ws:    filepath.Join(root, "ws"),
		lc:    filepath.Join(root, "c", "lambe.yaml"),
	}
	leases := &fakeLeases{Fake: &modtest.Fake{IDStr: "beads-lease"}, needs: true}
	e.leases = leases
	e.s = core.NewSetup([]core.Entry{ready(e.bd), ready(e.lambe), ready(leases)}, core.SetupOptions{
		Config: e.cfg, Workspace: e.ws, LambeConfig: e.lc, Audit: e.audit, Suggest: func() string { return "me-mac" }})
	return e
}

func TestSetupStepsAreOfferedInOrderWithTheirExactCommand(t *testing.T) {
	e := newSetupEnv(t)
	steps := e.s.Steps(context.Background())
	if len(steps) != 3 || steps[0].Step != core.StepWorkspace || steps[1].Step != core.StepQueues || steps[2].Step != core.StepActor {
		t.Fatalf("%+v", steps)
	}
	if steps[0].State != "needed" || steps[0].Command != "bd init --prefix=x" {
		t.Fatalf("%+v", steps[0])
	}
	// Queues needs the workspace first, and says so instead of failing later.
	if steps[1].State != "blocked" || !strings.Contains(steps[1].Message, "workspace first") {
		t.Fatalf("%+v", steps[1])
	}
	if steps[2].State != "needed" || steps[2].Command != "abacus config set actor me-mac" {
		t.Fatalf("%+v", steps[2])
	}
}

func TestNothingRunsWithoutAConfirmedPlanAndEachPlanRunsOnce(t *testing.T) {
	e := newSetupEnv(t)
	p, err := e.s.Plan(core.StepActor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Apply(context.Background(), p); !errors.Is(err, core.ErrNotConfirmed) {
		t.Fatalf("an unconfirmed plan must not run: %v", err)
	}
	if c, _ := e.cfg.Load(); c.Actor != "" {
		t.Fatal("an unconfirmed plan changed the config")
	}
	if _, err := e.s.Apply(context.Background(), p.Confirm()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Apply(context.Background(), p.Confirm()); !errors.Is(err, core.ErrAlreadyApplied) {
		t.Fatalf("a plan is single use: %v", err)
	}
	if c, _ := e.cfg.Load(); c.Actor != "me-mac" {
		t.Fatalf("%+v", c)
	}
	if len(e.audit.entries) != 2 || e.audit.entries[0].Phase != "attempt" || e.audit.entries[1].Phase != "ok" || e.audit.entries[0].Verb != "setup-actor" || e.audit.entries[0].Domain != "leases" {
		t.Fatalf("%+v", e.audit.entries)
	}
}

func TestAFailedAuditBlocksTheStep(t *testing.T) {
	e := newSetupEnv(t)
	s := core.NewSetup([]core.Entry{ready(e.bd), ready(e.lambe)}, core.SetupOptions{Config: e.cfg, Workspace: e.ws, LambeConfig: e.lc, Audit: failAudit{}})
	p, _ := s.Plan(core.StepActor)
	if _, err := s.Apply(context.Background(), p.Confirm()); err == nil {
		t.Fatal("must fail closed")
	}
	if c, _ := e.cfg.Load(); c.Actor != "" {
		t.Fatal("the step ran without an audit record")
	}
}

func TestWorkspaceStepGoesThroughTheTasksWriteGate(t *testing.T) {
	e := newSetupEnv(t)
	p, err := e.s.Plan(core.StepWorkspace)
	if err != nil || strings.Join(p.Lines, "|") == "" {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.Apply(context.Background(), p); !errors.Is(err, core.ErrNotConfirmed) || len(e.bd.ran) != 0 {
		t.Fatalf("unconfirmed: %v ran=%v", err, e.bd.ran)
	}
	msg, err := e.s.Apply(context.Background(), p.Confirm())
	if err != nil || len(e.bd.ran) != 1 || !strings.Contains(msg, "fleet workspace") {
		t.Fatalf("%q %v %v", msg, err, e.bd.ran)
	}
	if len(e.audit.entries) < 2 || e.audit.entries[0].Verb != "init" || e.audit.entries[0].Domain != "tasks" {
		t.Fatalf("the audit log should show a tasks init: %+v", e.audit.entries)
	}
}

func TestQueuesStepWritesOnlyTheAbacusOwnedConfigInsideTheWorkspace(t *testing.T) {
	e := newSetupEnv(t)
	if _, err := e.s.Plan(core.StepQueues); err == nil {
		t.Fatal("no workspace yet: the step must refuse")
	}
	if err := os.MkdirAll(filepath.Join(e.ws, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := e.s.Plan(core.StepQueues)
	if err != nil || !strings.Contains(strings.Join(p.Lines, "\n"), "nothing is started") {
		t.Fatalf("%v", err)
	}
	if _, err := e.s.Apply(context.Background(), p.Confirm()); err != nil {
		t.Fatal(err)
	}
	if e.lambe.ran[0] != e.ws || e.lambe.ran[1] != e.lc {
		t.Fatalf("lambe init ran in %v", e.lambe.ran)
	}
	if c, _ := e.cfg.Load(); c.LambeConfig != e.lc {
		t.Fatalf("%+v", c)
	}
}

func TestSuggestedActorIsAValidName(t *testing.T) {
	if err := (&core.Config{}).Set("actor", core.SuggestActor()); err != nil {
		t.Fatalf("%q: %v", core.SuggestActor(), err)
	}
}

func TestNoToolMeansTheStepIsUnavailableNotNeeded(t *testing.T) {
	s := core.NewSetup(nil, core.SetupOptions{Audit: &recAudit{}})
	for _, st := range s.Steps(context.Background()) {
		if st.State != "unavailable" {
			t.Errorf("%+v", st)
		}
	}
}

func TestWorkspaceAndQueuesStepsAreSingleUseAndAFailedAuditBlocksThem(t *testing.T) {
	e := newSetupEnv(t)
	mkOwnTracker(t, e.ws) // so the Queues step can be planned too
	e.bd.initDir = filepath.Join(t.TempDir(), "ws2")
	for _, step := range []core.StepID{core.StepWorkspace, core.StepQueues} {
		p, err := e.s.Plan(step)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if _, err := e.s.Apply(context.Background(), p.Confirm()); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if _, err := e.s.Apply(context.Background(), p.Confirm()); !errors.Is(err, core.ErrAlreadyApplied) {
			t.Errorf("%s must be single use: %v", step, err)
		}
	}
	// A failed audit attempt blocks each of them before anything runs.
	e2 := newSetupEnv(t)
	mkOwnTracker(t, e2.ws)
	s := core.NewSetup([]core.Entry{ready(e2.bd), ready(e2.lambe), ready(e2.leases)}, core.SetupOptions{Config: e2.cfg, Workspace: e2.ws, LambeConfig: e2.lc, Audit: failAudit{}})
	e2.bd.initDir = filepath.Join(t.TempDir(), "ws3")
	for _, step := range []core.StepID{core.StepWorkspace, core.StepQueues} {
		p, err := s.Plan(step)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Apply(context.Background(), p.Confirm()); err == nil {
			t.Errorf("%s ran without an audit record", step)
		}
	}
	if len(e2.bd.ran) != 0 || e2.lambe.ran != nil {
		t.Fatalf("nothing may run when the audit fails: bd=%v lambe=%v", e2.bd.ran, e2.lambe.ran)
	}
}

func TestApplyFailsClosedWhenTheWorldChangedSincePlanning(t *testing.T) {
	e := newSetupEnv(t)
	p, _ := e.s.Plan(core.StepWorkspace)
	mkOwnTracker(t, e.ws) // someone made the tracker meanwhile
	if _, err := e.s.Apply(context.Background(), p.Confirm()); err == nil || !strings.Contains(err.Error(), "changed since you opened it") || len(e.bd.ran) != 0 {
		t.Fatalf("workspace: %v ran=%v", err, e.bd.ran)
	}
	a, _ := e.s.Plan(core.StepActor)
	e.leases.needs = false // an actor was set meanwhile
	if _, err := e.s.Apply(context.Background(), a.Confirm()); err == nil || !strings.Contains(err.Error(), "changed since you opened it") {
		t.Fatalf("actor: %v", err)
	}
	if c, _ := e.cfg.Load(); c.Actor != "" {
		t.Fatal("the actor was overwritten")
	}
}

func TestQueuesAdoptsAnExistingStarterConfigAndRefusesALinkOrNonFile(t *testing.T) {
	e := newSetupEnv(t)
	mkOwnTracker(t, e.ws)
	if err := os.MkdirAll(filepath.Dir(e.lc), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.lc, []byte("harness: pi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := e.s.Plan(core.StepQueues)
	if err != nil || !strings.Contains(strings.Join(p.Lines, "\n"), "existing") {
		t.Fatalf("an existing abacus config is adopted (resume after a crash): %v %v", p.Lines, err)
	}
	if _, err := e.s.Apply(context.Background(), p.Confirm()); err != nil {
		t.Fatal(err)
	}
	if e.lambe.ran != nil {
		t.Fatalf("adopting must not run lambe init: %v", e.lambe.ran)
	}
	if c, _ := e.cfg.Load(); c.LambeConfig != e.lc {
		t.Fatalf("%+v", c)
	}
	// A symlink in that place is refused.
	os.Remove(e.lc)
	if err := os.Symlink("/etc/hosts", e.lc); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Plan(core.StepQueues); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("%v", err)
	}
	os.Remove(e.lc)
	if err := os.MkdirAll(e.lc, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Plan(core.StepQueues); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("%v", err)
	}
}

func TestQueuesInitRunsAgainstTheResolvedTrackerNotOnlyTheWorkspace(t *testing.T) {
	e := newSetupEnv(t)
	mine := t.TempDir()
	mkOwnTracker(t, mine)
	e.bd.trackerDir, e.bd.initDir = mine, "" // the user already has a tracker
	p, err := e.s.Plan(core.StepQueues)
	if err != nil || !strings.Contains(strings.Join(p.Lines, "\n"), mine) {
		t.Fatalf("a user with a tracker must not be blocked, and the plan names where files go: %v %v", p.Lines, err)
	}
	if _, err := e.s.Apply(context.Background(), p.Confirm()); err != nil || e.lambe.ran[0] != mine {
		t.Fatalf("%v %v", err, e.lambe.ran)
	}
}

func TestQueuesBlockedMessagePointsAtAKeyThatExists(t *testing.T) {
	e := newSetupEnv(t) // no tracker anywhere, the workspace is offered
	_, err := e.s.Plan(core.StepQueues)
	if err == nil || !strings.Contains(err.Error(), "press i") || !strings.Contains(err.Error(), "setup") {
		t.Fatalf("%v", err)
	}
}

func TestACorruptConfigIsReportedInTheStepResult(t *testing.T) {
	e := newSetupEnv(t)
	if err := os.MkdirAll(filepath.Dir(e.cfg.Path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.cfg.Path, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, _ := e.s.Plan(core.StepActor)
	msg, err := e.s.Apply(context.Background(), p.Confirm())
	if err != nil || !strings.Contains(msg, "config.json.corrupt") {
		t.Fatalf("%q %v", msg, err)
	}
}

// The setup step states are a closed set: the contract (docs/schema/v1, tool-contract.md) lists exactly these,
// and a new one is a schema change, so adding a constant without updating them fails here.
func TestStepStatesAreTheDocumentedClosedSet(t *testing.T) {
	got := []string{}
	for _, s := range core.StepStates {
		got = append(got, string(s))
	}
	if want := []string{"done", "needed", "blocked", "unavailable", "repair"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("StepStates = %v, want %v", got, want)
	}
	if v := core.StepState("").SchemaValues(); strings.Join(v, ",") != strings.Join(got, ",") {
		t.Errorf("SchemaValues = %v", v)
	}
}

// The demo steps use only the closed set, offer a plan exactly for the needed ones and never read anything.
func TestDemoSetupStepsAndPlans(t *testing.T) {
	steps := core.DemoSetupSteps()
	if len(steps) == 0 {
		t.Fatal("no demo steps")
	}
	seen := map[core.StepState]bool{}
	for _, s := range steps {
		if !slices.Contains(core.StepStates, s.State) {
			t.Errorf("%s: state %q is not in the closed set", s.Step, s.State)
		}
		seen[s.State] = true
		lines, argv, digest, ok := core.DemoSetupPlan(s.Step)
		if ok != (s.State == core.StepNeeded) || (ok && (len(lines) == 0 || len(argv) == 0 || len(digest) != 64)) {
			t.Errorf("%s (%s): plan %v %v %v", s.Step, s.State, lines, argv, ok)
		}
	}
	if !seen[core.StepNeeded] || !seen[core.StepDone] || seen[core.StepBlocked] {
		t.Errorf("the demo should show a done and a needed step and no blocked one (projects are shown together, the actor has a default): %v", seen)
	}
	if steps[0].Step != core.StepWorkspace || steps[0].State != core.StepDone || !strings.Contains(steps[0].Message, "showing all") {
		t.Errorf("the demo workspace step is %+v", steps[0])
	}
	if _, _, _, ok := core.DemoSetupPlan(core.StepRepair); ok {
		t.Error("the demo has no repair")
	}
	// the review digest moves when a step's state does
	plans := core.DemoSetupStepPlans()
	d := core.SetupDigest(plans)
	plans[1].State = core.StepDone
	if core.SetupDigest(plans) == d {
		t.Error("the digest ignores the state")
	}
}

func TestConfigListValue(t *testing.T) {
	v, err := core.ConfigListValue("agent_command", []string{"claude", "a & <b> {task_id}"})
	if err != nil || v != `["claude","a & <b> {task_id}"]` {
		t.Fatalf("%q %v", v, err)
	}
	var c core.Config
	if err := c.Set("agent_command", v); err != nil || len(c.AgentCommand) != 2 {
		t.Errorf("round trip: %v %+v", err, c)
	}
	for _, bad := range []struct {
		key   string
		words []string
	}{{"agent_command", nil}, {"agent_command", []string{}}, {"agent_command", []string{"", "x"}}, {"agent_command", []string{"x", "{nope}"}}, {"actor", []string{"mei"}}, {"lambe_config", []string{"/x"}}} {
		if _, err := core.ConfigListValue(bad.key, bad.words); err == nil {
			t.Errorf("%s %v was accepted", bad.key, bad.words)
		}
	}
}

func TestSetupOffersAnExistingTrackerBeforeCreatingAnything(t *testing.T) {
	e := newSetupEnv(t)
	t.Setenv("HOME", t.TempDir())
	proj := filepath.Join(t.TempDir(), "repo")
	mkOwnTracker(t, proj)
	rec := core.RecentTrackers{Path: filepath.Join(t.TempDir(), "recent.json")}
	if err := rec.Touch(proj, time.Now()); err != nil {
		t.Fatal(err)
	}
	e.s = core.NewSetup([]core.Entry{ready(e.bd), ready(e.lambe), ready(e.leases)}, core.SetupOptions{
		Config: e.cfg, Workspace: e.ws, LambeConfig: e.lc, Audit: e.audit, Recent: rec, Suggest: func() string { return "me-mac" }})
	p, err := e.s.Plan(core.StepWorkspace)
	if err != nil || !strings.Contains(strings.Join(p.Lines, "|"), "repo") || !strings.Contains(core.DisplayArgv(p.Argv), "tracker_dir") {
		t.Fatalf("want a use-this-tracker plan, got %v %v", p.Lines, err)
	}
	if _, err := e.s.Apply(context.Background(), p.Confirm()); err != nil {
		t.Fatal(err)
	}
	if len(e.bd.ran) != 0 {
		t.Fatalf("no tracker may be created when one exists: %v", e.bd.ran)
	}
	real, _ := filepath.EvalSymlinks(proj) // discovery names the resolved path
	if c, _ := e.cfg.Load(); c.TrackerDir != real {
		t.Fatalf("tracker_dir = %q", c.TrackerDir)
	}
	if _, err := os.Stat(e.ws); err == nil {
		t.Fatal("the managed workspace must not appear")
	}
}

// Trackers found and shown together are a finished step with an informational line, never a tracker to pick.
func TestFoundTrackersMakeTheWorkspaceStepDoneInfo(t *testing.T) {
	e := newSetupEnv(t)
	root := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		mkOwnTracker(t, filepath.Join(root, n))
	}
	t.Setenv("ABACUS_ROOTS", root)
	e.bd.noGuide = true
	e.s = core.NewSetup([]core.Entry{ready(e.bd), ready(e.lambe), ready(e.leases)}, core.SetupOptions{
		Config: e.cfg, Workspace: e.ws, LambeConfig: e.lc, Audit: e.audit, Suggest: func() string { return "me-mac" }})
	for _, st := range e.s.Steps(context.Background()) {
		if st.Step != core.StepWorkspace {
			continue
		}
		if st.State != core.StepDone || st.Message != "3 projects found, showing all" || st.Command != "" {
			t.Fatalf("%+v", st)
		}
		return
	}
	t.Fatal("no workspace step")
}

func TestSetupReportsMissingCompletionGateFromDoctorCheck(t *testing.T) {
	e := newSetupEnv(t)
	e.lambe.needs = false
	e.lambe.Checks = []core.Check{{
		Name:   "completion gates",
		Status: core.StatusFail,
		Detail: "no completion gate configured in /proj/.beads/formulas; add a [gate] table with a check that proves completion before starting Lambe",
		Fix:    "add a [gate] table to a formula in the directory reported above",
	}}
	find := func() core.StepInfo {
		for _, st := range e.s.Steps(context.Background()) {
			if st.Step == core.StepQueues {
				return st
			}
		}
		t.Fatal("no queues step")
		return core.StepInfo{}
	}
	st := find()
	joined := strings.Join(st.Lines, "\n")
	if st.State != core.StepBlocked ||
		!strings.Contains(st.Message, "completion gates: no completion gate configured in /proj/.beads/formulas") ||
		!strings.Contains(joined, "[gate]") ||
		!strings.Contains(joined, `type = "shell"`) ||
		!strings.Contains(joined, "command = ") {
		t.Fatalf("unexpected step: %+v", st)
	}
	// Once doctor reports the gate OK, setup reports done.
	e.lambe.Checks = []core.Check{{Name: "completion gates", Status: core.StatusOK, Detail: "1 completion gate(s) in the tracker formulas"}}
	if st := find(); st.State != core.StepDone {
		t.Fatalf("want done when gates check passes, got %+v", st)
	}
}
