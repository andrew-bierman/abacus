package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/github"
)

// The flags every command shares: --demo (fixtures, nothing contacted, nothing written) and, for the
// commands that read a tracker, --tracker DIR. Run owns the per-run state (counter on stdout, base
// context); the helpers below read it back from Deps.

// envDemo is the environment switch for demo mode, the same as --demo on every command that reads data.
const envDemo = "ABACUS_DEMO"

func (d Deps) getenv(k string) string {
	if d.Getenv != nil {
		return d.Getenv(k)
	}
	return os.Getenv(k)
}

// bind registers the flags a command takes from this group: --demo when the command reads data, and --tracker
// when it reads a tracker. A command that takes neither (version) keeps them out of its flag set.
// statusWord is a task status as words in text output ("in progress"); JSON keeps the id.
func statusWord(s string) string { return strings.ReplaceAll(s, "_", " ") }

func (o *Options) bind(fs *flag.FlagSet, tracker, demo bool) {
	if demo {
		fs.BoolVar(&o.Demo, "demo", false, "use invented fixture data: nothing is contacted and nothing can be changed except as a --dry-run plan (also ABACUS_DEMO=1)")
	}
	if tracker {
		fs.Func("tracker", "the tracker folder to use (an absolute path to the folder that holds .beads); wins over ABACUS_BD_DIR and the settings", func(v string) error { o.Tracker, o.trackerSet = v, true; return nil })
	}
}

func (o *Options) bindRepo(fs *flag.FlagSet) {
	fs.Func("repo", "GitHub repository (owner/repo) to read issues from over HTTPS; wins over .beads and local tasks", func(v string) error { o.Repo, o.repoSet = v, true; return nil })
}

func (o *Options) bindConfig(fs *flag.FlagSet) {
	fs.Func("config", "declarative TOML config file (defaults to ~/.config/abacus/config.toml when present)", func(v string) error { o.ConfigFile, o.configFileSet = v, true; return nil })
}

// resolve finishes the options after the flags are parsed: ABACUS_DEMO turns demo on, --tracker is
// validated like every tracker abacus switches to (core.ValidateTrackerDir), and a demo run is
// marked so its JSON says so. It prints and returns an exit code when the options are unusable.
func (o *Options) resolve(d Deps) (code int, ok bool) {
	if !o.noEnvDemo && d.getenv(envDemo) == "1" {
		o.Demo = true
	}
	if o.trackerSet && o.Tracker == "" {
		fmt.Fprintln(d.Err, "--tracker needs a folder (an absolute path to the folder that holds .beads)")
		return core.ExitUsage, false
	}
	if o.Tracker != "" {
		if o.Demo {
			fmt.Fprintln(d.Err, "--tracker cannot be combined with demo mode: demo data has no tracker")
			return core.ExitUsage, false
		}
		dir, err := filepath.Abs(o.Tracker)
		if err == nil {
			dir, err = core.ValidateTrackerDir(dir)
		}
		if err != nil {
			fmt.Fprintf(d.Err, "--tracker: %s\n", core.Sanitize(err.Error()))
			return core.ExitUsage, false
		}
		o.Tracker = dir
	}
	if o.repoSet && strings.TrimSpace(o.Repo) == "" {
		fmt.Fprintln(d.Err, "--repo needs owner/repo (for example andrew-bierman/abacus)")
		return core.ExitUsage, false
	}
	if o.Repo != "" {
		if o.Demo {
			fmt.Fprintln(d.Err, "--repo cannot be combined with demo mode: demo data has no GitHub repository")
			return core.ExitUsage, false
		}
		if o.Tracker != "" {
			fmt.Fprintln(d.Err, "--repo and --tracker are opposites: use one")
			return core.ExitUsage, false
		}
		owner, repo, err := github.ParseRepoSlug(o.Repo)
		if err != nil {
			fmt.Fprintf(d.Err, "--repo: %s\n", core.Sanitize(err.Error()))
			return core.ExitUsage, false
		}
		o.Repo = owner + "/" + repo
	}
	if o.configFileSet && strings.TrimSpace(o.ConfigFile) == "" {
		fmt.Fprintln(d.Err, "--config needs a file path (for example ~/.config/abacus/config.toml)")
		return core.ExitUsage, false
	}
	if o.ConfigFile != "" {
		if o.Demo {
			fmt.Fprintln(d.Err, "--config cannot be combined with demo mode: demo data ignores config.toml")
			return core.ExitUsage, false
		}
		o.ConfigFile = strings.TrimSpace(o.ConfigFile)
	}
	if c, isCounter := d.Out.(*counter); isCounter {
		c.demo = o.Demo
	}
	return 0, true
}

// demoRun reports whether this run is in demo mode (resolve has run).
func demoRun(d Deps) bool {
	c, ok := d.Out.(*counter)
	return ok && c.demo
}

// refuseDemoWrite stops a write in demo mode unless it is a --dry-run plan: demo data has no tracker, so
// nothing can be applied to it, and a pretend "applied" would be a lie.
func refuseDemoWrite(d Deps, label string, dry bool) (int, bool) {
	if !demoRun(d) || dry {
		return 0, false
	}
	return failf(d, core.CodeRefused, "%s: demo data cannot be changed (nothing was written). --dry-run shows the plan\n", label), true
}

// digestFor is the plan digest a client sees: in demo mode it is never equal to the digest of the same plan
// made against a real tracker, so a demo review cannot stand in for a real one (--expect-digest).
func digestFor(d Deps, digest string) string {
	if !demoRun(d) {
		return digest
	}
	return core.DemoDigest(digest)
}

// interrupted reports whether an interrupt arrived while a write was being applied.
func interrupted(d Deps) bool { return d.base != nil && d.base.Err() != nil }

// demoAudit is the backstop behind refuseDemoWrite: in demo mode an audit record cannot be written,
// so any apply path that slipped past the guard is stopped by the gate (fail closed) before it runs.
type demoAudit struct{}

func (demoAudit) Record(core.AuditEntry) error {
	return fmt.Errorf("demo mode: nothing can be written")
}

// auditFor is the audit log a write uses.
func auditFor(d Deps) core.Audit {
	if demoRun(d) {
		return demoAudit{}
	}
	if d.Audit != nil {
		return core.WithVia(d.Audit, core.ViaCLI)
	}
	return core.WithVia(core.DefaultAudit(), core.ViaCLI)
}

// withTimeout is the context of a command: it ends after t, or when an interrupt arrives while a write
// is being applied (see trapped).
func (d Deps) withTimeout(t time.Duration) (context.Context, context.CancelFunc) {
	base := d.base
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(base, t)
}

// trapped runs one apply with SIGINT, SIGTERM and SIGHUP (a closed terminal; not under nohup) caught: the signal cancels the command's context
// instead of killing the process, so the running tool is stopped, the gate writes its outcome line (a
// cancelled write is "unknown", never "not applied") and the command prints and exits non-zero on its
// own. Outside an apply the default behavior stays, so a prompt can still be interrupted.
func trapped[T any](d Deps, apply func() T) T {
	if d.interrupt == nil {
		return apply()
	}
	ch := make(chan os.Signal, 2)
	sigs := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // under nohup a closed terminal must stay ignored
		sigs = append(sigs, syscall.SIGHUP)
	}
	signal.Notify(ch, sigs...)
	done := make(chan struct{})
	go func() {
		select {
		case <-ch:
			signal.Stop(ch) // the next one is not caught: it kills the process
			d.interrupt()
		case <-done:
		}
	}()
	defer func() { signal.Stop(ch); close(done) }()
	return apply()
}

// detect is Build(o).Detect for a command under its own overall deadline (ctx): unpacking the
// built-in tools runs first with its own deadline and its time is added to ctx's, so a first run's
// unpacking never eats the budget the command's detection and reads need.
func (d Deps) detect(ctx context.Context, o Options) []core.Entry {
	return d.detectRegistry(ctx, d.Build(o))
}

// detectRegistry is detect for an already built registry, so a write can inspect the registry's
// config-error and target-source metadata before detection without building a second registry.
func (d Deps) detectRegistry(ctx context.Context, reg *core.Registry) []core.Entry {
	base := d.base
	if base == nil {
		base = context.Background()
	}
	t0 := time.Now()
	reg.Prepare(base, false)
	dl, ok := ctx.Deadline()
	if !ok {
		return reg.Detect(ctx)
	}
	dctx, cancel := context.WithDeadline(base, dl.Add(time.Since(t0)))
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		if errors.Is(ctx.Err(), context.Canceled) {
			cancel()
		}
	})
	defer stop()
	return reg.Detect(dctx)
}
