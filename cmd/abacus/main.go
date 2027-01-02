// Command abacus is the fleet cockpit CLI/TUI for Beads-powered agent fleets.
package main

import (
	"context"
	"os"

	"github.com/andrew-bierman/abacus/adapters/gc/adapter"
	"github.com/andrew-bierman/abacus/adapters/lambe/adapter"
	"github.com/andrew-bierman/abacus/adapters/omnigent/adapter"
	"github.com/andrew-bierman/abacus/adapters/rex/adapter"
	"github.com/andrew-bierman/abacus/adapters/ssh/adapter"
	"github.com/andrew-bierman/abacus/adapters/tailscale/adapter"
	"github.com/andrew-bierman/abacus/internal/app"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/pulls"
	"github.com/andrew-bierman/abacus/internal/tui"
)

// version is overridden at release time with -ldflags.
var version = "dev"

func build(o cli.Options) *core.Registry {
	e := app.DefaultEnv()
	e.Store = core.DefaultSnapshotStore(version, os.Getenv) // doctor and status skip trackers that did not change
	return app.Build(o, e)
}

// factorySources is the adapters the factory view reads beside the Queues one. Only the
// omnigent adapter knows where Omnigent keeps its server's address, so it is asked here.
func factorySources(o cli.Options) []core.FactorySource {
	return app.FactorySources(app.DefaultEnv(), o, omnigent.ServerURL())
}

func main() {
	// A GUI app, launchd or cron starts us with a minimal PATH: take the login shell's, once, before any tool runs.
	core.ApplyLoginPath(context.Background())
	d := cli.Deps{
		Out: os.Stdout, Err: os.Stderr, In: os.Stdin, Version: version, Build: build,
		RunMonitor: tui.RunMonitor, MonitorSnapshot: tui.MonitorSnapshot,
		RenderCards: tui.RenderProbeCardsFor,
		FactoryAdapter: func(o cli.Options) []string {
			return app.LambeAdapterArgv(app.DefaultEnv(), o)
		},
		FactorySources: factorySources,
	}
	// The cockpit asks (in the background, at most daily) whether a newer release exists; see cli.UpdateHint.
	d.RunTUI = func(entries []core.Entry, tab string) error {
		// The in-app switch between demo data and your own builds the other set only when asked.
		sessions := func(demo bool) func() []core.Entry {
			return func() []core.Entry {
				reg := build(cli.Options{Demo: demo})
				reg.Prepare(context.Background(), false)
				return reg.DetectSettled(context.Background())
			}
		}
		opts := []tui.Option{
			tui.WithSessions(sessions(true), sessions(false)),
			tui.WithHome(func(a core.Audit) tui.PullClient { return pulls.New(a) }),
			tui.WithSnapshotStore(core.DefaultSnapshotStore(version, os.Getenv)),
			tui.WithUpdateHint(func(ctx context.Context) string { return cli.UpdateHint(ctx, d) }),
		}
		if hub := app.BuildHubFeeds(cli.Options{}, app.DefaultEnv()); hub != nil {
			if hub.ReadTasks != nil {
				opts = append(opts, tui.WithFactoryTasks(hub.ReadTasks))
			}
			if hub.ReadHostSpend != nil {
				opts = append(opts, tui.WithFactoryHostSpend(hub.ReadHostSpend))
			}
			if hub.ReadCards != nil {
				opts = append(opts, tui.WithProbeCards(hub.ReadCards))
			}
		}
		opts = append(opts, tui.WithFactoryAdapter(func() []string {
			return app.LambeAdapterArgv(app.DefaultEnv(), cli.Options{})
		}), tui.WithFactorySources(func() []core.FactorySource { return factorySources(cli.Options{}) }))
		return tui.Run(entries, tab, opts...)
	}
	if len(os.Args) > 2 && os.Args[1] == "adapter" && os.Args[2] == "lambe" {
		os.Exit(lambe.Run(os.Args[3:]))
	}
	if len(os.Args) > 2 && os.Args[1] == "adapter" && os.Args[2] == "gc" {
		os.Exit(gc.Run(os.Args[3:]))
	}
	if len(os.Args) > 2 && os.Args[1] == "adapter" && os.Args[2] == "omnigent" {
		os.Exit(omnigent.Run(os.Args[3:]))
	}
	if len(os.Args) > 2 && os.Args[1] == "adapter" && os.Args[2] == "ssh" {
		os.Exit(ssh.Run(os.Args[3:]))
	}
	if len(os.Args) > 2 && os.Args[1] == "adapter" && os.Args[2] == "rex" {
		os.Exit(rex.Run(os.Args[3:]))
	}
	if len(os.Args) > 2 && os.Args[1] == "adapter" && os.Args[2] == "tailscale" {
		os.Exit(tailscale.Run(os.Args[3:]))
	}
	code := cli.Run(os.Args[1:], d)
	core.CleanupSidecarEnv()
	os.Exit(code)
}
