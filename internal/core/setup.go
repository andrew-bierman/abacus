package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
)

// LambeInitializer is what the Queues provider offers for the one Queues write: writing a
// starter config. BuildInitArgv must refuse anything but the fixed argv.
type LambeInitializer interface {
	BuildInitArgv(configPath string) ([]string, error)
	RunInit(ctx context.Context, dir, configPath string) error
}

// SetupOptions are the paths and seams of the first-run setup. Everything abacus may create
// lives under them: the managed workspace, an abacus-owned Lambe config and abacus's own config.
type SetupOptions struct {
	Config      ConfigStore
	Workspace   string // the managed workspace directory
	LambeConfig string // where an init may write the abacus-owned Lambe config
	// Recent is where trackers the user opened are remembered; they are offered first.
	Recent RecentTrackers
	Audit  Audit // nil means the default file audit
	// Suggest proposes the actor name; nil derives one from the user and machine names.
	Suggest func() string
	// Now is the clock for names a repair makes; nil means time.Now.
	Now func() time.Time
}

// DefaultSetupOptions resolves the standard XDG locations. A missing home directory leaves
// the paths empty, which makes every step refuse rather than write somewhere relative.
func DefaultSetupOptions() SetupOptions {
	var o SetupOptions
	if p, err := DefaultConfigPath(); err == nil {
		o.Config = ConfigStore{Path: p}
	}
	o.Workspace, _ = DefaultWorkspaceDir()
	o.LambeConfig, _ = DefaultLambeConfigPath()
	o.Recent = DefaultRecentTrackers()
	return o
}

// Setup is the one door to first-run setup. Each step is planned (validated, with the exact
// command), needs an explicit Confirm, can be applied once, and is audited like a Tasks write
// (both go through the same gate). Nothing here starts a daemon.
type Setup struct {
	o       SetupOptions
	writer  TaskWriter
	applier *Applier
	lambe   LambeInitializer
	guiders map[DomainID]Guider
	gate    *gate
}

// NewSetup picks the providers it needs out of the detected modules.
func NewSetup(entries []Entry, o SetupOptions) *Setup {
	if o.Audit == nil {
		o.Audit = DefaultAudit()
	}
	p := ResolveProviders(entries)
	s := &Setup{o: o, writer: p.Writer, guiders: p.Guiders, gate: newGate(o.Audit)}
	if p.Writer != nil {
		s.applier = NewApplier(p.Writer, o.Audit)
	}
	s.lambe, _, _ = pick[LambeInitializer](entries)
	return s
}

// Guide is the guided state of a domain, nil when it needs nothing.
func (s *Setup) Guide(ctx context.Context, d DomainID) *Guide {
	if g := s.guiders[d]; g != nil {
		return g.Guide(ctx)
	}
	return nil
}

// SetupPlan is a validated step with its exact command and a description. It cannot be applied
// until Confirm is called.
type SetupPlan struct {
	id        uint64
	Step      StepID
	Domain    DomainID
	Lines     []string
	Argv      []string
	wp        WritePlan // the workspace step goes through the Tasks write gate
	actor     string
	dir       string // queues: the tracker directory lambe init runs in
	adopt     bool   // queues: only record an existing config
	aside     string // repair: where the unfinished .beads is moved
	useDir    string // workspace: an existing tracker to use (only its path is remembered)
	confirmed bool
}

// Confirm marks the plan as explicitly approved by the user.
func (p SetupPlan) Confirm() SetupPlan { p.confirmed = true; return p }

var setupSeq atomic.Uint64

// trackerDir is where the Queues starter files go: the tracker Tasks reads (the working
// directory when it holds one), else the managed workspace once it exists.
func (s *Setup) trackerDir() (string, bool) {
	if s.writer != nil {
		if d := s.writer.TrackerDir(); d != "" {
			return d, HasTracker(d)
		}
		if HasTracker("") {
			wd, err := os.Getwd()
			return wd, err == nil
		}
	}
	return s.o.Workspace, HasOwnTracker(s.o.Workspace)
}

// allWorkspaces is whether Tasks shows every tracker found together: none is selected.
func (s *Setup) allWorkspaces() bool {
	return s.writer != nil && s.writer.TrackerDir() == "" && !HasTracker("")
}

func (s *Setup) blockedQueuesReason() error {
	if d, ok := s.writer.(InitDirer); ok && d.InitDir() != "" {
		return errors.New("create your fleet workspace first (Tasks tab, press i, or run `" + brand.Name + " setup`)")
	}
	if s.allWorkspaces() { // Tasks works (every project is shown); the starter files just need one project
		return errors.New("Queues keep their starter files in one project, and every project is showing. Choose the project first: set the Tracker folder in Settings to that project, then set up Queues")
	}
	return errors.New("Tasks has no usable tracker yet: fix what the Tasks tab says first")
}

// Plan builds the plan for a step without side effects. It fails with a plain reason when the
// step cannot be done safely (no tool, nothing to do, a prerequisite missing).
func (s *Setup) Plan(step StepID) (SetupPlan, error) {
	switch step {
	case StepWorkspace:
		if p, ok := s.planUseTracker(); ok {
			return p, nil
		}
		d, ok := s.writer.(InitDirer)
		if s.writer == nil || !ok || d.InitDir() == "" {
			return SetupPlan{}, errors.New("abacus does not create a tracker: it finds the ones in your projects (run it inside a project, pass --tracker DIR, or `" + brand.Name + " config set roots ~/Code`)")
		}
		if HasOwnTracker(d.InitDir()) {
			return SetupPlan{}, errors.New("the workspace already has a tracker: nothing to create")
		}
		if h, _ := InspectWorkspace(d.InitDir()); h == WorkspaceHalfBuilt {
			return SetupPlan{}, errors.New("the workspace was only partly created: run `" + brand.Name + " setup --repair`")
		}
		wp, err := PlanTaskChange(s.writer, TaskChange{Op: TaskInit, Dir: d.InitDir()})
		if err != nil {
			return SetupPlan{}, err
		}
		return SetupPlan{id: setupSeq.Add(1), Step: step, Domain: DomainTasks, Lines: wp.Lines, Argv: wp.Argv, wp: wp}, nil
	case StepRepair:
		return s.planRepair()
	case StepQueues:
		return s.planQueues()
	case StepActor:
		if s.o.Config.Path == "" {
			return SetupPlan{}, errors.New("no home directory to keep the config in")
		}
		name := s.suggest()
		return SetupPlan{id: setupSeq.Add(1), Step: step, Domain: DomainLeases, actor: name,
			Argv: []string{brand.Name, "config", "set", "actor", name}, Lines: []string{
				"set the actor name leases are held under: " + name,
				"change it any time with: " + brand.Name + " config set actor NAME",
			}}, nil
	}
	return SetupPlan{}, fmt.Errorf("unknown setup step %q", step)
}

// existingTrackers are the trackers abacus can already see, best first: the ones the user opened
// recently, then the ones found under the configured roots (or ~/Code when none is set). Nothing is
// created or written; the scan only reads.
func (s *Setup) existingTrackers() []Project { return s.Discover().Projects }

// Discover is the read behind existingTrackers, with the folders it looked in.
func (s *Setup) Discover() ProjectDiscovery {
	var extra []string
	for _, r := range s.o.Recent.List() {
		extra = append(extra, r.Dir)
	}
	var cfg Config
	if s.o.Config.Path != "" {
		if eff, err := LoadEffective(s.o.Config, ""); err == nil {
			cfg = eff.Config
		}
	}
	roots, _ := ResolveRoots(nil, os.Getenv("ABACUS_ROOTS"), cfg) // falls back to ~/Code and the like
	rules := cfg.ScanRules()
	found := rules.Apply(DiscoverProjects(roots, append(extra, rules.IncludedDirs()...)))
	found.Projects = slices.DeleteFunc(found.Projects, func(p Project) bool { return linkedWorktree(p.Dir) })
	return found
}

// linkedWorktree is whether dir is an extra worktree of a repository: the same project as the repository's
// own folder, so setup never offers it as another one. Its .git is a file that points into the repository.
func linkedWorktree(dir string) bool {
	f, err := os.Open(filepath.Join(dir, ".git"))
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 4096)
	n, _ := f.Read(b) // a .git folder reads as nothing
	return strings.HasPrefix(string(b[:n]), "gitdir:") && strings.Contains(filepath.ToSlash(string(b[:n])), "/worktrees/")
}

// planUseTracker offers to use a tracker that already exists, before anything is created.
func (s *Setup) planUseTracker() (SetupPlan, bool) {
	if s.writer == nil || s.writer.TrackerDir() != "" || HasTracker("") || s.o.Config.Path == "" {
		return SetupPlan{}, false
	}
	found := s.existingTrackers()
	if len(found) == 0 {
		return SetupPlan{}, false
	}
	return useTrackerPlan(found, found[0]), true
}

// PlanUseTracker is the plan to use one of the trackers Trackers lists, chosen by its folder. A folder
// that is not one of them is refused: only what abacus found can be picked.
func (s *Setup) PlanUseTracker(dir string) (SetupPlan, error) {
	if s.writer == nil || s.o.Config.Path == "" {
		return SetupPlan{}, errors.New("there is nowhere to remember a tracker")
	}
	found := s.existingTrackers()
	for _, p := range found {
		if p.Dir == dir {
			return useTrackerPlan(found, p), nil
		}
	}
	return SetupPlan{}, errors.New("that folder is not one of the trackers abacus found")
}

func useTrackerPlan(found []Project, first Project) SetupPlan {
	lines := []string{"use the tracker that is already in " + first.Dir + " (" + map[string]string{"recent": "you opened it recently", "root": "found under your project folders"}[first.Source] + ")"}
	n := 0
	for _, p := range found {
		if p.Dir == first.Dir {
			continue
		}
		if n == 4 {
			lines = append(lines, fmt.Sprintf("and %d more: see `%s workspaces`", len(found)-5, brand.Name))
			break
		}
		lines = append(lines, "also found: "+p.Dir)
		n++
	}
	lines = append(lines, "nothing is created in your project: abacus only remembers the path")
	return SetupPlan{id: setupSeq.Add(1), Step: StepWorkspace, Domain: DomainTasks, useDir: first.Dir, Lines: lines,
		Argv: []string{brand.Name, "config", "set", "tracker_dir", first.Dir}}
}

func (s *Setup) planQueues() (SetupPlan, error) {
	if s.lambe == nil {
		return SetupPlan{}, errors.New("abacus's own Lambe is unavailable (see `abacus doctor`): nothing to set up")
	}
	if s.o.Workspace == "" || s.o.LambeConfig == "" {
		return SetupPlan{}, errors.New("no home directory to keep the config in")
	}
	// An abacus config that is already there (an earlier run was interrupted after writing it) is
	// adopted, not refused: the step only records the path. A link or a non-file is refused.
	if fi, err := os.Lstat(s.o.LambeConfig); err == nil {
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			return SetupPlan{}, fmt.Errorf("refusing %s: it is a symlink", s.o.LambeConfig)
		case !fi.Mode().IsRegular():
			return SetupPlan{}, fmt.Errorf("refusing %s: it is not a regular file", s.o.LambeConfig)
		}
		return SetupPlan{id: setupSeq.Add(1), Step: StepQueues, Domain: DomainQueues, adopt: true,
			Argv: []string{brand.Name, "config", "set", "lambe_config", s.o.LambeConfig}, Lines: []string{
				"use the existing supervisor config: " + s.o.LambeConfig,
				"nothing is written or started: abacus only remembers the path",
			}}, nil
	}
	dir, ok := s.trackerDir()
	if !ok {
		return SetupPlan{}, s.blockedQueuesReason()
	}
	argv, err := s.lambe.BuildInitArgv(s.o.LambeConfig)
	if err != nil {
		return SetupPlan{}, err
	}
	return SetupPlan{id: setupSeq.Add(1), Step: StepQueues, Domain: DomainQueues, Argv: argv, dir: dir, Lines: []string{
		"write a starter supervisor config",
		"config: " + s.o.LambeConfig,
		"workspace files: a starter WORKFLOW.md and formula in " + dir,
		"nothing is started: you run the supervisor yourself (lambe run)",
	}}, nil
}

// changed is the fail-closed error for a precondition that no longer holds at apply time.
func changed(what string) error {
	return errors.New("changed since you opened it: " + what + "; nothing was done, look again")
}

// recheck re-verifies, at apply time, what the plan assumed when it was made.
func (s *Setup) recheck(ctx context.Context, p SetupPlan) error {
	switch p.Step {
	case StepWorkspace:
		if p.useDir != "" {
			if !HasOwnTracker(p.useDir) || HasTracker("") {
				return changed("the tracker is no longer there, or one is already selected")
			}
			return nil
		}
		d, ok := s.writer.(InitDirer)
		if !ok || d.InitDir() == "" || HasOwnTracker(d.InitDir()) {
			return changed("a tracker already exists")
		}
	case StepActor:
		if g := s.guiders[DomainLeases]; g != nil && g.Guide(ctx) == nil {
			return changed("an actor name is already set")
		}
	case StepQueues:
		if g := s.guiders[DomainQueues]; g != nil && g.Guide(ctx) == nil {
			return changed("Queues no longer needs a config")
		}
	}
	return nil
}

// Apply runs a confirmed plan once and returns a one-line result. Preconditions are re-checked
// first (fail closed); the attempt is audited before anything runs and a failed audit blocks the
// step; an outcome that cannot be known is reported as unknown, never as "not applied".
func (s *Setup) Apply(ctx context.Context, p SetupPlan) (string, error) {
	if !p.confirmed {
		return "", ErrNotConfirmed
	}
	if p.Step != StepWorkspace && p.Step != StepQueues && p.Step != StepActor && p.Step != StepRepair {
		return "", fmt.Errorf("unknown setup step %q", p.Step)
	}
	if p.Step == StepRepair {
		if s.applier == nil {
			return "", errors.New("there is no workspace to repair")
		}
		return s.applyRepair(ctx, p)
	}
	if err := s.recheck(ctx, p); err != nil {
		return "", err
	}
	if p.Step == StepWorkspace && p.useDir == "" {
		if _, err := s.applier.Apply(ctx, p.wp.Confirm()); err != nil {
			return "", err
		}
		return "created your fleet workspace", nil
	}
	var msg string
	e := AuditEntry{Domain: string(p.Domain), Verb: "setup-" + string(p.Step), Argv: p.Argv, Tracker: p.dir}
	err := s.gate.do(p.id, e, func() error {
		var err error
		msg, err = s.run(ctx, p)
		return err
	})
	return msg, err
}

func (s *Setup) run(ctx context.Context, p SetupPlan) (string, error) {
	if p.Step == StepWorkspace {
		if _, err := ValidateTrackerDir(p.useDir); err != nil {
			return "", err
		}
		note, err := s.o.Config.UpdateNote(func(c *Config) error { return c.Set("tracker_dir", p.useDir) })
		if err != nil {
			return "", err
		}
		return joinNote("using the tracker in "+p.useDir, note), nil
	}
	if p.Step == StepActor {
		note, err := s.o.Config.UpdateNote(func(c *Config) error { return c.Set("actor", p.actor) })
		if err != nil {
			return "", err
		}
		return joinNote("leases will be held as "+p.actor, note), nil
	}
	msg := "wrote the starter supervisor config (nothing was started)"
	if p.adopt {
		msg = "using the existing supervisor config"
	} else if err := s.lambe.RunInit(ctx, p.dir, s.o.LambeConfig); err != nil {
		return "", err
	}
	note, err := s.o.Config.UpdateNote(func(c *Config) error { return c.Set("lambe_config", s.o.LambeConfig) })
	if err != nil {
		return "", AppliedMismatch(fmt.Sprintf("the config is at %s but could not be remembered (%s): run `%s config set lambe_config %s`", s.o.LambeConfig, Sanitize(err.Error()), brand.Name, s.o.LambeConfig))
	}
	return joinNote(msg, note), nil
}

func joinNote(msg, note string) string {
	if note == "" {
		return msg
	}
	return msg + " (" + note + ")"
}

var notNameRE = regexp.MustCompile(`[^a-z0-9._-]+`)

// SuggestActor derives a lease actor name from the user and machine names.
func SuggestActor() string {
	u := os.Getenv("USER")
	if cu, err := user.Current(); err == nil && cu.Username != "" {
		u = cu.Username
	}
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	n := notNameRE.ReplaceAllString(strings.ToLower(strings.Trim(u+"-"+h, "-")), "-")
	n = strings.Trim(n, "-._")
	if len(n) > 64 {
		n = n[:64]
	}
	if !actorRE.MatchString(n) {
		return brand.Name + "-user"
	}
	return n
}

func (s *Setup) suggest() string {
	if s.o.Suggest != nil {
		return s.o.Suggest()
	}
	return SuggestActor()
}

// StepState is where a setup step stands. It is a closed set: a new value would be a schema_version change.
type StepState string

const (
	StepDone        StepState = "done"        // nothing to do
	StepNeeded      StepState = "needed"      // a plan is available (setup applies it)
	StepBlocked     StepState = "blocked"     // needed, but cannot be planned yet (the message says why)
	StepUnavailable StepState = "unavailable" // abacus's own tool for this is not here
	StepRepairing   StepState = "repair"      // a half-created workspace: only `setup --repair` applies it
)

// StepStates is every StepState, in the order the schema and the docs list them.
var StepStates = []StepState{StepDone, StepNeeded, StepBlocked, StepUnavailable, StepRepairing}

// SchemaValues makes the schema a closed enum (see SchemaEnum).
func (StepState) SchemaValues() []string {
	out := make([]string, len(StepStates))
	for i, s := range StepStates {
		out[i] = string(s)
	}
	return out
}

// StepInfo is one step as `abacus setup` reports it.
type StepInfo struct {
	Step    StepID    `json:"step"`
	Domain  DomainID  `json:"domain"`
	State   StepState `json:"state"`
	Message string    `json:"message"`
	Lines   []string  `json:"plan,omitempty"`
	Command string    `json:"command,omitempty"`
}

// StepOrder is the order steps are offered in: the workspace first, since Queues needs it.
var StepOrder = []StepID{StepWorkspace, StepQueues, StepActor}

var stepDomain = map[StepID]DomainID{StepRepair: DomainTasks, StepWorkspace: DomainTasks, StepQueues: DomainQueues, StepActor: DomainLeases}

// Steps reports every step: done (nothing to do), needed (a plan is available), blocked (needed
// but cannot be planned yet, with the reason) or unavailable (the tool is not here).
func (s *Setup) Steps(ctx context.Context) []StepInfo {
	var out []StepInfo
	for _, id := range StepOrder {
		d := stepDomain[id]
		info := StepInfo{Step: id, Domain: d, State: StepDone, Message: d.Title() + " is set up"}
		g := s.Guide(ctx, d)
		switch {
		case s.guiders[d] == nil:
			info.State, info.Message = StepUnavailable, d.Title()+": abacus's own tool for this is unavailable (see `abacus doctor`)"
		case g == nil:
			if id == StepWorkspace && s.allWorkspaces() {
				if n := len(s.existingTrackers()); n > 0 {
					info.Message = fmt.Sprintf("%d projects found, showing all", n)
				}
			} else if id == StepQueues {
				if gate, ok := s.queuesGateIssue(ctx); ok {
					info = gate
				}
			}
		case g.Step == StepRepair: // never part of `setup --yes`: only `setup --repair` applies it
			info.Step, info.State, info.Message = StepRepair, StepRepairing, g.CLILine()
			if p, err := s.Plan(StepRepair); err != nil {
				info.State, info.Message = StepBlocked, g.Message+": "+err.Error()
			} else {
				info.Lines, info.Command = p.Lines, DisplayArgv(p.Argv)
			}
		default:
			info.Message = g.CLILine()
			if p, err := s.Plan(id); err != nil {
				info.State, info.Message = StepBlocked, g.Message+": "+err.Error()
			} else {
				info.State, info.Lines, info.Command = StepNeeded, p.Lines, DisplayArgv(p.Argv)
			}
		}
		out = append(out, info)
	}
	return out
}

// queuesGateIssue reuses the Queues module's own Doctor check so setup and doctor agree on
// whether a completion gate is still missing after a supervisor config is present.
func (s *Setup) queuesGateIssue(ctx context.Context) (StepInfo, bool) {
	dm, ok := s.guiders[DomainQueues].(interface{ Doctor(context.Context) []Check })
	if !ok {
		return StepInfo{}, false
	}
	for _, c := range dm.Doctor(ctx) {
		if c.Name == ProductLabel("lambe", "gates") && c.Status == StatusFail {
			return completionGateStep(c), true
		}
	}
	return StepInfo{}, false
}

func completionGateStep(c Check) StepInfo {
	lines := []string{
		"add a [gate] table to a *.formula.toml file in that formulas directory (abacus does not write one automatically):",
		"[gate]",
		`type = "shell"`,
		`command = "<your test or check command>"`,
	}
	if fix := Sanitize(c.Fix); fix != "" {
		lines = append(lines, fix)
	}
	return StepInfo{
		Step:    StepQueues,
		Domain:  DomainQueues,
		State:   StepBlocked,
		Message: ProductTitle("lambe", "Queues") + ": " + ProductLabel("lambe", c.Name) + ": " + Sanitize(c.Detail),
		Lines:   lines,
	}
}

// StepDomain is the domain a step belongs to.
func StepDomain(id StepID) DomainID { return stepDomain[id] }
