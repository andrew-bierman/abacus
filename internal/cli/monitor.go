package cli

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const monitorUsage = "usage: abacus monitor [--once] [--interval D] [--theme auto|basic|mono] [--demo] [--all]\n\n" +
	"Full-screen monitor of every running coding agent: host CPU, memory and load, rate-limit gauges, a row per agent and the selected agent's detail.\n" +
	"It reads the same report as `abacus agents` and never starts, drives or stops an agent. keys: j/k move, g/G ends, r refresh, t theme, q quit.\n" +
	"--once prints one plain-text frame and exits (COLUMNS sets the width, default 100)."

// runMonitor handles `monitor`: a read, so it is allowed in demo mode, where it shows the demo agents.
func runMonitor(rest []string, d Deps) int {
	fs := newFlagSet("monitor")
	fs.SetOutput(d.Err)
	var o Options
	var once bool
	var theme string
	interval := 2 * time.Second
	fs.BoolVar(&once, "once", false, "print one plain-text frame and exit")
	fs.DurationVar(&interval, "interval", interval, "how often the monitor re-reads the machine")
	fs.StringVar(&theme, "theme", "auto", "color theme: auto, basic or mono")
	o.bind(fs, false, true)
	fs.BoolVar(&o.AllUsers, "all", false, "include agents run by other users (default: only yours)")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "monitor: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	if interval < 250*time.Millisecond {
		fmt.Fprintln(d.Err, "monitor: --interval must be at least 250ms")
		return core.ExitUsage
	}
	if !slices.Contains(core.MonitorThemes, theme) {
		fmt.Fprintf(d.Err, "monitor: unknown theme %q (%s)\n", theme, strings.Join(core.MonitorThemes, ", "))
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	entries := d.Build(o).Detect(d.base)
	if once {
		if d.MonitorSnapshot == nil {
			return core.ExitFail
		}
		ctx, cancel := d.withTimeout(cliTimeout)
		defer cancel()
		r := core.ReadDomain(ctx, entries, core.DomainAgents).Agents
		if o.Demo {
			r.Source = "demo"
		}
		w := 100
		if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n >= 40 && n <= 400 {
			w = n
		}
		now := time.Now()
		if d.Now != nil {
			now = d.Now()
		}
		frame := d.MonitorSnapshot(r, w, min(60, max(24, 14+len(r.Agents))), now)
		fmt.Fprint(d.Out, strings.TrimSuffix(frame, "\n")+"\n") // one trailing newline, so the shell prompt starts on its own line
		return core.ExitOK
	}
	if d.RunMonitor == nil {
		return core.ExitFail
	}
	if err := d.RunMonitor(entries, interval, theme); err != nil {
		fmt.Fprintf(d.Err, "monitor: %v\n", err)
		return core.ExitFail
	}
	return core.ExitOK
}
