package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/mcp"
	"github.com/andrew-bierman/abacus/internal/serve"
)

const mcpUsage = "usage: abacus mcp [--demo] [--tracker DIR] [--all] [--lambe-config FILE]\n\nA stdio JSON-RPC 2.0 Model Context Protocol server: initialize, tools/list and tools/call only. Tools are generated 1:1 from the operation registry and dispatch to the same serve engine as `abacus serve --stdio`, so mutating tools keep the same preview/apply, idempotency and audit gate: plan.* previews only, apply writes once. See docs/mcp.md."

// runMCP is `abacus mcp`. The engine is the serve package's; this is only the
// process edge: refuse a terminal or a file on stdin, scrub the environment,
// ignore SIGPIPE, end on a signal.
func runMCP(rest []string, d Deps) int {
	fs := newFlagSet("mcp")
	fs.SetOutput(d.Err)
	var o Options
	o.bind(fs, true, true)
	o.bindRepo(fs)
	o.bindConfig(fs)
	fs.BoolVar(&o.AllUsers, "all", false, "include agents run by other users (default: only yours)")
	fs.StringVar(&o.LambeConfig, "lambe-config", "", "Queues config file (selects the run daemon)")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "mcp: unexpected argument %q\n", core.Sanitize(fs.Arg(0)))
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	if err := checkServeStdin(d.In); err != nil {
		fmt.Fprintf(d.Err, "mcp: %v\n", err)
		return core.ExitUsage
	}
	o.LongLived = true
	scrubServeEnv()
	ignoreSIGPIPE()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	cfg := serve.Config{Build: func() *core.Registry { return d.Build(o) },
		BuildFor: func(dir string) *core.Registry { po := o; po.Tracker, po.trackerSet = dir, true; return d.Build(po) }, Version: d.Version, Demo: o.Demo, Audit: d.Audit, Config: d.Config,
		Setup: func(en []core.Entry, au core.Audit) *core.Setup { return setupWith(d, en, au) }, Now: d.Now, Log: d.Err}
	if err := mcp.Serve(ctx, cfg, d.In, rawOut(d.Out)); err != nil {
		fmt.Fprintf(d.Err, "mcp: %v\n", err)
		return core.ExitFail
	}
	return core.ExitOK
}
