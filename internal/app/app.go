// Package app wires the real modules together: which binary each one runs, which tracker Tasks
// reads and which config Queues reads. cmd/abacus only calls it; the precedence rules live here
// so they can be tested.
package app

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/agents"
	"github.com/andrew-bierman/abacus/internal/bd"
	"github.com/andrew-bierman/abacus/internal/beadslease"
	"github.com/andrew-bierman/abacus/internal/board"
	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
	"github.com/andrew-bierman/abacus/internal/graph"
	"github.com/andrew-bierman/abacus/internal/lambe"
	"github.com/andrew-bierman/abacus/internal/rex"
)

// Env is everything Build reads from the outside world, so tests can supply their own.
type Env struct {
	Getenv    func(string) string
	Cwd       string
	Config    core.ConfigStore
	Workspace string // the managed workspace directory
	// DeclarativeConfigPath is the default path for declarative config.toml (set by DefaultEnv;
	// empty in hand-built test Envs so tests never read a host's ~/.config/abacus/config.toml).
	DeclarativeConfigPath string
	// Agents configures the Agents domain's sources (processes, session files, terminals) and turns the
	// domain on. nil means none: a hand-built Env, as tests use, never reads the real process list or
	// session folders. DefaultEnv opts in with real sources (a zero Options).
	Agents *agents.Options
	// Monitor overrides how the built-in live monitor is found and run (tests inject a lookup that finds
	// nothing, so no test ever runs a real one from PATH). nil: the real lookup.
	Monitor *agents.MonitorOptions
	// Store keeps each tracker's last read so doctor and status, which read every tracker found, only
	// re-read the ones that changed. nil keeps nothing (tests, a hand-built Env).
	Store core.SnapshotStore
	// Warn receives a one-line warning about a setting that was ignored. nil discards it.
	Warn func(string)
}

// DefaultEnv is the real process environment and the standard abacus paths. Warnings go to stderr
// once per process, so a serve or TUI process that rebuilds the registry does not repeat them.
func DefaultEnv() Env {
	cwd, _ := os.Getwd()
	cfg, _ := core.DefaultConfigPath()
	ws, _ := core.DefaultWorkspaceDir()
	declCfg, _ := core.DefaultDeclarativeConfigPath()
	return Env{Getenv: os.Getenv, Cwd: cwd, Config: core.ConfigStore{Path: cfg}, Workspace: ws, DeclarativeConfigPath: declCfg, Agents: &agents.Options{},
		Warn: warnOnce(func(s string) { fmt.Fprintln(os.Stderr, s) })}
}

// warnOnce passes each distinct warning through once and drops its repeats, so one warning (a
// config error, say) never hides another. Safe for concurrent use.
func warnOnce(f func(string)) func(string) {
	var mu sync.Mutex
	seen := map[string]bool{}
	return func(s string) {
		mu.Lock()
		defer mu.Unlock()
		if seen[s] {
			return
		}
		seen[s] = true
		f(s)
	}
}

// rexProbeTimeout reads ABACUS_REX_PROBE_TIMEOUT: a duration from 100ms to 30s, default 500ms.
// Anything else keeps the default and returns a warning. The echoed value is untrusted, so it is
// sanitized and capped.
func rexProbeTimeout(getenv func(string) string) (time.Duration, string) {
	const def = 500 * time.Millisecond
	v := getenv("ABACUS_REX_PROBE_TIMEOUT")
	if v == "" {
		return def, ""
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 100*time.Millisecond && d <= 30*time.Second {
		return d, ""
	}
	shown := v
	if len(shown) > 64 {
		shown = strings.ToValidUTF8(shown[:64], "")
	}
	return def, fmt.Sprintf("ABACUS_REX_PROBE_TIMEOUT=%s ignored: use a duration from 100ms to 30s (for example 2s); using 500ms", core.Sanitize(shown))
}

// saveTracker remembers a new workspace. It refuses to replace a tracker_dir the user already
// saved: that path is theirs to clear on purpose (`config set tracker_dir ""`).
func saveTracker(store core.ConfigStore) func(string) error {
	return func(dir string) error {
		return store.Update(func(c *core.Config) error {
			if c.TrackerDir != "" && c.TrackerDir != dir {
				return fmt.Errorf("refusing to replace the saved tracker_dir %s (clear it first with: %s config set tracker_dir \"\")", c.TrackerDir, brand.Name)
			}
			return c.Set("tracker_dir", dir)
		})
	}
}

// projectBoardURLWarn says whether a project config declares board_url (a global-only setting)
// and the warning to surface about it. The second result is true when the warning is already one
// of eff.Notes (so the caller does not print it twice).
func projectBoardURLWarn(eff core.EffectiveConfig) (string, bool) {
	for _, n := range eff.Notes {
		if strings.Contains(n, "board_url") {
			return n, true
		}
	}
	if eff.Sources["board_url"] == core.LevelProject {
		return "project settings: board_url is a global setting and was ignored", false
	}
	if eff.ProjectPath != "" {
		if raw, err := core.ReadConfigRaw(eff.ProjectPath); err == nil && raw["board_url"] != nil {
			return "project settings: board_url is a global setting and was ignored", false
		}
	}
	return "", false
}

// boardURL is the board the CLI is pointed at, with where it came from: ABACUS_BOARD_URL, else
// the saved board_url, else the shell's BOARD_URL, else "" (the CLI's own default: a linked
// Vercel project, or the login's team board). BOARD_URL is validated like the others and then
// passed as --url, never inherited. An invalid value is an error, never a silent fall back to
// the default board.
func boardURL(e Env, cfg core.Config) (url, source, bad string) {
	for _, c := range []struct{ v, src string }{{e.Getenv("ABACUS_BOARD_URL"), "ABACUS_BOARD_URL"}, {cfg.BoardURL, "board_url (config)"}, {e.Getenv("BOARD_URL"), "BOARD_URL"}} {
		if c.v == "" {
			continue
		}
		if err := core.ValidateBoardURL(c.v); err != nil {
			return "", "", c.src + ": " + err.Error()
		}
		return c.v, c.src, ""
	}
	return "", "", ""
}

// Build constructs the registry. Binary precedence is each module's own: an ABACUS_*_BIN
// override, then a verified bundled sidecar, then PATH. The tracker is --tracker, ABACUS_BD_DIR, a tracker
// at or above the working directory, the saved tracker_dir, then an existing managed workspace;
// failing all of those the managed workspace is offered, and a saved tracker_dir that has gone
// missing is reported rather than replaced. Queues reads, in order, --lambe-config,
// ABACUS_LAMBE_CONFIG, then the lambe_config setup saved (if the file is still there).
func Build(o cli.Options, e Env) *core.Registry {
	if o.Demo {
		return core.NewRegistry(lambe.NewDemo(), demo.NewLeases(), demo.NewTasks(), demo.NewBoard(), demo.NewAgents())
	}
	eff, cfgErr := core.LoadEffective(e.Config, e.Cwd)
	if cfgErr != nil && e.Warn != nil {
		e.Warn(core.Sanitize(cfgErr.Error()) + " (continuing with empty settings; reads work, writes need a flag or environment target)")
	}
	cfg := eff.Config
	projectURLWarn, warnedInNotes := projectBoardURLWarn(eff)
	// Defense in depth: a cloned repository's project settings are untrusted and board_url is
	// global-only. Never consume a project-level board_url even if a config loader applied it;
	// keep the user's saved global value instead.
	if eff.Sources["board_url"] == core.LevelProject {
		cfg.BoardURL = ""
		if g, err := e.Config.Load(); err == nil {
			cfg.BoardURL = g.BoardURL
		}
	}
	for _, n := range eff.Notes {
		if e.Warn != nil {
			e.Warn(n)
		}
	}
	if projectURLWarn != "" && !warnedInNotes && e.Warn != nil {
		e.Warn(projectURLWarn)
	}
	// --tracker (already validated by the CLI) wins over ABACUS_BD_DIR, the working directory and the settings.
	envDir := e.Getenv("ABACUS_BD_DIR")
	if o.Tracker != "" {
		envDir = o.Tracker
	}
	choice := core.ResolveTracker(envDir, cfg, e.Cwd, e.Workspace)
	if o.Tracker != "" {
		choice.Source = "flag"
	}
	ref := core.NewTrackerRef(choice.Dir)
	lambeCfg := o.LambeConfig
	if lambeCfg == "" {
		lambeCfg = e.Getenv("ABACUS_LAMBE_CONFIG")
	}
	if lambeCfg == "" && cfg.LambeConfig != "" {
		if fi, err := os.Stat(cfg.LambeConfig); err == nil && fi.Mode().IsRegular() {
			lambeCfg = cfg.LambeConfig
		}
	}
	// A new workspace tracker is never offered by default: abacus finds the trackers in your
	// projects. ABACUS_NEW_WORKSPACE=1 (advanced) offers it, and a half-made one is still repaired.
	offer := choice.Offer
	if offer != "" && e.Getenv("ABACUS_NEW_WORKSPACE") != "1" {
		if h, _ := core.InspectWorkspace(offer); h != core.WorkspaceHalfBuilt {
			offer = ""
		}
	}
	store := e.Store
	if o.LongLived {
		store = core.RetrySoon(store)
	}
	bdMod := bd.New(bd.Options{
		Bin: toolBin(e, cfg, "bd", "ABACUS_BD_BIN"), Ref: ref, InitDir: offer, ConfigMissing: choice.Missing,
		SingleTracker: o.SingleTracker,
		OnInit:        saveTracker(e.Config), Store: store, Rules: cfg.ScanRules(),
		Where: func() (roots, extra []string) {
			roots, _ = core.ResolveRoots(nil, e.Getenv("ABACUS_ROOTS"), cfg)
			for _, t := range core.DefaultRecentTrackers().List() {
				extra = append(extra, t.Dir)
			}
			return roots, extra
		},
	})
	rexHosts, rexFromRex := rex.ParseHostSetting(e.Getenv("ABACUS_REX_HOSTS"))
	probe, probeWarn := rexProbeTimeout(e.Getenv)
	if probeWarn != "" && e.Warn != nil {
		e.Warn(probeWarn)
	}
	boardOpts := boardOptions(e, cfg, projectURLWarn)
	lambeMod := lambe.New(lambe.Options{
		Bin:        toolBin(e, cfg, "lambe", "ABACUS_LAMBE_BIN"),
		StateDir:   e.Getenv("ABACUS_LAMBE_STATE_DIR"),
		ConfigPath: lambeCfg,
		Selector:   lambe.Selector{ConfigPath: lambeCfg},
	})
	declCfg, hasDeclCfg, declWarn := loadDeclarativeConfig(o, e)
	if declWarn != "" && e.Warn != nil {
		e.Warn(declWarn)
	}
	httpProbes := buildHTTPProbeFetchers(declCfg, e)
	hubHosts := buildHubHostClients(declCfg, e)

	beadsFound := choice.Source != "none" && choice.Source != ""
	beadsExplicit := o.Tracker != "" || e.Getenv("ABACUS_BD_DIR") != "" || choice.Missing != ""
	vanillaMod, vanillaSrc, vanillaTrackerSource, vanillaWarn := resolveVanillaTaskSource(o, e, declCfg, hasDeclCfg, beadsFound, beadsExplicit)
	if vanillaWarn != "" && e.Warn != nil {
		e.Warn(vanillaWarn)
	}
	var taskMod, insightsMod core.Module
	trackerSource := choice.Source
	if vanillaMod != nil {
		taskMod = vanillaMod
		insightsMod = graph.NewModule(graph.Options{Source: taskSourceGraphAdapter{src: vanillaSrc}, Analyzer: graph.NewEngine()})
		trackerSource = vanillaTrackerSource
	} else {
		taskMod = bdMod
		insightsMod = insights(ref, bdMod.Export)
	}
	mods := []core.Module{
		lambeMod,
		beadslease.New(beadslease.Options{
			Bin:   toolBin(e, cfg, "beads-lease", "ABACUS_BEADSLEASE_BIN"),
			Actor: leaseActor(e),
		}),
		taskMod,
		insightsMod,
		board.New(boardOpts),
		// Rex is optional: ABACUS_REX_BIN overrides the lookup, and an absent Rex stays out of the
		// tool list and Doctor. In --demo the demo Leases provider supplies the workspace instead.
		// ABACUS_REX_HOSTS lists the only other machines a read may contact with -S (@rex adds the
		// labels `rex hosts list` prints), and
		// ABACUS_REX_PASS_ENV the extra variables (such as SSH_AUTH_SOCK) rex is given.
		// ABACUS_REX_PROBE_TIMEOUT bounds the startup probe (default 500ms).
		rex.New(rex.Options{Bin: toolBin(e, cfg, "rex", "ABACUS_REX_BIN"), Getenv: e.Getenv,
			Hosts: rexHosts, HostsFromRex: rexFromRex, PassEnv: rex.ParsePassEnv(e.Getenv("ABACUS_REX_PASS_ENV")),
			ProbeTimeout: probe}),
		core.NewConfigCheck(e.Config),
		core.NewInstallCheck(core.InstallOptions{Path: e.Getenv("PATH")}),
	}
	meta := core.RegistryMeta{ConfigErr: cfgErr, TrackerSource: trackerSource, BoardSource: boardOpts.URLSource}
	if meta.BoardSource == "" {
		meta.BoardSource = "default"
	}
	mods = append(mods, agentFeedsWithSources(e, cfg, o.AllUsers, lambeMod, httpProbes, hubHosts)...)
	return core.NewRegistryWithMeta(meta, mods...)
}

// agentFeeds are the Agents domain's modules: the native feed (processes and session files) and the
// built-in live monitor, which adds context use, rate limits, ports and subagents when it is there.
// ABACUS_ABTOP_BIN overrides the monitor's location.
func agentFeeds(e Env, cfg core.Config, allUsers bool) []core.Module {
	return agentFeedsWithSources(e, cfg, allUsers, nil, nil, nil)
}

func agentFeedsWithSources(e Env, cfg core.Config, allUsers bool, lambeMod *lambe.Module, httpProbes []namedProbeFetcher, hubHosts []HubHostClient) []core.Module {
	if e.Agents == nil {
		return nil
	}
	ao := *e.Agents
	ao.AllUsers = allUsers
	ao.ClaudeConfigDir = e.Getenv("CLAUDE_CONFIG_DIR")
	if (len(httpProbes) > 0 || len(hubHosts) > 0) && ao.Cswap == nil {
		// HTTP-first, 100% ASC-sandbox-safe: when HTTP [[probes]] or [[hub.hosts]] are configured in config.toml,
		// fetch quota rate limits exclusively over HTTP/HTTPS via probes.HTTPFetcher and never
		// shell out to local cswap.
		ao.Cswap = func(ctx context.Context) ([]core.RateLimit, error) {
			switch {
			case len(httpProbes) == 0:
				return FetchHubRateLimits(ctx, hubHosts), nil
			case len(hubHosts) == 0:
				return fetchHTTPProbeRateLimits(ctx, httpProbes), nil
			default:
				var probeLims, hubLims []core.RateLimit
				var wg sync.WaitGroup
				wg.Add(1)
				go func() {
					defer wg.Done()
					hubLims = FetchHubRateLimits(ctx, hubHosts)
				}()
				probeLims = fetchHTTPProbeRateLimits(ctx, httpProbes)
				wg.Wait()
				return mergeRateLimits(probeLims, hubLims), nil
			}
		}
	} else if ao.Cswap == nil && ao.FS == nil && ao.Home == "" && ao.Procs == nil && ao.Panes == nil {
		// A zero Options is the real machine: prefer Lambe's read-only HTTP/Tailscale GET /api/v1/quota
		// surface (network-only, ASC-sandbox-safe), falling back to local cswap CLI only when no
		// stateapi host serves quota. A fixture with its own sources stays hermetic.
		ao.Cswap = func(ctx context.Context) ([]core.RateLimit, error) {
			if lambeMod != nil {
				if lims, err := lambeMod.QuotaRateLimits(ctx); err == nil && len(lims) > 0 {
					return lims, nil
				}
			}
			return agents.CswapQuota(ctx, "")
		}
	}
	local := agents.NewLocal(ao)
	var mo agents.MonitorOptions
	if e.Monitor != nil {
		mo = *e.Monitor
	}
	mo.Bin, mo.Enrich = toolBin(e, cfg, "abtop", "ABACUS_ABTOP_BIN"), local.Enrich
	return []core.Module{local, agents.NewMonitor(mo)}
}

// insights is the Tasks graph-insights provider: the in-house graph engine run in this process over
// the same tracker the bd adapter reads (its .beads/issues.jsonl, or bd's read-only export when
// the tracker keeps none). It is the only engine; --demo never gets here.
func insights(ref *core.TrackerRef, export func(context.Context) ([]byte, error)) core.Module {
	return graph.NewModule(graph.Options{Source: graph.FileSource{Ref: ref, Fallback: export}, Analyzer: graph.NewEngine()})
}

// toolBin is the program chosen for a tool: its ABACUS_*_BIN variable, else the *_path setting, else "" (the
// built-in copy). Every module, so every command, the TUI and serve, runs the same one; so does `abacus tool`.
func toolBin(e Env, cfg core.Config, tool, env string) string {
	if v := e.Getenv(env); v != "" {
		return v
	}
	return cfg.ToolPath(tool)
}

func boardOptions(e Env, cfg core.Config, projectURLWarn string) board.Options {
	u, src, bad := boardURL(e, cfg)
	return board.Options{Bin: toolBin(e, cfg, "board", "ABACUS_BOARD_BIN"), URL: u, URLSource: src, URLErr: bad,
		ProjectURLWarn: projectURLWarn, Getenv: e.Getenv}
}

// leaseActor is the actor the bundled lease tool runs under: the configured one, else a name from the user
// and machine, so nobody has to set BEADS_ACTOR. `config set actor` overrides it.
func leaseActor(e Env) func() string {
	return func() string { return core.ActorFor(e.Config, e.Cwd) }
}
