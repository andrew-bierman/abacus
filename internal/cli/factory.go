package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/andrew-bierman/abacus/internal/core"
)

// runFactory handles `factory [--json] [--demo]`: builds the normalized Factory snapshot
// (Needs You / Blocked rail, Live Host Lanes, and Moving Cards event stream) from
// Queues, Agents, and Tasks. Read-only.
func runFactory(rest []string, d Deps) int {
	fs := newFlagSet("factory")
	fs.SetOutput(d.Err)
	var o Options
	var asJSON bool
	jsonVar(d, fs, &asJSON, "print JSON")
	o.bind(fs, false, true)
	o.bindConfig(fs)
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "factory: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	reg := d.detect(ctx, o)
	q := core.ReadDomain(ctx, reg, core.DomainQueues).Queues
	a := core.ReadDomain(ctx, reg, core.DomainAgents).Agents
	var ts core.TaskSnapshot
	type taskSnapshotReader interface {
		Snapshot(context.Context) (core.TaskSnapshot, error)
	}
	for _, e := range reg {
		if sp, ok := e.Module.(taskSnapshotReader); ok {
			if got, err := sp.Snapshot(ctx); err == nil {
				ts = got
				break
			}
		}
	}
	snap := core.BuildFactorySnapshot(core.FactoryInput{
		Queues: q,
		Agents: a,
		Tasks:  ts,
	})
	if asJSON {
		jsonOut(d.Out, snap)
		return core.ExitOK
	}
	renderFactory(d.Out, snap)
	return core.ExitOK
}

func renderFactory(w io.Writer, snap core.FactorySnapshot) {
	mode := "live"
	if isDemoWriter(w) {
		mode = "demo"
	}
	fmt.Fprintf(w, "Factory  %s  hosts=%d  runs=%d  agents=%d  needs_you=%d\n",
		mode, snap.HostCount, snap.TotalRuns, snap.TotalAgents, snap.NeedsYouCount)
	if len(snap.Attention) == 0 && len(snap.Lanes) == 0 && len(snap.Events) == 0 {
		fmt.Fprintln(w, "  Factory is idle")
		return
	}
	if len(snap.Attention) > 0 {
		fmt.Fprintln(w, "  Needs You / Blocked:")
		for _, item := range snap.Attention {
			fmt.Fprintf(w, "    [%s] %s", item.Reason, item.ID)
			if item.Host != "" {
				fmt.Fprintf(w, "  @%s", item.Host)
			}
			if item.Since != "" {
				fmt.Fprintf(w, "  (%s)", item.Since)
			}
			if item.Detail != "" {
				fmt.Fprintf(w, "  - %s", item.Detail)
			}
			fmt.Fprintln(w)
		}
	}
	if len(snap.Lanes) > 0 {
		fmt.Fprintln(w, "  Live Host Lanes:")
		for _, lane := range snap.Lanes {
			fmt.Fprintf(w, "    %s  active=%d  blocked=%d  stalled=%d", lane.Host, lane.ActiveCount, lane.BlockedCount, lane.StalledCount)
			if lane.Offline {
				fmt.Fprint(w, "  [offline]")
			}
			if lane.QuotaSummary != "" {
				fmt.Fprintf(w, "  quota=%s", lane.QuotaSummary)
			}
			fmt.Fprintln(w)
			for _, it := range lane.Items {
				fmt.Fprintf(w, "      %-6s %-10s %s", it.Kind, it.State, it.Title)
				if it.Detail != "" {
					fmt.Fprintf(w, "  (%s)", it.Detail)
				}
				fmt.Fprintln(w)
			}
		}
	}
	if len(snap.Events) > 0 {
		fmt.Fprintln(w, "  Moving Cards:")
		for _, ev := range snap.Events {
			fmt.Fprintf(w, "    %s -> %s  %s  %s", ev.FromStage, ev.ToStage, ev.ID, ev.Title)
			if ev.Host != "" {
				fmt.Fprintf(w, "  @%s", ev.Host)
			}
			if ev.At != "" {
				fmt.Fprintf(w, "  (%s)", ev.At)
			}
			fmt.Fprintln(w)
		}
	}
}
