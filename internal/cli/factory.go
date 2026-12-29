package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/andrew-bierman/abacus/internal/core"
)

// runFactory handles `factory [--json] [--demo] [--host HOST] [--attention]`: builds the normalized
// Factory snapshot (Needs You / Blocked rail, Live Host Lanes, and Moving Cards event stream) from
// Queues, Agents, and Tasks. Read-only.
func runFactory(rest []string, d Deps) int {
	fs := newFlagSet("factory")
	fs.SetOutput(d.Err)
	var o Options
	var asJSON, attentionOnly bool
	var host string
	jsonVar(d, fs, &asJSON, "print JSON")
	fs.StringVar(&host, "host", "", "only show items and lanes for this host")
	fs.BoolVar(&attentionOnly, "attention", false, "only show Needs You / blocked / stalled items")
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
	var (
		wg sync.WaitGroup
		q  core.QueuesReport
		a  core.AgentsReport
		ts core.TaskSnapshot
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		q = core.ReadDomain(ctx, reg, core.DomainQueues).Queues
	}()
	go func() {
		defer wg.Done()
		a = core.ReadDomain(ctx, reg, core.DomainAgents).Agents
	}()
	go func() {
		defer wg.Done()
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
	}()
	wg.Wait()
	snap := core.BuildFactorySnapshot(core.FactoryInput{
		Queues: q,
		Agents: a,
		Tasks:  ts,
	})
	snap = filterFactorySnapshot(snap, strings.TrimSpace(host), attentionOnly)
	if asJSON {
		jsonOut(d.Out, snap)
		return core.ExitOK
	}
	renderFactory(d.Out, snap)
	return core.ExitOK
}

func filterFactorySnapshot(snap core.FactorySnapshot, host string, attentionOnly bool) core.FactorySnapshot {
	if host == "" && !attentionOnly {
		return snap
	}
	if host != "" {
		var attn []core.FactoryAttentionItem
		for _, it := range snap.Attention {
			if strings.EqualFold(it.Host, host) {
				attn = append(attn, it)
			}
		}
		snap.Attention = attn

		var lanes []core.FactoryHostLane
		for _, l := range snap.Lanes {
			if strings.EqualFold(l.Host, host) {
				lanes = append(lanes, l)
			}
		}
		snap.Lanes = lanes

		var events []core.FactoryEvent
		for _, ev := range snap.Events {
			if strings.EqualFold(ev.Host, host) {
				events = append(events, ev)
			}
		}
		snap.Events = events

		var offline []string
		for _, h := range snap.OfflineHosts {
			if strings.EqualFold(h, host) {
				offline = append(offline, h)
			}
		}
		snap.OfflineHosts = offline
	}
	if attentionOnly {
		var lanes []core.FactoryHostLane
		for _, l := range snap.Lanes {
			if l.BlockedCount == 0 && l.StalledCount == 0 && !l.Offline {
				continue
			}
			var items []core.FactoryLaneItem
			for _, it := range l.Items {
				if isAttentionLaneItem(it) {
					items = append(items, it)
				}
			}
			l.Items = items
			lanes = append(lanes, l)
		}
		snap.Lanes = lanes

		var events []core.FactoryEvent
		for _, ev := range snap.Events {
			if ev.Tone == core.ToneFail || ev.Tone == core.ToneWarn {
				events = append(events, ev)
			}
		}
		snap.Events = events
	}

	snap.NeedsYouCount = len(snap.Attention)
	snap.HostCount = len(snap.Lanes)
	runs, agents := 0, 0
	for _, l := range snap.Lanes {
		for _, it := range l.Items {
			switch it.Kind {
			case "run":
				runs++
			case "agent":
				agents++
			}
		}
	}
	snap.TotalRuns = runs
	snap.TotalAgents = agents
	return snap
}

func isAttentionLaneItem(it core.FactoryLaneItem) bool {
	if it.Stalled || it.Tone == core.ToneFail || it.Tone == core.ToneWarn {
		return true
	}
	switch strings.ToLower(it.State) {
	case "blocked", "failed", "stalled", "needs-input", "error":
		return true
	default:
		return false
	}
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
