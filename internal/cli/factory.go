package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// runFactory handles `factory [--json] [--ndjson] [--watch] [--interval DUR] [--count N] [--demo] [--host HOST] [--attention] [--offline-only]`:
// builds the normalized Factory snapshot (Needs You / Blocked rail, Live Host Lanes, and Moving Cards event stream)
// from Queues, Agents, and Tasks. Read-only.
func runFactory(rest []string, d Deps) int {
	fs := newFlagSet("factory")
	fs.SetOutput(d.Err)
	var o Options
	var asJSON, asNDJSON, watch, attentionOnly, offlineOnly bool
	var host string
	var interval time.Duration
	var count int
	jsonVar(d, fs, &asJSON, "print JSON")
	fs.BoolVar(&asNDJSON, "ndjson", false, "stream compact single-line JSON snapshots")
	fs.BoolVar(&watch, "watch", false, "poll and emit live Factory snapshots until interrupted")
	fs.DurationVar(&interval, "interval", 2*time.Second, "poll interval for --watch (min 10ms)")
	fs.IntVar(&count, "count", 0, "stop --watch after N snapshots (0 = unlimited)")
	fs.StringVar(&host, "host", "", "only show items and lanes for this host")
	fs.BoolVar(&attentionOnly, "attention", false, "only show Needs You / blocked / stalled items")
	fs.BoolVar(&offlineOnly, "offline-only", false, "only show offline host lanes and unreachable alerts")
	o.bind(fs, false, true)
	o.bindConfig(fs)
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "factory: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	if interval < 10*time.Millisecond {
		fmt.Fprintf(d.Err, "factory: --interval must be >= 10ms (got %v)\n", interval)
		return core.ExitUsage
	}
	if count < 0 {
		fmt.Fprintf(d.Err, "factory: --count must be >= 0 (got %d)\n", count)
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}

	hostFilter := strings.TrimSpace(host)
	baseCtx := d.base
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	if !watch {
		ctx, cancel := d.withTimeout(cliTimeout)
		defer cancel()
		snap := readFactoryOnce(ctx, d, o, hostFilter, attentionOnly, offlineOnly, false)
		if asNDJSON {
			return writeFactoryNDJSON(d.Out, snap)
		}
		if asJSON {
			jsonOut(d.Out, snap)
			return core.ExitOK
		}
		renderFactory(d.Out, snap)
		return core.ExitOK
	}

	watchCtx, stopSignals := signal.NotifyContext(baseCtx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	for iter := 0; count == 0 || iter < count; iter++ {
		if watchCtx.Err() != nil {
			return core.ExitOK
		}
		ctx, cancel := context.WithTimeout(watchCtx, cliTimeout)
		snap := readFactoryOnce(ctx, d, o, hostFilter, attentionOnly, offlineOnly, true)
		cancel()

		if asNDJSON || asJSON {
			if code := writeFactoryNDJSON(d.Out, snap); code != core.ExitOK {
				return code
			}
		} else {
			if iter > 0 {
				fmt.Fprintln(d.Out, "---")
			}
			renderFactory(d.Out, snap)
		}

		if count > 0 && iter+1 >= count {
			break
		}
		timer := time.NewTimer(interval)
		select {
		case <-watchCtx.Done():
			timer.Stop()
			return core.ExitOK
		case <-timer.C:
		}
	}
	return core.ExitOK
}

func readFactoryOnce(ctx context.Context, d Deps, o Options, host string, attentionOnly, offlineOnly, stampNow bool) core.FactorySnapshot {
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
	var now time.Time
	if stampNow {
		if d.Now != nil {
			now = d.Now()
		} else {
			now = time.Now()
		}
	}
	snap := core.BuildFactorySnapshot(core.FactoryInput{
		Queues: q,
		Agents: a,
		Tasks:  ts,
		Now:    now,
	})
	return filterFactorySnapshotWith(snap, host, attentionOnly, offlineOnly)
}

func writeFactoryNDJSON(w io.Writer, snap core.FactorySnapshot) int {
	b, err := json.Marshal(snap)
	if err != nil {
		return core.ExitFail
	}
	if _, err := w.Write(append(b, '\n')); err != nil {
		return core.ExitFail // a dead reader ends --watch instead of polling forever
	}
	return core.ExitOK
}

func filterFactorySnapshot(snap core.FactorySnapshot, host string, attentionOnly bool) core.FactorySnapshot {
	return filterFactorySnapshotWith(snap, host, attentionOnly, false)
}

func filterFactorySnapshotWith(snap core.FactorySnapshot, host string, attentionOnly, offlineOnly bool) core.FactorySnapshot {
	if host == "" && !attentionOnly && !offlineOnly {
		return snap
	}
	if host != "" {
		var attn []core.FactoryAttentionItem
		for _, it := range snap.Attention {
			if strings.EqualFold(it.Host, host) || strings.EqualFold(it.ID, host) {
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
	if offlineOnly {
		var lanes []core.FactoryHostLane
		offlineSet := make(map[string]bool)
		for _, l := range snap.Lanes {
			if l.Offline {
				lanes = append(lanes, l)
				offlineSet[strings.ToLower(l.Host)] = true
			}
		}
		snap.Lanes = lanes

		var attn []core.FactoryAttentionItem
		for _, it := range snap.Attention {
			if strings.EqualFold(it.Kind, "unreachable") || offlineSet[strings.ToLower(it.Host)] || offlineSet[strings.ToLower(it.ID)] {
				attn = append(attn, it)
			}
		}
		snap.Attention = attn

		var events []core.FactoryEvent
		for _, ev := range snap.Events {
			if offlineSet[strings.ToLower(ev.Host)] {
				events = append(events, ev)
			}
		}
		snap.Events = events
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
			if lane.SpendSummary != "" {
				fmt.Fprintf(w, "  spend=%s", lane.SpendSummary)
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
