// Package cli is a thin front-end over core: it parses flags, asks core for a typed
// report, and renders it as text or JSON. Exit codes come from core.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

// Options are the cross-command flags that shape module construction.
type Options struct {
	// AllUsers lists agents run by other users too (agents --all); the default is the current user only.
	AllUsers    bool
	LambeConfig string
	// Demo builds the demo providers (invented fixtures) instead of the real ones.
	Demo bool
	// Tracker is the validated tracker folder from --tracker ("" means the usual choice).
	Tracker    string
	trackerSet bool // --tracker was given, even with an empty value
	// Repo is the validated GitHub repository slug ("owner/repo") from --repo.
	Repo    string
	repoSet bool // --repo was given, even with an empty value
	// ConfigFile is the declarative config.toml path from --config ("" uses the default when present).
	ConfigFile    string
	configFileSet bool // --config was given, even with an empty value
	// SingleTracker requires the task source to read one tracker, without workspace discovery.
	SingleTracker bool
	// LongLived says the process stays up and refreshes (serve), so a failed read is not remembered for long.
	LongLived bool
	// All reads every workspace under the roots instead of one tracker; Roots are the --root folders.
	All   bool
	Roots []string
	// noEnvDemo keeps ABACUS_DEMO out: version reports this build, so the environment cannot change it.
	noEnvDemo bool
}

// Deps are the process edges, injectable for tests.
type Deps struct {
	Out, Err io.Writer
	In       io.Reader  // confirm prompts; nil means no input (a write then needs --yes)
	Audit    core.Audit // nil means the default file audit log
	Version  string
	Build    func(Options) *core.Registry
	RunTUI   func(entries []core.Entry, tab string) error
	// RunMonitor runs the full-screen monitor; MonitorSnapshot draws one plain frame for --once.
	RunMonitor      func(entries []core.Entry, interval time.Duration, theme string) error
	MonitorSnapshot func(r core.AgentsReport, w, h int, now time.Time) string
	// RenderCards draws abacus.card.v1 cards for `probe render` with the TUI's renderer, styled for w.
	RenderCards func(w io.Writer, cards []*probes.CardPayload, width int, ascii bool) string
	// Setup builds the first-run setup over the detected modules; nil means the real one.
	Setup func(entries []core.Entry) *core.Setup
	// Config is the abacus config file; the zero value means the default path.
	Config core.ConfigStore
	// Exe is this program's path (what the layout's tabs run); nil means os.Executable.
	Exe func() (string, error)
	// Now is the clock for ages in the task views; nil means time.Now.
	Now func() time.Time
	// Getenv reads ABACUS_DEMO; nil means os.Getenv.
	Getenv func(string) string
	// Update is where `abacus update` looks for releases; the zero value means GitHub.
	Update UpdateSource
	// FactoryAdapter resolves the factory.v1 adapter argv (the built-in lambe
	// adapter, or a configured one); nil means the default resolution.
	FactoryAdapter func(o Options) []string
	// FactorySources resolves the adapters `factory` and `doctor` read beside FactoryAdapter
	// (app.FactorySources in production); nil means none.
	FactorySources func(o Options) []core.FactorySource
	// AddonList, InstallAddon and RemoveAddon are the add-on edges; nil means core's.
	AddonList    func() []core.AddonStatus
	InstallAddon func(context.Context, string) (string, error)
	RemoveAddon  func(string) (bool, error)

	base      context.Context // set by Run: what every command's context derives from
	interrupt context.CancelFunc
}

func shortUsageText() string {
	return fmt.Sprintf(`%[1]s — terminal and Mac cockpit for coding agents and shared work

start here:
  %[1]s tui --demo      explore the cockpit with sample data (no setup needed)
  %[1]s tui             open the live cockpit
  %[1]s doctor          check what is connected and what to do next
  %[1]s setup           inspect or finish first-run setup (never creates a tracker)

  %[1]s --help          list all commands and flags
`, brand.Name)
}

func usageText() string {
	return fmt.Sprintf(`usage: %[1]s <command> [flags]       (%[1]s help COMMAND, or COMMAND --help, for one command)

new here:
  %[1]s tui --demo      explore the cockpit with sample data (no setup needed)
  %[1]s tui             open the live cockpit
  %[1]s doctor          check what is connected and what to do next
  %[1]s setup           inspect or finish first-run setup (never creates a tracker)

fleet:
  board       channels and recent threads; board post|reply send a message
  tasks       task summary; list|show|board|graph|history browse; create|update|close|reopen|label|assign|priority|dep|comment change one task; bulk changes up to 25
              %[1]s tasks export --format json|csv|markdown saves a snapshot
  leases      held, stale and free leases
  queues      runs, queue, attention and history
  agents      every running coding agent; --harness, --state, --repo, --all
  factory     live host lanes, moving cards and needs-you attention; --host HOST, --attention, --fleet, --remote URL, --json
  sessions    Rex triage attention buckets (needs you / working / quiet) and away delta; --json
  workspaces  every workspace under the roots with counts; --root DIR (tasks list|summary|board and status take --all)
  monitor     full-screen monitor of running coding agents; --once, --interval, --theme
  tui         interactive cockpit; --demo, --tab NAME
  search      find tasks, board threads, leases and runs; --domain, --limit

first run:
  setup       report and (with --yes) perform first-run setup; --dry-run, --repair fixes a half-created workspace
  init        detect companion tools and write config.toml; --dry-run, --mode local|hub|client, --tailscale
  up          serve this host's quota, spend and tasks over HTTP and print the pairing URL; --listen ADDR, --once
  probe       test NAME runs a configured probe or preset (test --all: every one); presets | list show them
  tool        run an add-on tool as it is: list | NAME [--project NAME] ARGS... (bd, beads-lease, lambe, board, abtop, rex); for agents
  addon       opt-in tools: list | install NAME | remove NAME (pinned, sha256-verified; none is required)
  pack        declarative packs: list | show NAME | install NAME [--yes] | remove NAME
  tracker     serve the default files tracker over task-store protocol v1 (for lambe command trackers)
  skill       the agent skill: show | path | install
  rex         layout: open the cockpit tabs in a terminal workspace (optional); --new NAME
  config      settings: list|get|set|unset|edit|schema|example|path; plain config says where the files are
  schema      the JSON Schemas of every --json output, for clients; --out DIR writes them
  serve       --stdio: a line-delimited JSON-RPC server for a native client (no network port)
  mcp         stdio JSON-RPC 2.0 MCP server: tools generated from the operation registry (see docs/mcp.md)

diagnostics:
  version     print versions and which providers were detected
  doctor      health checks across providers; --repo audits plain-file repo contracts
  pace        repository metrics, limits and week-over-week alerts (read only); --repo DIR, --limits FILE
  status      state summary across providers and fleet domains
  where       every path abacus reads and writes on this machine; --json for agents
  licenses    print the third-party notices and license texts carried in this file
  completion  print a shell completion script (bash, zsh or fish)
  update      install the latest release over this binary, after checking its sha256; --check, --version vX.Y.Z

flags: see each command's help for --json support. Writes also take --yes and --dry-run
       --demo (invented data; also ABACUS_DEMO=1) on every command that reads data (not version); --tracker DIR on tasks, search, status and doctor
exit codes: 0 ok (also no arguments, which print this), 1 something failed or is not ready, 2 usage error
`, brand.Name)
}

// unknownCommand prints a one-line error with a hint, without dumping the full usage text.
func unknownCommand(d Deps, cmd string) int {
	if strings.HasPrefix(cmd, "-") {
		fmt.Fprintf(d.Err, "%s: unknown flag %q (run `%s --help` for usage)\n", brand.Name, core.Sanitize(cmd), brand.Name)
		return core.ExitUsage
	}
	fmt.Fprintf(d.Err, "%s: unknown command %q (%s --help lists them)\n", brand.Name, core.Sanitize(cmd), brand.Name)
	return core.ExitUsage
}

// helpTarget is the command a help request is about: `help X` and `X --help` both name X.
func helpTarget(args []string) string {
	if args[0] == "help" && len(args) > 1 {
		return args[1]
	}
	return args[0]
}

// Run dispatches a command and returns the process exit code. A command that fails with --json
// also prints one JSON error document (see errors.go).
func Run(args []string, d Deps) int {
	if d.Err == nil {
		d.Err = io.Discard
	}
	if d.Out == nil {
		d.Out = io.Discard
	}
	if d.FactoryAdapter == nil {
		d.FactoryAdapter = func(o Options) []string { return defaultFactoryAdapterArgv(d, o) }
	}
	defer bufferOutputs(&d, args)()
	s, o := &sink{w: d.Err}, &counter{w: d.Out}
	d.Err, d.Out = s, o
	d.base, d.interrupt = context.WithCancel(context.Background())
	defer d.interrupt()
	code := run(args, d)
	finishError(args, code, s, o)
	return code
}

func run(args []string, d Deps) int {
	if len(args) == 0 { // asking what there is to run is not a mistake: short quick-start on stdout, exit 0
		fmt.Fprint(d.Out, shortUsageText())
		return core.ExitOK
	}
	if args[0] == "--version" || args[0] == "-V" {
		args = append([]string{"version"}, args[1:]...)
	}
	if wantsHelp(args) && !toolOwnHelp(args) {
		if code, ok := runHelp(args, d); ok {
			return code
		}
		if c := helpTarget(args); !slices.Contains(topCommands, c) {
			return unknownCommand(d, c)
		}
		// no text of its own: the command prints its flags, to stdout; asking for help is not an error
		out := d
		out.Err = d.Out
		dispatch(args, out)
		return core.ExitOK
	}
	return dispatch(args, d)
}

// toolOwnHelp is `tool NAME ... --help`: the tool's help, not abacus's, so it goes to the tool.
func toolOwnHelp(args []string) bool {
	return len(args) >= 2 && args[0] == "tool" && args[1] != "list" && args[1] != "-h" && args[1] != "--help"
}

func dispatch(args []string, d Deps) int {
	if code, refused := demoGate(d, args); refused {
		return code
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version", "doctor", "status", "tui":
	case "tasks", "leases", "queues", "board":
		return runDomain(cmd, rest, d)
	case "agents":
		return runAgents(rest, d)
	case "factory":
		return runFactory(rest, d)
	case "pace":
		return runPace(rest, d)
	case "sessions":
		return runSessions(rest, d)
	case "monitor":
		return runMonitor(rest, d)
	case "search":
		return runSearch(rest, d)
	case "setup":
		return runSetup(rest, d)
	case "init":
		return runInit(rest, d)
	case "up":
		return runUp(rest, d)
	case "probe":
		return runProbe(rest, d)
	case "rex":
		return runRex(rest, d)
	case "addon":
		return runAddon(rest, d)
	case "pack":
		return runPack(rest, d)
	case "tool":
		return runTool(rest, d)
	case "skill":
		return runSkill(rest, d)
	case "config":
		return runConfig(rest, d)
	case "workspaces":
		return runWorkspaces(rest, d)
	case "where":
		return runWhere(rest, d)
	case "schema":
		return runSchema(rest, d)
	case "tracker":
		return runTracker(rest, d)
	case "serve":
		return runServe(rest, d)
	case "mcp":
		return runMCP(rest, d)
	case "licenses":
		return runLicenses(rest, d)
	case "completion":
		return runCompletion(rest, d)
	case "update":
		return runUpdate(rest, d)
	default:
		return unknownCommand(d, cmd)
	}
	if cmd == "version" && hasFlag(rest, "demo") {
		// version has no fixture data: it always reports the real build, so --demo is refused rather than ignored
		fmt.Fprintln(d.Err, "version: --demo does not apply: version reports this build")
		return core.ExitUsage
	}
	fs := newFlagSet(cmd)
	fs.SetOutput(d.Err)
	o := Options{noEnvDemo: cmd == "version"}
	asJSON := new(bool)
	if cmd != "tui" { // the TUI has no JSON form
		jsonVar(d, fs, asJSON, "print JSON")
	}
	// Each command takes only the flags usageText and its help name: version takes none of --demo, --tracker
	// or --lambe-config; tui takes no --tracker.
	if cmd != "version" {
		fs.StringVar(&o.LambeConfig, "lambe-config", "", "Queues config file (selects the run daemon)")
	}
	o.bind(fs, cmd == "doctor" || cmd == "status", cmd != "version")
	if cmd != "version" {
		o.bindConfig(fs)
	}
	if cmd == "status" || cmd == "tui" {
		o.bindRepo(fs)
	}
	if cmd == "status" {
		o.bindAll(fs)
	}
	verbose := new(bool)
	repoDir, repoSet := "", false
	if cmd == "doctor" {
		fs.BoolVar(verbose, "verbose", false, "also list the add-on components")
		rest = normalizeOptionalRepo(rest)
		fs.Func("repo", "audit this repository's plain-file contracts instead of provider health (DIR defaults to the current folder); read only", func(v string) error {
			repoDir, repoSet = v, true
			return nil
		})
	}
	var tab *string
	if cmd == "tui" {
		tab = fs.String("tab", "", "tab to open first: board, tasks, leases, queues, agents, factory or cards; doctor (or diagnostics) opens Settings > Doctor")
	}
	if err := fs.Parse(rest); err != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "%s: unexpected argument %q\n", cmd, fs.Arg(0))
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	if code, ok := o.checkAll(d); !ok {
		return code
	}
	if tab != nil && *tab != "" && !core.ValidTab(*tab) {
		fmt.Fprintf(d.Err, "tui: --tab takes board, tasks, leases, queues, agents, factory, cards or doctor (or diagnostics)\n")
		return core.ExitUsage
	}
	if tab != nil && *tab != "" && !strings.EqualFold(*tab, "doctor") && !strings.EqualFold(*tab, "diagnostics") && !o.Demo {
		if st, err := configStore(d); err == nil {
			cwd, _ := os.Getwd()
			if eff, err := core.LoadEffective(st, cwd); err == nil && eff.Config.UI.Normalized().TabHidden(*tab) {
				fmt.Fprintf(d.Err, "tui: --tab %s: that tab is hidden by the ui.hidden_tabs setting (show it again: abacus config unset ui.hidden_tabs)\n", strings.ToLower(*tab))
				return core.ExitUsage
			}
		}
	}
	if cmd == "doctor" && repoSet {
		if repoDir == "" {
			fmt.Fprintln(d.Err, "doctor: --repo needs a folder (leave it out to audit the current folder)")
			return core.ExitUsage
		}
		return runDoctorRepo(d, repoDir, *asJSON)
	}
	if cmd == "doctor" && o.Demo {
		// A demo has no provider health to report. Keep the required JSON fields.
		return renderReport(d.Out, cmd, *asJSON, core.Report{
			SchemaVersion: core.SchemaVersion,
			Version:       d.Version,
			Modules:       []core.ModuleReport{},
			Demo:          true,
		})
	}
	ctx := context.Background()
	reg := d.Build(o)
	reg.Prepare(ctx, cmd == "doctor") // unpacking has its own deadline and is not part of the overall one below
	dctx, dcancel := ctx, context.CancelFunc(func() {})
	if cmd != "tui" { // the TUI is interactive and has no overall deadline
		// detection may retry a slow tool once and wait for one still starting for the first time
		dctx, dcancel = d.withTimeout(cliTimeout + core.DetectRetryDeadline + core.PreparingWait)
	}
	var entries []core.Entry
	if !*asJSON && interactive(rawWriter(d.Out)) { // a person at a terminal waits (bounded) for tools still starting
		entries = reg.DetectSettled(dctx)
	} else { // JSON and pipes report "preparing" as it is, exit 0, at once
		entries = reg.Detect(dctx)
	}
	dcancel()
	if cmd != "tui" {
		var cancel context.CancelFunc
		ctx, cancel = d.withTimeout(cliTimeout)
		defer cancel()
	}
	if cmd == "tui" {
		if d.RunTUI == nil {
			return core.ExitFail
		}
		if err := d.RunTUI(tuiEntries(entries), strings.ToLower(*tab)); err != nil {
			fmt.Fprintf(d.Err, "tui: %v\n", err)
			return core.ExitFail
		}
		return core.ExitOK
	}
	var r core.Report
	switch cmd {
	case "version":
		r = core.VersionReport(d.Version, entries)
	case "doctor":
		r = core.DoctorReport(ctx, d.Version, entries)
		if !o.Demo && (o.ConfigFile != "" || (hasModuleID(entries, "config") && hasModuleID(entries, "install"))) {
			r.Modules = append(r.Modules, buildProbesDoctorModule(o.ConfigFile, d.getenv, nil))
		}
		r.Modules = append(r.Modules, factorySourceModules(ctx, factorySources(d, o))...)
	case "status":
		r = core.FleetStatusReport(ctx, d.Version, entries)
		if o.All {
			gctx, gcancel := d.withTimeout(globalTimeout)
			defer gcancel()
			g, code, ok := readGlobal(gctx, d, o, entries)
			if !ok {
				return code
			}
			wr := g.report(d.now(), o.Demo)
			r.Workspaces = &wr
			if r.Domains != nil { // Tasks is the one per-tracker domain: show the whole instead of one
				r.Domains.Tasks.Counts = wr.Totals
				r.Domains.Tasks.Workspaces = wr.Workspaces
				r.Domains.Tasks.Summary = fmt.Sprintf("%d workspaces, %d tasks, %d ready", len(wr.Workspaces), wr.Totals.Total, wr.Totals.Ready)
			}
		}
	}
	r.Demo, r.Verbose = o.Demo, *verbose
	return renderReport(d.Out, cmd, *asJSON, r)
}

func renderReport(w io.Writer, cmd string, asJSON bool, r core.Report) int {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(r)
	} else {
		renderText(w, cmd, r)
	}
	return r.ExitCode()
}

func renderText(w io.Writer, cmd string, r core.Report) {
	if cmd == "version" {
		fmt.Fprintf(w, "%s %s\n", brand.Name, r.Version)
		for _, m := range r.Modules {
			detail := m.Detection.Detail
			state := string(m.Detection.State)
			if m.Detection.State == core.Absent {
				detail = core.AbsentSentence(m.ID, detail)
				if core.IsAddonTool(m.ID) {
					state = "unavailable"
				}
			}
			fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("  %-12s %-11s %s", m.ID, state, strings.TrimSpace(m.Detection.Version+" "+detail)), " "))
		}
		if r.Addons != nil {
			fmt.Fprintf(w, "%s\n", r.Addons.Line)
		}
		return
	}
	if cmd == "doctor" {
		if r.Demo {
			fmt.Fprintln(w, "You're exploring sample data in demo mode.")
			fmt.Fprintf(w, "Run %s doctor outside demo mode to check your providers.\n", brand.Name)
			return
		}
		if r.Overview != nil {
			renderOverview(w, *r.Overview, r.Verbose)
		}
	}
	if len(r.Modules) == 0 && r.Domains == nil {
		fmt.Fprintln(w, "no Beads tools detected")
		return
	}
	if r.Domains != nil {
		renderDomains(w, *r.Domains)
		if r.Workspaces != nil {
			fmt.Fprintln(w)
			renderWorkspaces(w, *r.Workspaces)
		}
		if len(r.Modules) > 0 {
			fmt.Fprintln(w, "\nDetails")
		} else {
			fmt.Fprintln(w, "\nno Beads tools detected")
		}
	}
	if cmd == "doctor" {
		for _, sec := range core.Sections(r.Modules) { // one section per product part; a status word only when it is not fine
			title := sec.Title
			if word := sec.Word(); word != "" {
				title += " (" + word + ")"
			}
			fmt.Fprintf(w, "%s\n", title)
			nameW := 12
			for _, c := range sec.Checks {
				nameW = max(nameW, len(core.ProductCheckName(c.Name)))
			}
			for _, c := range sec.Checks {
				fmt.Fprintf(w, "  %-4s  %-*s %s\n", c.Status, nameW, core.ProductCheckName(c.Name), c.Detail)
				if c.Fix != "" {
					fmt.Fprintf(w, "        fix: %s\n", c.Fix)
				}
			}
		}
		return
	}
	for _, m := range r.Modules {
		fmt.Fprintf(w, "%s\n", core.ProductTitle(m.ID, m.Name))
		switch {
		case m.Status == nil:
			fmt.Fprintf(w, "  %s: %s\n", m.Detection.State, m.Detection.Detail)
		case m.Status.Unavailable != "":
			fmt.Fprintf(w, "  state unavailable: %s\n", m.Status.Unavailable)
		default:
			if m.Status.Source != "" {
				fmt.Fprintf(w, "  source: %s\n", m.Status.Source)
			}
			fmt.Fprintf(w, "  %s\n", m.Status.Summary)
			for _, l := range m.Status.Lines {
				fmt.Fprintf(w, "    %s\n", l)
			}
		}
	}
}

// tuiEntries is what the TUI is handed: every detected provider. Domains never disappear, so
// with nothing ready the TUI shows each one as not connected.
func tuiEntries(entries []core.Entry) []core.Entry { return entries }

// renderOverview is how doctor leads: ready or needs attention, then each domain and tool.
func renderOverview(w io.Writer, o core.Overview, verbose bool) {
	fmt.Fprintln(w, o.Headline)
	for _, a := range o.Attention {
		fmt.Fprintf(w, "  - %s\n", a)
	}
	if verbose || o.Addons.NeedsLook() {
		fmt.Fprintln(w, "\n"+o.Addons.Line)
		for _, id := range o.Addons.Unusable {
			if cmd := core.AddonInstallCommand(id); cmd != "" {
				fmt.Fprintf(w, "  Add %s with `%s`.\n", id, cmd)
			}
		}
	}
	fmt.Fprintln(w, "\nAreas")
	for _, d := range o.Domains {
		fmt.Fprintf(w, "  %-7s %s\n", d.Title, d.Line)
	}
	if verbose && len(o.Unreadable) > 0 {
		fmt.Fprintf(w, "\nProjects that could not be read (%d)\n", len(o.Unreadable))
		for _, u := range o.Unreadable {
			fmt.Fprintf(w, "  %s\n", u)
		}
	}
	if verbose && len(o.NotSetUp) > 0 {
		fmt.Fprintf(w, "\nProjects not set up on this machine (%d)\n", len(o.NotSetUp))
		for _, u := range o.NotSetUp {
			fmt.Fprintf(w, "  %s\n", u)
		}
	}
	// The add-on components stay out of sight unless one has a problem (the JSON report always lists them).
	show := verbose
	for _, t := range o.Tools {
		show = show || t.Note != ""
	}
	if show {
		fmt.Fprintln(w, "\nAdd-on components")
		for _, t := range o.Tools {
			path := t.Path
			if t.Where == string(core.SourceAddon) { // the installed copy is not a place a person uses
				path = ""
			}
			fmt.Fprintf(w, "  %-12s %-8s %s\n", t.ID, t.Label(), strings.TrimSpace(t.Version+"  "+path))
			if t.Note != "" {
				fmt.Fprintf(w, "    %s\n", t.Note)
			}
		}
	}
	fmt.Fprintln(w)
}
