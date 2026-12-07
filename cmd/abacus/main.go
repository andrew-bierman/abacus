// Command abacus is the fleet cockpit CLI/TUI for Beads-powered agent fleets.
package main

import (
	"context"
	"os"

	"github.com/andrew-bierman/abacus/internal/app"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/tui"
)

// version is overridden at release time with -ldflags.
var version = "dev"

func build(o cli.Options) *core.Registry { return app.Build(o, app.DefaultEnv()) }

func main() {
	d := cli.Deps{
		Out: os.Stdout, Err: os.Stderr, In: os.Stdin, Version: version, Build: build,
		RunMonitor: tui.RunMonitor, MonitorSnapshot: tui.MonitorSnapshot,
	}
	// The cockpit asks (in the background, at most daily) whether a newer release exists; see cli.UpdateHint.
	d.RunTUI = func(entries []core.Entry, tab string) error {
		return tui.Run(entries, tab, tui.WithUpdateHint(func(ctx context.Context) string { return cli.UpdateHint(ctx, d) }))
	}
	code := cli.Run(os.Args[1:], d)
	core.CleanupSidecarEnv()
	os.Exit(code)
}
