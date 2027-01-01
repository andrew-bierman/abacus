// Package tui is the interactive shell: a tab per fleet domain, hosting its section, plus a header
// health indicator that opens Settings > Diagnostics. It renders core's typed reports and holds no
// business logic.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

// tab is one header entry: a fleet domain. Every domain always has a section: one
// with no provider shows "not connected" and how to connect instead of disappearing.
type tab struct {
	name string
	sec  section
	host wsHost // the section that hosts the workspace layer, when it does
}

// Model is the shell.
type Model struct {
	sessionID uint64 // monotonic identity of this session: everything async is tagged with it
	tabs      []tab
	entries   []core.Entry // what the header health read looks at
	sel       int
	home      *homeSection // the first screen (home_section.go); nil when this cockpit has none
	atHome    bool         // it is shown instead of the selected tab
	tabAsked  bool         // the person named a tab to open
	tabSpans  []span       // the columns of each tab label on the header row, from the last render
	w, h      int
	th        Theme
	help      help.Model
	showHelp  bool

	search     *searchOverlay // global search (ctrl+k) while it is open
	searchHist core.SearchHistory
	note       string // one footer line after a jump that needed saying something
	updateFn   func(context.Context) string
	updateText string // the footer's "update available" line, once known

	prompt      *prompt // the `:` command prompt while it is open (prompt.go)
	promptHist  []string
	over        *viewer                   // the describe or JSON panel while it is open (describe.go)
	helpOff     int                       // scroll of the help overlay
	boardTarget string                    // where the Board writes to, for the header context (never a credential)
	hosts       []wsHost                  // the sections that host the workspace layer, found by their tag
	build       func(d core.DomainID) tab // builds one tab's section; the settings overlay uses it to show a tab again
	audit       core.Audit                // where settings changes are recorded
	cfgStore    core.ConfigStore          // the global settings file the overlay writes
	cwd         func() string             // the folder whose project file is the project level
	settings    *settingsOverlay          // the `,` settings overlay while it is open (settings_overlay.go)
	watch       *wsWatch                  // the workspace change feed; nil without one
	left        []*wsWatch                // the feeds of sessions switched away from: told to end, waited for in Close
	quiet       time.Time                 // when the last key came or a question appeared (answer.go)
	asking      bool                      // a question y would answer was on screen after the last message
	answerAfter time.Duration             // how long after quiet a y counts
	rebuilt     int                       // how often settings rebuilt tabs; new sections take their generation from it

	setup       *core.Setup    // the first-run setup the welcome screen reads and applies through
	welcome     *welcomeScreen // the first-run screen while it is open (welcome.go)
	welcomeSeen bool           // it has opened once this session: it never opens by itself again
	handoff     func(argv []string) tea.Cmd
	opts        []Option // what built this model, so a switch of data rebuilds it the same way
	demoEntries func() []core.Entry
	liveEntries func() []core.Entry // your own providers, when the session began on demo data
	keptLive    []core.Entry        // your own providers, kept while demo data shows

	ui          core.UIConfig  // what the user left out (settings: ui.*), already normalized
	doctor      *doctorSection // the Diagnostics pane of Settings; opened by D, :doctor, search or `tui --tab doctor`
	health      healthMsg      // the header indicator; level "" until the first read arrives (never in a demo)
	healthSeq   int            // the newest read or Doctor report: an older read that lands later is dropped
	healthBusy  bool           // a header read is in flight: the tick never starts a second
	healthAgain bool           // something asked for a read while one was in flight: one more follows it
	readHealth  func(context.Context, []core.Entry) (core.HealthLevel, int)
}

// config is what Options set before the sections are built.
type config struct {
	th              Theme
	snaps           core.SnapshotStore // WithSnapshotStore
	audit           core.Audit
	setup           *core.Setup
	fullView        func(dir string) tea.Cmd
	fullViewSet     bool // WithFullView was given, so a demo session leaves it alone
	history         core.SearchHistory
	historySet      bool
	treeState       *core.TreeState // where the Tasks tree keeps its folds; nil keeps them for the session only
	filters         core.SavedFilters
	filtersSet      bool
	recents         core.RecentTrackers
	recentsSet      bool
	switcher        *core.Switcher // tests inject one; the default is built from the Tasks provider
	tab             string         // the tab shown first ("" is the first one)
	ui              core.UIConfig  // what to leave out; read from the settings unless WithUI gave it
	uiSet           bool
	store           core.ConfigStore // the global settings file; the default path when zero
	agent           func() []string
	handoverMachine string                       // Atuin @host for the Agents tab's handover; empty uses a preset's Machine
	updateHint      func(context.Context) string // the one-line "update available" text, or ""; nil never looks
	cwd             func() string                // the folder "work on this" opens its terminal in
	// where gives the global view its folders; nil reads the roots setting and ABACUS_ROOTS. Tests and the
	// demo set it (the demo scans nothing, so any folder will do).
	where                func() ([]string, []string, error)
	demoEntries          func() []core.Entry
	liveEntries          func() []core.Entry
	readProbeCards       func(context.Context) []*probes.CardPayload
	readFactoryTasks     func(context.Context) core.TaskSnapshot
	readFactoryHostSpend func(context.Context) map[string]string
	factorySources       func() []core.FactorySource // adapters the Factory tab reads beside factoryAdapter
	factoryAdapter       func() []string             // resolves the factory.v1 adapter argv; nil means the registry Queues read
	home                 func(core.Audit) PullClient // WithHome; nil means no home screen
	sessionID            uint64                      // internal: set by adopt so a rebuilt model has a strictly newer ID
}

// withSessionID sets the model's session identity (used when a switch rebuilds the cockpit).
func withSessionID(id uint64) Option { return func(c *config) { c.sessionID = id } }

// Option customises the shell.
type Option func(*config)

// WithTheme replaces the default (terminal-detected) theme.
func WithTheme(t Theme) Option { return func(c *config) { c.th = t } }

// WithAudit sets where Tasks writes are audited (default: the abacus state dir).
func WithAudit(a core.Audit) Option { return func(c *config) { c.audit = a } }

// WithTreeState sets where the Tasks tree keeps its fold choices (default: the abacus state dir; a
// demo session keeps them for the session only).
func WithTreeState(t *core.TreeState) Option { return func(c *config) { c.treeState = t } }

// WithTab shows the named tab (board, tasks, leases, queues or agents) first; "doctor" (or "diagnostics") opens Settings > Diagnostics over the first tab. An unknown name is ignored.
func WithTab(name string) Option { return func(c *config) { c.tab = strings.ToLower(name) } }

// WithUI sets what the cockpit leaves out (tabs, Tasks views, footer hints, Doctor wording, columns). Without
// it the settings are read: the project file over the global one. A demo session shows everything.
func WithUI(u core.UIConfig) Option { return func(c *config) { c.ui, c.uiSet = u, true } }

// WithConfigStore replaces the global settings file the cockpit reads its interface settings from and writes
// them to (tests inject a temporary one).
func WithConfigStore(s core.ConfigStore) Option { return func(c *config) { c.store = s } }

// WithAgentCommand replaces how the configured agent command is read (tests inject one; the default
// reads the abacus config each time "work on this" is pressed, so a change needs no restart).
func WithAgentCommand(f func() []string) Option { return func(c *config) { c.agent = f } }

// WithHandoverMachine sets the Atuin @host branch the Agents tab hands a session to. Without it the
// ABACUS_HANDOVER_MACHINE environment variable (read when the model is built) and then the active
// preset's own Machine are used; empty keeps the handover on this machine.
func WithHandoverMachine(machine string) Option {
	return func(c *config) { c.handoverMachine = strings.TrimSpace(machine) }
}

// WithUpdateHint asks f, once in the background after the cockpit starts, for the one line to show on the footer when a
// newer release exists ("" shows nothing). A demo session never asks.
func WithUpdateHint(f func(context.Context) string) Option {
	return func(c *config) { c.updateHint = f }
}

// WithWorkDir replaces where "work on this" opens its terminal (the default is the current folder).
func WithWorkDir(f func() string) Option { return func(c *config) { c.cwd = f } }

// WithSetup replaces the first-run setup (tests inject one over fakes; the default is built
// from the detected modules and the standard abacus paths).
func WithSetup(s *core.Setup) Option { return func(c *config) { c.setup = s } }

// WithFullView replaces the handoff to the full interactive view (tests inject a fake;
// the default probes for it and runs it only on an explicit keypress).
func WithFullView(f func(dir string) tea.Cmd) Option {
	return func(c *config) { c.fullView, c.fullViewSet = f, true }
}

// WithProbeCards registers a custom abacus.card.v1 probe card feed, adding a dedicated
// Cards tab rendered natively by RenderProbeCardWithTheme.
func WithProbeCards(read func(context.Context) []*probes.CardPayload) Option {
	return func(c *config) { c.readProbeCards = read }
}

// WithFactoryTasks registers an additional TaskSnapshot feed (such as [[hub.hosts]] peers)
// surfaced in the Factory tab alongside Queues and Agents.
func WithFactoryTasks(read func(context.Context) core.TaskSnapshot) Option {
	return func(c *config) { c.readFactoryTasks = read }
}

// WithFactoryHostSpend registers a per-host spend summary map (such as [[hub.hosts]] /spend)
// surfaced on FactoryHostLane headers in the Factory tab.
func WithFactoryHostSpend(read func(context.Context) map[string]string) Option {
	return func(c *config) { c.readFactoryHostSpend = read }
}

// WithFactoryAdapter resolves the factory.v1 adapter argv for the Factory
// and Queues tabs (app.LambeAdapterArgv in production). Without it the tabs
// read the registry Queues provider and writes have no actor.
func WithFactoryAdapter(f func() []string) Option {
	return func(c *config) { c.factoryAdapter = f }
}

// WithFactorySources resolves the adapters the Factory tab reads beside the
// one WithFactoryAdapter gives it (app.FactorySources in production). It is
// asked on every refresh, so one that starts later shows up by itself.
func WithFactorySources(f func() []core.FactorySource) Option {
	return func(c *config) { c.factorySources = f }
}

// factoryAdapterArgv is the resolved adapter argv, or nil when no resolver
// is set or it found no adapter.
func (c *config) factoryAdapterArgv() []string {
	if c.factoryAdapter == nil {
		return nil
	}
	return c.factoryAdapter()
}

// New builds the cockpit from detection entries.
func New(entries []core.Entry, opts ...Option) *Model {
	return NewWithHandoff(entries, execHandoff, opts...)
}

// NewWithHandoff injects how a command is handed the terminal (default: run it in place).
func NewWithHandoff(entries []core.Entry, handoff func(argv []string) tea.Cmd, opts ...Option) *Model {
	cfg := &config{th: DefaultTheme(), fullView: defaultFullView, agent: agentCommand, handoverMachine: strings.TrimSpace(os.Getenv("ABACUS_HANDOVER_MACHINE")), cwd: func() string { d, _ := os.Getwd(); return d }}
	for _, o := range opts {
		o(cfg)
	}
	if !cfg.historySet { // a demo session keeps no history; any other uses the state dir
		cfg.history = core.DefaultSearchHistory()
		if c, err := (core.ConfigStore{Path: configPath()}).Load(); isDemo(entries) || (err == nil && c.SearchHistory == "off") {
			cfg.history = core.SearchHistory{}
		}
	}
	if cfg.store.Path == "" {
		cfg.store = core.ConfigStore{Path: configPath()}
	}
	if !cfg.uiSet && !isDemo(entries) {
		cwd, _ := os.Getwd()
		if cfg.cwd != nil {
			cwd = cfg.cwd()
		}
		if eff, err := core.LoadEffective(cfg.store, cwd); err == nil {
			cfg.ui = eff.Config.UI
		}
	}
	cfg.ui = cfg.ui.Normalized()
	if !cfg.filtersSet && !isDemo(entries) {
		cfg.filters = core.DefaultSavedFilters()
	}
	if !cfg.recentsSet && !isDemo(entries) {
		cfg.recents = core.DefaultRecentTrackers()
	}
	if cfg.where == nil && isDemo(entries) {
		cfg.where = func() ([]string, []string, error) { return []string{"/demo/projects"}, nil, nil }
	}
	id := cfg.sessionID
	if id == 0 {
		id = nextSessionID(0)
	}
	m := &Model{th: cfg.th, searchHist: cfg.history, ui: cfg.ui, cfgStore: cfg.store, cwd: cfg.cwd, setup: cfg.setup,
		answerAfter: answerAfter, handoff: handoff, opts: opts, demoEntries: cfg.demoEntries, liveEntries: cfg.liveEntries, sessionID: id}
	if !isDemo(entries) {
		m.updateFn = cfg.updateHint
	}
	m.help = newHelp(m.th)
	prov := core.ResolveProviders(entries)
	if prov.BoardWriter != nil {
		m.boardTarget = prov.BoardWriter.Target()
	}
	if isDemo(entries) && !cfg.fullViewSet {
		cfg.fullView = demoFullView
	}
	if cfg.audit == nil {
		cfg.audit = auditFor(entries)
	}
	cfg.audit = core.WithVia(cfg.audit, core.ViaTUI)
	if cfg.treeState == nil && !isDemo(entries) {
		cfg.treeState = core.DefaultTreeState()
	}
	if cfg.setup == nil {
		o := core.DefaultSetupOptions()
		o.Audit = cfg.audit
		cfg.setup = core.NewSetup(entries, o)
	}
	m.setup = cfg.setup
	var present []core.Entry
	for _, e := range entries {
		if e.Detection.State != core.Absent {
			present = append(present, e)
		}
	}
	m.audit = cfg.audit
	// Lambe is read through the Queues provider, which merges several daemons and other hosts; its
	// adapter answers for one daemon.
	adapterArgv := cfg.factoryAdapterArgv()
	readQueues := func(ctx context.Context, now time.Time) (core.FactoryInput, []core.FactorySourceRead) {
		in, failed, live := core.ReadFactoryQueues(ctx, entries, now)
		if !live && !isDemo(entries) && len(adapterArgv) > 0 { // no daemon to read: lambe itself may still know its runs
			if got, ok := readFactoryAdapterInput(ctx, adapterArgv, now); ok {
				return got, failed
			}
		}
		return in, failed
	}
	viaProvider := isDemo(entries) || len(adapterArgv) == 0 || core.BuiltinAdapter(adapterArgv) == "lambe"
	m.build = func(d core.DomainID) tab {
		sec := domainSection(d, prov, handoff, cfg, entries)
		if d == core.DomainAgents {
			ag := newAgentsSection(func(ctx context.Context) core.AgentsReport { return core.ReadAgents(ctx, entries) })
			ag.withHandover(handoff, cfg.handoverMachine)
			ag.demo = isDemo(entries)
			sec = ag
		}
		if d == core.DomainFactory {
			read := readQueues
			if !viaProvider {
				read = nil
			}
			fs := newFactorySection(read, func(ctx context.Context) core.AgentsReport { return core.ReadAgents(ctx, entries) }, cfg.readFactoryTasks, handoff, isDemo(entries), adapterArgv)
			fs.readHostSpend = cfg.readFactoryHostSpend
			fs.audit = cfg.audit
			fs.sources = cfg.factorySources
			sec = fs
		}
		var host wsHost
		if h, ok := sec.(wsHost); ok { // the optional workspace layer; never runs without a key
			l := newWsLayer(string(d), prov.Workspace, isDemo(entries), handoff)
			l.session = m.sessionID
			l.attach(prov, cfg.audit, cfg.agent, cfg.cwd)
			h.setWorkspace(l)
			host = h
		}
		if prov.Guiders[d] != nil && d != core.DomainBoard {
			sec = newGuidedSection(d, sec, cfg.setup)
		}
		tagSectionSession(sec, m.sessionID)
		return tab{name: d.Title(), sec: sec, host: host}
	}
	for _, d := range core.DomainOrder {
		if cfg.ui.TabHidden(string(d)) { // a hidden tab is not built: nothing of it is read or polled
			continue
		}
		m.tabs = append(m.tabs, m.build(d))
	}
	if cfg.readProbeCards != nil {
		ps := newProbeCardsSection(cfg.readProbeCards)
		ps.handoff = handoff
		ps.demo = isDemo(entries)
		tagSectionSession(ps, m.sessionID)
		m.tabs = append(m.tabs, tab{name: "Cards", sec: ps})
	}
	if cfg.home != nil && len(m.tabs) > 0 {
		sources := cfg.factorySources
		if isDemo(entries) {
			sources = nil
		} else if !viaProvider { // another adapter stands in for lambe: read what it claims, beside the rest
			sources = func() []core.FactorySource {
				out := []core.FactorySource{core.NewFactorySource(adapterArgv)}
				if cfg.factorySources != nil {
					out = append(out, cfg.factorySources()...)
				}
				return out
			}
		}
		var client PullClient
		if !isDemo(entries) {
			client = cfg.home(cfg.audit)
		}
		m.home = newHomeSection(readHomeLocal(readQueues, sources, func(ctx context.Context) core.AgentsReport { return core.ReadAgents(ctx, entries) }), client, adapterArgv, cfg.audit, isDemo(entries))
		m.home.SetTheme(m.th)
		tagSectionSession(m.home, m.sessionID)
		m.atHome = cfg.tab == "" || cfg.tab == homeTab
		m.tabAsked = !m.atHome
		if m.atHome { // v opens the first view that has something to show
			m.sel = max(slices.IndexFunc(m.tabs, func(t tab) bool { _, off := inner(t.sec).(*notConnectedSection); return !off }), 0)
		}
	}
	m.syncHosts()
	m.doctor = newDoctorSection(present)
	m.doctor.th = m.th
	m.entries = entries
	m.readHealth = func(ctx context.Context, en []core.Entry) (core.HealthLevel, int) {
		return core.BuildOverview(ctx, en).Health()
	}
	startDiag := strings.EqualFold(cfg.tab, "doctor") || strings.EqualFold(cfg.tab, "diagnostics") // `tui --tab doctor`
	if startDiag {
		m.openSettings()
		m.settings.pane = paneDiagnostics
	}
	for _, t := range m.tabs {
		t.sec.SetTheme(m.th)
	}
	for i, t := range m.tabs {
		if cfg.tab != "" && strings.EqualFold(t.name, cfg.tab) {
			m.sel = i
		}
	}
	if cfg.tab != "" && !startDiag && cfg.ui.TabHidden(cfg.tab) {
		m.note = core.DomainID(cfg.tab).Title() + " is hidden by your settings (ui.hidden_tabs)"
	}
	if prov.Watcher != nil && !isDemo(entries) {
		m.watch = newWsWatch(prov.Watcher)
	}
	return m
}

// domainSection picks the section for a domain: the real one when a provider is usable,
// otherwise the not-connected one.
func domainSection(d core.DomainID, p core.Providers, handoff func([]string) tea.Cmd, cfg *config, entries []core.Entry) section {
	switch d {
	case core.DomainBoard:
		if p.Board != nil {
			board := newBoardSection(p.Board).withWriter(p.BoardWriter, cfg.audit)
			board.fil.store = cfg.filters
			board.fil.store.Board = true
			return board
		}
	case core.DomainTasks:
		if p.Tasks != nil {
			return newTasksSection(p, cfg)
		}
	case core.DomainLeases:
		if p.Leases != nil {
			return newLeasesSection(func(ctx context.Context) leasesRead { return readLeases(ctx, p.Leases) })
		}
	case core.DomainQueues:
		if p.Queues != nil {
			return newLambeSection(queuesReaderFor(entries, cfg.factoryAdapterArgv()), isDemo(entries), handoff)
		}
	}
	h, ok := p.Missing[d]
	if !ok { // a provider exists but this front-end has no renderer for it
		h = core.Header{Domain: d, Title: d.Title(), State: core.NotConnected, Reason: "no view for this provider", HowToConnect: core.DomainProblem(d, "")}
	}
	var fv func(string) tea.Cmd
	if d == core.DomainTasks {
		fv = cfg.fullView
	}
	return newNotConnectedSection(h, fv)
}

// defaultFullView probes for the full-view tool and, only if it answers, hands it the
// terminal in dir. It runs only from an explicit keypress, never at startup or in tests.
func defaultFullView(dir string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
		bin, err := core.ProbeFullView(ctx, exec.LookPath, core.ExecRunner{})
		cancel()
		if err != nil {
			return fullViewDoneMsg{err: err}
		}
		c := exec.Command(bin)
		c.Dir = dir
		return tea.ExecProcess(c, func(err error) tea.Msg { return fullViewDoneMsg{err: err} })()
	}
}

// fullViewDoneMsg reports how the full-view handoff ended; a non-nil err is shown to the user.
type fullViewDoneMsg struct{ err error }

// execHandoff runs argv with the terminal, returning to the TUI when it exits. It is only
// reached from an explicit keypress in a section.
func execHandoff(argv []string) tea.Cmd {
	return tea.ExecProcess(exec.Command(argv[0], argv[1:]...), func(err error) tea.Msg { return handoffDoneMsg{err: err} })
}

// handoffDoneMsg reports how a terminal handoff ended; a non-nil err is shown to the user.
type handoffDoneMsg struct{ err error }

// Seams for tests: Run must probe the terminal background before Bubble Tea takes the input.
var (
	probeBackground = lipgloss.HasDarkBackground
	startProgram    = func(m tea.Model, opts ...tea.ProgramOption) error {
		_, err := tea.NewProgram(m, opts...).Run()
		return err
	}
)

// Run starts the program on the alternate screen. Adaptive colors query the terminal for its
// background the first time they render; doing that once here, before Bubble Tea owns stdin,
// keeps the reply from being read as keystrokes.
func Run(entries []core.Entry, tab string, opts ...Option) error {
	probeBackground()
	m := New(entries, append([]Option{WithTab(tab)}, opts...)...)
	defer m.Close()
	return runWithStatus(m, programOptions()...)
}

// programStatus is what the Rex tab header shows: blocked when Queues has runs that need a person or
// the Doctor indicator is red, working while a read is in flight, otherwise idle.
func (m *Model) programStatus() progStatus {
	busy := m.healthBusy
	if m.atHome {
		if n := len(m.home.data.Needs); n > 0 {
			return progStatus{"blocked", "question", fmt.Sprintf("%d need attention", n)}
		}
		busy = busy || !m.home.loaded
	}
	for _, t := range m.tabs {
		if l, ok := inner(t.sec).(*lambeSection); ok {
			if n := len(l.view.Attention); n > 0 {
				return progStatus{"blocked", "question", fmt.Sprintf("%d need attention", n)}
			}
			busy = busy || l.busy
		}
		if f, ok := inner(t.sec).(*factorySection); ok {
			if n := f.snap.NeedsYouCount; n > 0 {
				return progStatus{"blocked", "question", fmt.Sprintf("%d need attention", n)}
			}
			busy = busy || f.busy
		}
	}
	switch {
	case m.health.level == core.HealthBlocked:
		return progStatus{"blocked", "question", "Doctor needs attention"}
	case busy:
		return progStatus{state: "working", msg: "Refreshing"}
	}
	return progStatus{state: "idle"}
}

// Close stops what the shell started in the background (the workspace change feed and the command
// it runs). It is safe to call more than once.
func (m *Model) Close() {
	m.watch.end()
	for _, w := range append(m.left, m.watch) {
		w.stop()
	}
	m.left = nil
}

// agentCommand reads the configured agent command from the abacus config.
func agentCommand() []string {
	c, _ := core.ConfigStore{Path: configPath()}.Load()
	return c.AgentCommand
}

// step is the next tab from index from in direction dir (wrapping).
func (m *Model) step(from, dir int) int {
	n := len(m.tabs)
	return ((from+dir)%n + n) % n
}

// syncHosts lists the sections that host the workspace layer, from the tabs there are.
func (m *Model) syncHosts() {
	m.hosts = m.hosts[:0]
	for _, t := range m.tabs {
		if t.host != nil {
			m.hosts = append(m.hosts, t.host)
		}
	}
}

func (m *Model) active() section {
	if m.atHome {
		return m.home
	}
	return m.tabs[m.sel].sec
}

// homeTab is the name that opens the home screen, beside the names of the tabs.
const homeTab = "home"

// goHome shows the home screen.
func (m *Model) goHome() tea.Cmd {
	if m.home == nil || m.atHome {
		return nil
	}
	if d, ok := m.active().(deactivator); ok {
		d.deactivate()
	}
	m.atHome = true
	return m.home.activate()
}

func (m *Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	for i, t := range m.tabs {
		cmds = append(cmds, t.sec.Init())
		if d, ok := t.sec.(deactivator); ok && (i != m.sel || m.atHome) { // a tab that starts hidden does not poll until shown
			d.deactivate()
		}
	}
	if a, ok := m.active().(activator); ok {
		cmds = append(cmds, a.activate())
	}
	cmds = append(cmds, m.watch.start())
	if m.updateFn != nil {
		f := m.updateFn
		cmds = append(cmds, func() tea.Msg { return updateHintMsg(f(context.Background())) })
	}
	if m.diagnosticsOpen() {
		cmds = append(cmds, m.doctor.open())
	} else if !isDemo(m.entries) && !m.ui.ViewHidden("welcome") {
		cmds = append(cmds, m.welcomeCmd(false))
	}
	return tea.Batch(append(cmds, m.healthCmd(), m.healthTick())...)
}

// healthEvery is how often the header indicator is read again while the shell is idle: an external
// fix (a tracker created in another terminal) shows up within this long.
var healthEvery = 30 * time.Second

// updateHintMsg is the answer of the background update check ("" when there is nothing to say).
type updateHintMsg string

// healthTickMsg is the timer that re-reads the header health.
type healthTickMsg struct{ session uint64 }

func (m *Model) healthTick() tea.Cmd {
	if m.doctor.demo {
		return nil
	}
	session := m.sessionID
	return tea.Tick(healthEvery, func(time.Time) tea.Msg { return healthTickMsg{session: session} })
}

// healthCmd reads the header indicator's summary in the background, one read at a time. A demo session
// has no diagnostics to show: Doctor explains sample data instead.
func (m *Model) healthCmd() tea.Cmd {
	if m.doctor.demo {
		return nil
	}
	if m.healthBusy {
		m.healthAgain = true
		return nil
	}
	m.healthBusy = true
	m.healthSeq++
	seq, entries, read, session := m.healthSeq, m.entries, m.readHealth, m.sessionID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), doctorTimeout)
		defer cancel()
		lvl, n := read(ctx, entries)
		return healthMsg{level: lvl, n: n, seq: seq, session: session}
	}
}

// healthQuiet is whether the tick may read now: not while a confirm screen, a form or a plan is up.
func (m *Model) healthQuiet() bool {
	return !m.active().Capturing() && !m.layerModal()
}

// bodySize is the room left for a section between header and footer.
func (m *Model) bodySize() (int, int) {
	h := 0
	if m.h > 0 {
		h = max(0, m.h-m.headerHeight()-1)
	}
	return m.width(), h
}

func (m *Model) width() int {
	if m.w <= 0 {
		return defaultWidth
	}
	return m.w
}

// headerHeight is the tab line, plus a rule when there is height to spare.
func (m *Model) headerHeight() int {
	if m.h == 0 || m.h >= hRule {
		return 2
	}
	return 1
}

// goTo selects tab i if it is selectable, returning the section's lazy-load command.
func (m *Model) goTo(i int) tea.Cmd {
	if i < 0 || i >= len(m.tabs) {
		return nil
	}
	if d, ok := m.active().(deactivator); ok && (m.atHome || m.sel != i) {
		d.deactivate()
	}
	m.atHome = false
	m.sel = i
	if a, ok := m.tabs[i].sec.(activator); ok {
		return a.activate()
	}
	return nil
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// A result or timer from a session the cockpit has left must not touch the current one.
	if m.staleSession(msg) {
		return m, nil
	}
	// A search jump can change both tab and selection. Only the final row was visible.
	defer m.markVisibleBoardSeen()
	defer m.noteQuestion()
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		bw, bh := m.bodySize()
		m.doctor.resize(tea.WindowSizeMsg{Width: bw, Height: bh})
		return m, m.broadcast(tea.WindowSizeMsg{Width: bw, Height: bh})
	case tea.KeyMsg:
		if m.tooSoon(msg) {
			return m, nil
		}
		if isBurst(msg) {
			return m.burst(msg)
		}
		return m.key(msg)
	case tea.MouseMsg:
		return m.mouse(msg)
	case welcomeMsg:
		m.welcomeRead(msg)
		return m, nil
	case welcomeAppliedMsg:
		return m.welcomeApplied(msg)
	case sessionMsg:
		if msg.from != 0 && msg.from != m.sessionID { // a switch asked from a session we have left
			return m, nil
		}
		return m.adopt(msg.entries)
	case doctorMsg:
		m.doctor.Update(msg)
		if ov := msg.report.Overview; ov != nil && msg.seq == m.doctor.seq { // the fuller read keeps the indicator honest
			m.health.level, m.health.n = ov.Health()
			m.healthSeq++ // and outranks any header read still in flight
		}
		return m, nil
	case serviceReloadedMsg: // Doctor is a pane, not a tab, so the broadcast below never reaches it
		_, c := m.doctor.Update(msg)
		return m, c
	case healthMsg:
		m.healthBusy = false
		if msg.seq == m.healthSeq { // a read that a newer one overtook is dropped
			m.health = msg
		}
		if m.healthAgain {
			m.healthAgain = false
			return m, m.healthCmd()
		}
		return m, nil
	case updateHintMsg:
		m.updateText = string(msg)
		return m, nil
	case healthTickMsg:
		if m.healthQuiet() {
			return m, tea.Batch(m.healthCmd(), m.healthTick())
		}
		return m, m.healthTick()
	case fullViewDoneMsg:
		// Only the visible tab shows the notice: the other tab with a handoff would repeat it.
		_, c := m.active().Update(msg)
		return m, c
	case factoryJumpMsg:
		return m, m.jumpFromFactory(msg)
	case wsChangedMsg: // the change feed: read again now, and wait for the next change
		if msg.from != nil && msg.from != m.watch { // the feed of a session left behind: it has no reader any more
			return m, nil
		}
		return m, tea.Batch(m.watch.wait(), m.refreshWorkspace())
	case wsActionMsg:
		if h := m.hostFor(msg.tag); h != nil {
			return m, h.layer().receiveAction(msg, h)
		}
		return m, nil
	case wsOutputMsg:
		if h := m.hostFor(msg.tag); h != nil {
			h.layer().receiveOutput(msg)
			if h == m.activeHost() { // the selection may have moved while this was read: then the new row is next
				return m, h.layer().captureCmd(h, false)
			}
		}
		return m, nil
	}
	// Async results and ticks go to every section; each ignores message types it does not own.
	cmd := m.broadcast(msg)
	if a, ok := msg.(setupAppliedMsg); ok && a.err == nil { // a setup step changes what needs attention
		cmd = tea.Batch(cmd, m.healthCmd())
	}
	if wm, ok := msg.(workspaceMsg); ok {
		if h := m.hostFor(wm.tag); h != nil && h.layer().again {
			h.layer().again = false
			cmd = tea.Batch(cmd, h.layer().fetch(h.wsItems()))
		}
	}
	if wm, ok := msg.(workspaceMsg); ok { // a read of where things live arrived: the shown terminal's output is read with it
		if h := m.hostFor(wm.tag); h != nil && h == m.activeHost() {
			cmd = tea.Batch(cmd, h.layer().captureCmd(h, true))
		}
	}
	if m.search != nil {
		m.search.refresh(m) // an async read may have changed what search sees; never rebuilt in View
	}
	return m, cmd
}

// activeHost is the visible section when it hosts the workspace layer and is not behind a setup guard.
func (m *Model) activeHost() wsHost {
	h, _ := inner(m.active()).(wsHost)
	return h
}

// jumpFromFactory opens the domain tab that owns a Factory selection (trying preferred targets
// in order, e.g. Tasks then Queues, or Agents) and focuses the matching row via jumper.
func (m *Model) jumpFromFactory(msg factoryJumpMsg) tea.Cmd {
	fallbackTab := -1
	fallbackNote := ""
	for _, target := range msg.targets {
		wantName := target.Domain.Title()
		for i, t := range m.tabs {
			if t.name != wantName {
				continue
			}
			j, ok := t.sec.(jumper)
			if !ok {
				if fallbackTab < 0 {
					fallbackTab = i
					fallbackNote = t.name + " is not connected."
				}
				break
			}
			res, note := j.jumpTo(target)
			if res != jumpGone {
				cmd := m.goTo(i)
				switch res {
				case jumpCleared:
					m.note = "Cleared the filter in " + t.name + " so " + san(msg.label) + " shows."
				default:
					m.note = note
				}
				return cmd
			}
			if fallbackTab < 0 {
				fallbackTab = i
				fallbackNote = san(msg.label) + " is not yet loaded in " + t.name + ". Refresh with r."
			}
			break
		}
	}
	if fallbackTab >= 0 {
		cmd := m.goTo(fallbackTab)
		m.note = fallbackNote
		return cmd
	}
	m.note = "No connected tab for " + san(msg.label) + "."
	return nil
}

// hostFor is the section whose layer carries tag.
func (m *Model) hostFor(tag string) wsHost {
	for _, h := range m.hosts {
		if h.layer() != nil && h.layer().tag == tag {
			return h
		}
	}
	return nil
}

// refreshWorkspace reads where things live again for the visible section.
func (m *Model) refreshWorkspace() tea.Cmd {
	if h := m.activeHost(); h != nil {
		return h.layer().fetch(h.wsItems())
	}
	return nil
}

// layerModal reports that the visible section's workspace layer has a plan on screen.
func (m *Model) layerModal() bool {
	h := m.activeHost()
	return h != nil && h.layer().modal()
}

// sectionBindings are the visible section's keys plus those of its workspace actions; while a plan
// is on screen they are only the plan's own.
func (m *Model) sectionBindings() []key.Binding {
	b := m.active().Bindings()
	if h := m.activeHost(); h != nil {
		if l := h.layer(); l.modal() {
			return l.modalBindings()
		} else {
			b = append(append([]key.Binding(nil), b...), l.actionBindings(h)...)
		}
	}
	return b
}

func (m *Model) markVisibleBoardSeen() {
	if tooSmall(m.width(), m.h) || m.welcome != nil || m.search != nil || m.over != nil || m.settings != nil || m.showHelp {
		return
	}
	if b, ok := inner(m.active()).(*boardSection); ok {
		b.markSeen()
	}
}

func (m *Model) broadcast(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	if m.home != nil {
		_, c := m.home.Update(msg)
		cmds = append(cmds, c)
	}
	for _, t := range m.tabs {
		_, c := t.sec.Update(msg)
		cmds = append(cmds, c)
	}
	return tea.Batch(cmds...)
}

func (m *Model) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	sec := m.active()
	if key.Matches(k, keyQuit) && (k.String() == "ctrl+c" || !(sec.Capturing() || m.search != nil || m.prompt != nil || m.over != nil || m.settings != nil || m.layerModal())) {
		return m, tea.Quit
	}
	hidden := tooSmall(m.width(), m.h) // the section is not drawn, so it must not act on keys
	m.note = ""
	if m.welcome != nil {
		return m.welcomeKey(k, hidden)
	}
	if m.search != nil {
		return m.searchKey(k, hidden)
	}
	if m.prompt != nil {
		return m.promptKey(k, hidden)
	}
	if m.over != nil {
		return m.viewerKey(k, hidden)
	}
	if m.settings != nil {
		return m.settingsKey(k, hidden)
	}
	if h := m.activeHost(); h != nil && !hidden && !m.showHelp {
		l := h.layer()
		if l.modal() { // a plan is on screen: y, n and s are its keys, and nothing else acts
			return m, l.modalKey(k)
		}
		if !sec.Capturing() {
			if cmd, ok := l.actionKey(k, h); ok {
				return m, cmd
			}
		}
	}
	if sec.Capturing() {
		if hidden {
			return m, nil
		}
		_, cmd := sec.Update(k)
		return m, cmd
	}
	if m.showHelp {
		switch {
		case key.Matches(k, keyHelp) || key.Matches(k, keyBack):
			m.showHelp = false
		case k.Type == tea.KeyUp || k.String() == "k":
			m.helpOff = max(m.helpOff-1, 0)
		case k.Type == tea.KeyDown || k.String() == "j":
			m.helpOff++
		}
		return m, nil
	}
	switch {
	case key.Matches(k, keyHelp):
		m.showHelp, m.helpOff = true, 0
	case key.Matches(k, keySearch) && !hidden && !m.ui.ViewHidden("search"):
		return m, m.openSearch()
	case key.Matches(k, keyPrompt) && !hidden:
		m.openPrompt()
	case key.Matches(k, keyOpenSettings) && !hidden:
		m.openSettings()
	case key.Matches(k, keyDoctor) && !hidden:
		return m, m.openDoctor()
	case key.Matches(k, m.demoKey()) && !hidden:
		return m, m.switchSession(!isDemo(m.entries))
	case key.Matches(k, keyDescribe, keyJSON) && !hidden && m.describes():
		m.openViewer(key.Matches(k, keyJSON))
	case m.home != nil && key.Matches(k, keyHome):
		return m, m.goHome()
	case m.atHome && key.Matches(k, keyHomeViews, keyNext):
		return m, m.goTo(m.sel)
	case m.atHome && key.Matches(k, keyHomeFind) && !hidden && !m.ui.ViewHidden("search"):
		return m, m.openSearch()
	case key.Matches(k, keyNext):
		return m, m.goTo(m.step(m.sel, 1))
	case key.Matches(k, keyPrev):
		return m, m.goTo(m.step(m.sel, -1))
	case key.Matches(k, keyJump):
		return m, m.goTo(int(k.Runes[0] - '1'))
	default:
		if hidden {
			return m, nil
		}
		_, cmd := sec.Update(k)
		if h := m.activeHost(); h != nil { // a new row may have a terminal to read
			cmd = tea.Batch(cmd, h.layer().captureCmd(h, false))
		}
		return m, cmd
	}
	return m, nil
}

// FullHelp's first group is the current view's own keys, the second the global ones.
// ShortHelp and FullHelp make the model a help.KeyMap: the footer and overlay are generated
// from the same bindings the keys use. Escape hatches come first so a narrow footer keeps them.
// While the section captures keys (a form, a confirm screen) its own keys come first: the decision
// on the screen outranks the way around the app, so a narrow footer keeps "y apply" and "n cancel".
func (m *Model) ShortHelp() []key.Binding {
	if m.welcome != nil {
		return m.welcome.bindings()
	}
	if m.search != nil {
		return searchBindings()
	}
	if m.over != nil {
		return viewerBindings()
	}
	if m.settings != nil {
		return m.settings.bindings()
	}
	if m.showHelp && !tooSmall(m.width(), m.h) { // the way out is always on the footer, whatever the scroll
		return []key.Binding{keyHelpClose, keyViewerScroll}
	}
	if m.layerModal() {
		return m.sectionBindings()
	}
	if sec := m.active(); sec.Capturing() {
		own := sec.Bindings()
		all := append(append([]key.Binding(nil), own...), keyQuitTyping)
		// When the footer would cut, quit ranks above the second and later own keys.
		if len(own) > 1 && lipgloss.Width(shortHelp(m.help, all, 1<<20)) > m.width() {
			return append([]key.Binding{own[0], keyQuitTyping}, own[1:]...)
		}
		return all
	}
	lead, own := []key.Binding{keyHelp, keyQuit}, m.sectionBindings()
	if m.atHome { // what acts on the row comes first: this footer is how the keys are learned
		own = own[:len(own)-1] // refresh happens by itself; help still lists it
		views := keyHomeViews
		if m.width() < bpWide {
			views.SetHelp("v", "views") // so quit still fits at 80 columns
		}
		return append(own, views, keyHelp, keyQuit)
	}
	if m.home != nil {
		lead = append(lead, keyHome)
	}
	if isStacked(m.width()) {
		var drill []key.Binding
		drill, own = drillFirst(own)
		lead = append(lead, drill...)
	}
	return append(append(append(lead, keyNext, keyPrompt), own...), m.describeKeys()...)
}

// drillFirst takes the enabled enter and esc keys out of bs. With one panel at a time they are the only way
// to the detail and back, so the narrow footer, which is cut from the right, names them before the rest.
func drillFirst(bs []key.Binding) (drill, rest []key.Binding) {
	for _, b := range bs {
		if k := b.Help().Key; b.Enabled() && (k == keyEnter.Help().Key || k == keyBack.Help().Key) {
			drill = append(drill, b)
		} else {
			rest = append(rest, b)
		}
	}
	return drill, rest
}

// describes is whether the active section has an item to describe.
func (m *Model) describes() bool { _, ok := inner(m.active()).(describable); return ok }

// describeKeys are the keys the shell owns on a tab with something to describe: last in the footer,
// where the section's own keys come first, and in the help overlay.
func (m *Model) describeKeys() []key.Binding {
	if m.describes() {
		return []key.Binding{keyDescribe, keyJSON}
	}
	return nil
}

func (m *Model) FullHelp() [][]key.Binding {
	global := []key.Binding{keyNext, keyPrev, keyJump, keySearch, keyPrompt, keyDoctor, keyOpenSettings, m.demoKey(), keyHelp, keyQuit}
	global[2] = key.NewBinding(key.WithKeys("1", "2", "3", "4", "5", "6"), key.WithHelp("1-"+strconv.Itoa(len(m.tabs)), "jump to tab"))
	global[3].SetEnabled(!m.ui.ViewHidden("search"))
	if m.home != nil {
		global = append([]key.Binding{keyHome}, global...)
		if m.atHome {
			global[0] = keyHomeViews
			global = append(global, keyHomeFind)
		}
		return [][]key.Binding{append(append([]key.Binding(nil), m.sectionBindings()...), m.describeKeys()...), global}
	}
	if len(m.tabs) < 2 { // nothing to move between
		global[0].SetEnabled(false)
		global[1].SetEnabled(false)
		global[2].SetEnabled(false)
	}
	return [][]key.Binding{append(append([]key.Binding(nil), m.sectionBindings()...), m.describeKeys()...), global}
}

// headerLines is the tab bar with the health indicator on its right (and a rule under it when tall enough). When the tabs do not
// fit it shrinks to the active tab and a position marker, so the active tab is never cut.
func (m *Model) headerLines(w int) []string {
	if m.atHome {
		m.tabSpans = m.tabSpans[:0]
		out := []string{m.home.headline(w)}
		if m.headerHeight() == 2 {
			out = append(out, "")
		}
		return out
	}
	forms := m.healthForms()
	brandPrefix := ""
	if w >= bpCompact {
		brandPrefix = m.th.Title.Render(brand.Name) + "  "
	}
	parts := make([]string, len(m.tabs))
	for i, t := range m.tabs {
		if i == m.sel {
			parts[i] = m.th.ActiveTab(t.name)
		} else {
			parts[i] = m.th.TabIdle.Render(t.name)
		}
	}
	line := brandPrefix + strings.Join(parts, "")
	if len(forms) > 1 && brandPrefix != "" && lipgloss.Width(line)+2+lipgloss.Width(forms[1]) > w {
		line = strings.Join(parts, "") // the words of the indicator outrank the brand on a narrow bar
	}
	m.tabSpans = m.tabSpans[:0]
	shrunk := lipgloss.Width(line) > w
	if len(forms) > 0 && lipgloss.Width(line)+2+lipgloss.Width(forms[len(forms)-1]) > w {
		shrunk = true // the indicator is never the thing that gives: the tabs shrink before it goes
	}
	if !shrunk {
		x := lipgloss.Width(line)
		for _, p := range parts {
			x -= lipgloss.Width(p)
		}
		for _, p := range parts {
			m.tabSpans = append(m.tabSpans, span{x, x + lipgloss.Width(p)})
			x += lipgloss.Width(p)
		}
	}
	if shrunk {
		pos := m.th.Text(KindMuted, " "+strconv.Itoa(m.sel+1)+"/"+strconv.Itoa(len(m.tabs)))
		line = m.th.ActiveTab(m.tabs[m.sel].name) + pos
	}
	ind := ""
	for _, f := range forms {
		if lipgloss.Width(line)+2+lipgloss.Width(f) <= w {
			ind = f
			break
		}
	}
	reserve := 0
	if ind != "" {
		reserve = lipgloss.Width(ind) + 2
	}
	if !shrunk {
		line = m.withContext(line, w, reserve)
	}
	if ind != "" {
		line += strings.Repeat(" ", max(w-lipgloss.Width(line)-lipgloss.Width(ind), 1)) + ind
	}
	out := []string{m.th.Trunc(line, w)}
	if m.headerHeight() == 2 {
		out = append(out, m.th.Divider.Render(strings.Repeat(m.th.GS("─"), w)))
	}
	return out
}

// helpNoter is implemented by a section whose current view has numbers worth explaining: the help
// overlay shows them under the keys.
type helpNoter interface{ helpNotes() (string, []string) }

var helpKeys = table{cols: []column{{min: 13, max: 13, prio: 0}, {min: 1, prio: 1}}, gap: 1}

// overlayLines is the help overlay for a body w wide and h tall (h <= 0: unknown). It is a
// focused panel when the whole text fits inside one, and a plain indented list when a frame
// would cost rows the text needs.
func (m *Model) overlayLines(w, h int) []string {
	var rows []string
	widths := helpKeys.fit(max(w-panelChromeW, 1))
	for gi, g := range m.FullHelp() {
		title := "Everywhere" // the group's heading is also the gap above it
		if gi == 0 {
			title = m.tabs[m.sel].name
			if m.atHome {
				title = "Home"
			}
			if tasks, ok := inner(m.active()).(*tasksSection); ok {
				title += " " + tasks.helpView()
			}
			title += " keys"
		}
		rows = append(rows, m.th.Section(title))
		for _, b := range g {
			if b.Enabled() {
				hp := b.Help()
				rows = append(rows, helpKeys.rowT(m.th, widths, []string{m.th.Key(m.th.GS(hp.Key)), hp.Desc}))
			}
		}
	}
	if n, ok := inner(m.active()).(helpNoter); ok {
		if title, notes := n.helpNotes(); len(notes) > 0 {
			rows = append(rows, "", m.th.Section(title))
			for _, note := range notes {
				rows = append(rows, wrap(note, max(w-panelChromeW, 1))...)
			}
		}
	}
	rows = append(append(rows, ""), m.th.Section("Commands (after :, tab completes)"))
	rows = append(rows, m.commandHelpRows(widths)...)
	hint := m.th.Text(KindMuted, "? or esc closes")
	if w >= panelMinW && (h <= 0 || len(rows)+2+panelChromeH <= h) { // +2: the blank line and the hint
		return panel(m.th, "Keys", append(rows, "", hint), w, 0, true)
	}
	out := []string{m.th.Header.Render("Keys"), ""}
	for _, r := range rows {
		if r != "" {
			r = "  " + r
		}
		out = append(out, r)
	}
	return append(out, "", hint)
}

func (m *Model) View() string {
	w := m.width()
	head := m.headerLines(w)
	_, bh := m.bodySize()
	var body []string
	switch {
	case tooSmall(w, m.h):
		body = tooSmallLines(m.th, w, m.h)
	case m.welcome != nil:
		body = m.welcome.view(w, bh)
	case m.search != nil:
		body = m.search.view(m, w, bh)
	case m.over != nil:
		body = m.over.view(m.th, w, bh)
	case m.settings != nil:
		body = m.settings.view(w, bh)
	case m.showHelp:
		body, m.helpOff = scrollWindow(m.th, m.overlayLines(w, bh), m.helpOff, bh)
	default:
		body = strings.Split(strings.TrimRight(m.active().View(), "\n"), "\n")
	}
	if m.h > 0 { // known height: clip to what is left, even when that is nothing
		body = body[:min(len(body), bh)]
	}
	foot := m.th.GS(shortHelp(m.help, m.ShortHelp(), w))
	if m.ui.FooterHintsHidden() && m.browsing() {
		foot = ""
	}
	if m.updateText != "" && foot != "" && m.note == "" && m.prompt == nil && lipgloss.Width(foot)+2+lipgloss.Width(san(m.updateText)) <= w {
		foot += "  " + m.th.Text(KindMuted, san(m.updateText)) // only when it fits: the keys keep their place
	}
	if m.note != "" {
		foot = m.th.Text(KindWarn, m.th.Ell(san(m.note)))
	}
	if m.prompt != nil {
		foot = m.prompt.footer(m.th, w)
	}
	all := append(append([]string{}, head...), body...)
	if m.h > 0 {
		// Pad so the footer sits on the last row.
		for len(all) < m.h-1 {
			all = append(all, "")
		}
	}
	all = append(all, foot)
	return strings.Join(m.fit(all, w, m.h), "\n")
}

// browsing is the plain state of the cockpit: no form, confirm screen, prompt, overlay or help is open. Only then
// may the footer hints be left out; a decision on the screen always shows its keys.
func (m *Model) browsing() bool {
	return m.welcome == nil && m.search == nil && m.over == nil && m.settings == nil && m.prompt == nil && !m.showHelp && !m.layerModal() && !m.active().Capturing()
}

// fit enforces the width on every line and the height on the whole screen, header first.
func (m *Model) fit(lines []string, w, h int) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, m.th.Trunc(l, w))
	}
	if h > 0 && len(out) > h {
		out = out[:h]
	}
	return out
}

// tooSmallLines is the body shown when the terminal cannot hold the layout. The tab bar and
// footer still frame it, so the user can see where they are and quit.
func tooSmallLines(th Theme, w, h int) []string {
	return []string{
		th.Text(KindWarn, "Terminal too small"),
		th.Text(KindMuted, fmt.Sprintf("needs %dx%d, has %dx%d", bpMin, hMin, w, max(h, 0))),
	}
}

// demoModule is implemented by fixture providers (the demo): a session made of them must not
// write to the real audit log.
type demoModule interface{ IsDemo() bool }

type discardAudit struct{}

func (discardAudit) Record(core.AuditEntry) error { return nil }

// auditFor is the audit a session writes to when none was injected: the abacus state dir, except
// for a demo session, which changes nothing and so records nothing.
func auditFor(entries []core.Entry) core.Audit {
	if isDemo(entries) {
		return discardAudit{}
	}
	return core.DefaultAudit()
}

// isDemo reports whether any module in the session is fixture data.
func isDemo(entries []core.Entry) bool {
	for _, e := range entries {
		if d, ok := e.Module.(demoModule); ok && d.IsDemo() {
			return true
		}
	}
	return false
}

// configPath is the abacus config file ("" when there is no home).
func configPath() string {
	p, _ := core.DefaultConfigPath()
	return p
}

// demoFullView is the full-view handoff of a demo session: there is no tracker, so there is
// nothing to open, and the real tool on PATH is never probed or run.
func demoFullView(string) tea.Cmd {
	return func() tea.Msg { return fullViewDoneMsg{err: errors.New("demo data: there is no tracker to open")} }
}

// newHelp is the footer renderer shared by the cockpit and the monitor.
func newHelp(th Theme) help.Model {
	h := help.New()
	h.Styles = th.HelpStyles()
	h.ShortSeparator = th.GS(" · ")
	h.Ellipsis = th.G1("…")
	return h
}

// shortHelp renders the footer hints within w cells: whole hints only, then " …" when some were
// dropped. (bubbles' own Width handling adds an overflowing hint when the ellipsis does not fit, and
// the shell would then cut it mid-word.)
func shortHelp(h help.Model, bs []key.Binding, w int) string {
	tail := " " + h.Styles.Ellipsis.Inline(true).Render(h.Ellipsis)
	sep := h.Styles.ShortSeparator.Inline(true).Render(h.ShortSeparator)
	keyStyle, descStyle := h.Styles.ShortKey.Inline(true), h.Styles.ShortDesc.Inline(true)
	tailW, sepW := lipgloss.Width(tail), lipgloss.Width(sep)
	// Each hint is rendered once, and none after the first that does not fit: this runs on every frame.
	var all strings.Builder
	used, cut := 0, 0 // cut is how much of all still leaves room for the tail
	for _, b := range bs {
		if !b.Enabled() {
			continue
		}
		hint := keyStyle.Render(b.Help().Key) + " " + descStyle.Render(b.Help().Desc)
		if used > 0 {
			all.WriteString(sep)
			used += sepW
		}
		all.WriteString(hint)
		used += lipgloss.Width(hint)
		if used > w {
			if tailW > w {
				return ""
			}
			return all.String()[:cut] + tail
		}
		if used+tailW <= w {
			cut = all.Len()
		}
	}
	return all.String()
}
