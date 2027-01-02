package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

// runFactory handles `factory [--json] [--ndjson] [--watch] [--interval DUR] [--count N] [--demo] [--host HOST] [--attention] [--offline-only] [--fleet] [--remote URL] [--bearer-env VAR]`:
// builds the normalized Factory snapshot (Needs You / Blocked rail, Live Host Lanes, and Moving Cards event stream)
// from Queues, Agents, Tasks, and optional remote `/v1/factory` peers. Read-only.
func runFactory(rest []string, d Deps) int {
	fs := newFlagSet("factory")
	fs.SetOutput(d.Err)
	var o Options
	var asJSON, asNDJSON, watch, attentionOnly, offlineOnly, fleet bool
	var host, bearerEnv string
	var remoteArgs []string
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
	fs.BoolVar(&fleet, "fleet", false, "fetch and merge /v1/factory from [[hub.hosts]] in declarative config.toml")
	fs.Func("remote", "remote abacus host base URL or /v1/factory URL to merge (repeatable)", func(v string) error {
		for _, part := range strings.Split(v, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				remoteArgs = append(remoteArgs, trimmed)
			}
		}
		if len(remoteArgs) == 0 {
			return errors.New("needs a URL (for example http://nucbox:8420)")
		}
		return nil
	})
	fs.StringVar(&bearerEnv, "bearer-env", "", "env var holding optional bearer token for --remote hosts")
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
	if o.Demo && (fleet || len(remoteArgs) > 0) {
		fmt.Fprintln(d.Err, "factory: --fleet and --remote cannot be combined with demo mode")
		return core.ExitUsage
	}

	remoteTargets, code := resolveRemoteFactoryTargets(o, fleet, remoteArgs, strings.TrimSpace(bearerEnv), d)
	if code != core.ExitOK {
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
		snap := readFactoryOnce(ctx, d, o, remoteTargets, hostFilter, attentionOnly, offlineOnly, false)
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
		snap := readFactoryOnce(ctx, d, o, remoteTargets, hostFilter, attentionOnly, offlineOnly, true)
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

type remoteFactoryTarget struct {
	Name        string
	URL         string
	BearerToken string
}

type remoteFactoryResult struct {
	target  remoteFactoryTarget
	snap    core.FactorySnapshot
	skipped bool
	err     error
}

func resolveRemoteFactoryTargets(o Options, fleet bool, remoteArgs []string, bearerEnv string, d Deps) ([]remoteFactoryTarget, int) {
	if o.Demo {
		return nil, core.ExitOK
	}
	var targets []remoteFactoryTarget
	seenURLs := map[string]bool{}
	addTarget := func(name, rawURL, token string) error {
		endpoint, fallbackHost, err := resolveFactoryEndpointURL(rawURL)
		if err != nil {
			return err
		}
		if seenURLs[endpoint] {
			return nil
		}
		seenURLs[endpoint] = true
		hostName := strings.TrimSpace(core.Sanitize(name))
		if hostName == "" {
			hostName = fallbackHost
		}
		targets = append(targets, remoteFactoryTarget{
			Name:        hostName,
			URL:         endpoint,
			BearerToken: token,
		})
		return nil
	}

	if fleet {
		cfgPath, err := resolveFactoryConfigPath(o, d)
		if err != nil {
			fmt.Fprintf(d.Err, "factory: --fleet: %v\n", err)
			return nil, core.ExitFail
		}
		cfg, err := core.LoadDeclarativeConfig(cfgPath)
		if err != nil {
			fmt.Fprintf(d.Err, "factory: load %s: %v\n", core.Sanitize(cfgPath), err)
			return nil, core.ExitFail
		}
		for _, h := range cfg.Hub.Hosts {
			tokenEnv := strings.TrimSpace(h.BearerTokenEnv)
			if tokenEnv == "" {
				tokenEnv = strings.TrimSpace(cfg.Hub.TokenEnv)
			}
			var tok string
			if tokenEnv != "" {
				tok = strings.TrimSpace(d.getenv(tokenEnv))
			}
			if err := addTarget(h.Name, h.URL, tok); err != nil {
				fmt.Fprintf(d.Err, "factory: invalid host %q in %s: %v\n", core.Sanitize(h.Name), core.Sanitize(cfgPath), err)
				return nil, core.ExitFail
			}
		}
	}

	var remoteToken string
	if bearerEnv != "" {
		remoteToken = strings.TrimSpace(d.getenv(bearerEnv))
	}
	for _, raw := range remoteArgs {
		if err := addTarget("", raw, remoteToken); err != nil {
			fmt.Fprintf(d.Err, "factory: --remote %q: %v\n", core.Sanitize(raw), err)
			return nil, core.ExitUsage
		}
	}
	return targets, core.ExitOK
}

// resolveFactoryConfigPath matches the rest of the CLI: --config wins, then ABACUS_CONFIG,
// then the default ~/.config/abacus/config.toml (with ~ expansion for explicit paths).
func resolveFactoryConfigPath(o Options, d Deps) (string, error) {
	raw := strings.TrimSpace(o.ConfigFile)
	if raw == "" {
		raw = strings.TrimSpace(d.getenv("ABACUS_CONFIG"))
	}
	if raw == "" {
		return core.DefaultDeclarativeConfigPath()
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", errors.New("cannot resolve home directory")
		}
		if raw == "~" {
			return home, nil
		}
		return filepath.Join(home, raw[2:]), nil
	}
	return raw, nil
}

func resolveFactoryEndpointURL(raw string) (endpointURL, fallbackHost string, err error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", fmt.Errorf("scheme must be http or https (got %q)", u.Scheme)
	}
	if u.Host == "" || strings.TrimSpace(u.Hostname()) == "" {
		return "", "", errors.New("missing host")
	}
	if u.User != nil {
		return "", "", errors.New("embedded credentials are forbidden in remote URLs")
	}
	u.Fragment = ""
	trimmedPath := strings.TrimRight(u.Path, "/")
	switch {
	case trimmedPath == "":
		u.Path = "/v1/factory"
	case strings.HasSuffix(trimmedPath, "/factory"):
		u.Path = trimmedPath
	default:
		u.Path = trimmedPath + "/v1/factory"
	}
	// Keep the port in the fallback host name so two peers on one machine do not collide.
	return u.String(), strings.TrimSpace(core.Sanitize(u.Host)), nil
}

func readFactoryOnce(ctx context.Context, d Deps, o Options, remoteTargets []remoteFactoryTarget, host string, attentionOnly, offlineOnly, stampNow bool) core.FactorySnapshot {
	reg := d.detect(ctx, o)
	var (
		wg      sync.WaitGroup
		in      core.FactoryInput
		a       core.AgentsReport
		ts      core.TaskSnapshot
		remotes []remoteFactoryResult
		own     []core.FactorySourceRead // the configured adapter, when it has no queue to report
		sources []core.FactorySourceRead
		lambeIn bool // the in-process read already holds lambe's runs
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		// The built-in lambe adapter answers for one daemon. The Queues provider knows that and
		// merges when there are several daemons, or other hosts, so lambe is always read through it.
		if argv := factoryAdapterArgv(d, o); len(argv) > 0 && core.BuiltinAdapter(argv) != "lambe" {
			if rep, ok := readFactoryAdapterQueues(ctx, argv); ok {
				in.Queues = rep
				return
			}
			// Most adapters claim no queue or history. Dropping them for that hid all they do
			// answer, so their lanes and attention are shown beside the in-process read.
			own = core.ReadFactorySources(ctx, []core.FactorySource{core.NewFactorySource(argv)})
		}
		if o.Demo {
			in.Queues = core.ReadDomain(ctx, reg, core.DomainQueues).Queues
			return
		}
		got, failed, live := core.ReadFactoryQueues(ctx, reg, d.now())
		if !live { // no daemon to read: lambe itself may still know its runs
			if argv := factoryAdapterArgv(d, o); len(argv) > 0 {
				if rep, ok := readFactoryAdapterQueues(ctx, argv); ok {
					got = core.FactoryInput{Queues: rep} // what could not be read still is
				}
			}
		}
		in, own = got, append(own, failed...)
		lambeIn = true
	}()
	go func() {
		defer wg.Done()
		sources = core.ReadFactorySources(ctx, factorySources(d, o))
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
	if len(remoteTargets) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			remotes = fetchRemoteFactorySnapshots(ctx, remoteTargets)
		}()
	}
	wg.Wait()
	var now time.Time
	if stampNow {
		now = d.now()
	}
	in.Agents, in.Tasks, in.Now = a, ts, now
	if lambeIn {
		sources = slices.DeleteFunc(sources, func(r core.FactorySourceRead) bool { return r.Name == "lambe" })
	}
	snap := core.FactoryView(in, append(own, sources...))
	if len(remotes) > 0 {
		snap = mergeRemoteFactorySnapshots(snap, remotes)
	}
	// A name of this machine still finds its lane, unless another lane has that name.
	if self, _ := os.Hostname(); (in.IsLocal(host) || strings.EqualFold(host, self)) && !slices.ContainsFunc(snap.Lanes, func(l core.FactoryHostLane) bool { return strings.EqualFold(l.Host, host) }) {
		host = "local"
	}
	return filterFactorySnapshotWith(snap, host, attentionOnly, offlineOnly)
}

func fetchRemoteFactorySnapshots(ctx context.Context, targets []remoteFactoryTarget) []remoteFactoryResult {
	results := make([]remoteFactoryResult, len(targets))
	client := &http.Client{Timeout: 5 * time.Second}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(idx int, target remoteFactoryTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[idx] = fetchOneRemoteFactory(ctx, client, target)
		}(i, t)
	}
	wg.Wait()
	return results
}

func fetchOneRemoteFactory(ctx context.Context, client *http.Client, target remoteFactoryTarget) remoteFactoryResult {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target.URL, nil)
	if err != nil {
		return remoteFactoryResult{target: target, err: err}
	}
	req.Header.Set("Accept", "application/json")
	if target.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+target.BearerToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		return remoteFactoryResult{target: target, err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return remoteFactoryResult{target: target, skipped: true}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return remoteFactoryResult{
			target: target,
			err:    fmt.Errorf("HTTP %d (%s)", resp.StatusCode, http.StatusText(resp.StatusCode)),
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, probes.MaxPayloadBytes+1))
	if err != nil {
		return remoteFactoryResult{target: target, err: err}
	}
	if len(body) > probes.MaxPayloadBytes {
		return remoteFactoryResult{target: target, err: probes.ErrPayloadTooLarge}
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		return remoteFactoryResult{target: target, err: fmt.Errorf("invalid factory JSON: %w", err)}
	}
	return remoteFactoryResult{target: target, snap: sanitizeRemoteFactorySnapshot(snap)}
}

// sanitizeRemoteFactorySnapshot treats a peer's /v1/factory response as untrusted data,
// matching the sanitization core.BuildFactorySnapshot applies to local inputs.
func sanitizeRemoteFactorySnapshot(snap core.FactorySnapshot) core.FactorySnapshot {
	clean := func(s string) string { return strings.TrimSpace(core.Sanitize(s)) }
	cleanOrigin := func(o core.Origin) core.Origin {
		return core.Origin{
			Instance: clean(o.Instance),
			SSHHost:  clean(o.SSHHost),
			ReadOnly: clean(o.ReadOnly),
		}
	}
	for i := range snap.Attention {
		a := &snap.Attention[i]
		a.Kind = clean(a.Kind)
		a.ID = clean(a.ID)
		a.Title = clean(a.Title)
		a.URL = clean(a.URL)
		a.Host = clean(a.Host)
		a.Reason = clean(a.Reason)
		a.Detail = clean(a.Detail)
		a.Since = clean(a.Since)
		a.Tone = core.Tone(clean(string(a.Tone)))
		a.Origin = cleanOrigin(a.Origin)
	}
	for i := range snap.Lanes {
		l := &snap.Lanes[i]
		l.Host = clean(l.Host)
		l.QuotaSummary = clean(l.QuotaSummary)
		l.SpendSummary = clean(l.SpendSummary)
		for j := range l.Items {
			it := &l.Items[j]
			it.Key = clean(it.Key)
			it.Kind = clean(it.Kind)
			it.ID = clean(it.ID)
			it.Title = clean(it.Title)
			it.Host = clean(it.Host)
			it.Step = clean(it.Step)
			it.State = clean(it.State)
			it.Workflow = clean(it.Workflow)
			it.Actor = clean(it.Actor)
			it.Duration = clean(it.Duration)
			it.Tone = core.Tone(clean(string(it.Tone)))
			it.Detail = clean(it.Detail)
			it.URL = clean(it.URL)
			it.Origin = cleanOrigin(it.Origin)
		}
	}
	for i := range snap.Events {
		ev := &snap.Events[i]
		ev.ID = clean(ev.ID)
		ev.Title = clean(ev.Title)
		ev.FromStage = clean(ev.FromStage)
		ev.ToStage = clean(ev.ToStage)
		ev.Host = clean(ev.Host)
		ev.Detail = clean(ev.Detail)
		ev.At = clean(ev.At)
		ev.Tone = core.Tone(clean(string(ev.Tone)))
		ev.Origin = cleanOrigin(ev.Origin)
	}
	if snap.OfflineHosts != nil {
		cleaned := make([]string, 0, len(snap.OfflineHosts))
		for _, h := range snap.OfflineHosts {
			if h = clean(h); h != "" {
				cleaned = append(cleaned, h)
			}
		}
		snap.OfflineHosts = cleaned
	}
	return snap
}

func rewriteRemoteFactoryHost(raw, peerName string) string {
	clean := strings.TrimSpace(core.Sanitize(raw))
	if clean == "" || strings.EqualFold(clean, "local") {
		return peerName
	}
	return clean
}

func mergeRemoteFactorySnapshots(base core.FactorySnapshot, remotes []remoteFactoryResult) core.FactorySnapshot {
	laneByKey := map[string]*core.FactoryHostLane{}
	laneItemKeys := map[string]map[string]bool{}
	ensureLane := func(host string) *core.FactoryHostLane {
		key := strings.ToLower(host)
		if l, ok := laneByKey[key]; ok {
			return l
		}
		l := &core.FactoryHostLane{Host: host}
		laneByKey[key] = l
		laneItemKeys[key] = map[string]bool{}
		return l
	}
	addLaneItem := func(lane *core.FactoryHostLane, it core.FactoryLaneItem) {
		key := strings.ToLower(lane.Host)
		if laneItemKeys[key][it.Key] {
			return
		}
		laneItemKeys[key][it.Key] = true
		lane.Items = append(lane.Items, it)
	}

	seenAttn := map[string]bool{}
	var attention []core.FactoryAttentionItem
	addAttn := func(it core.FactoryAttentionItem) {
		k := it.Kind + "\x00" + strings.ToLower(it.ID) + "\x00" + strings.ToLower(it.Host) + "\x00" + it.Instance
		if seenAttn[k] {
			return
		}
		seenAttn[k] = true
		attention = append(attention, it)
	}

	seenEvent := map[string]bool{}
	var events []core.FactoryEvent
	addEvent := func(ev core.FactoryEvent) {
		k := ev.ID + "\x00" + ev.FromStage + "\x00" + ev.ToStage + "\x00" + strings.ToLower(ev.Host) + "\x00" + ev.At
		if seenEvent[k] {
			return
		}
		seenEvent[k] = true
		events = append(events, ev)
	}

	offlineByKey := map[string]string{}
	addOffline := func(host string) {
		clean := strings.TrimSpace(core.Sanitize(host))
		if clean == "" {
			return
		}
		key := strings.ToLower(clean)
		if _, exists := offlineByKey[key]; !exists {
			offlineByKey[key] = clean
		}
		ensureLane(clean).Offline = true
	}

	for _, l := range base.Lanes {
		lane := ensureLane(l.Host)
		if l.QuotaSummary != "" {
			lane.QuotaSummary = l.QuotaSummary
		}
		if l.SpendSummary != "" {
			lane.SpendSummary = l.SpendSummary
		}
		if l.Offline {
			lane.Offline = true
		}
		for _, it := range l.Items {
			addLaneItem(lane, it)
		}
	}
	for _, it := range base.Attention {
		addAttn(it)
	}
	for _, ev := range base.Events {
		addEvent(ev)
	}
	for _, h := range base.OfflineHosts {
		addOffline(h)
	}

	for _, res := range remotes {
		if res.skipped {
			continue
		}
		peerName := res.target.Name
		if res.err != nil {
			addOffline(peerName)
			addAttn(core.FactoryAttentionItem{
				Kind:   "unreachable",
				ID:     peerName,
				Host:   peerName,
				Reason: "host unreachable",
				Detail: strings.TrimSpace(core.Sanitize(res.err.Error())),
				Tone:   core.ToneFail,
			})
			continue
		}

		for _, l := range res.snap.Lanes {
			host := rewriteRemoteFactoryHost(l.Host, peerName)
			lane := ensureLane(host)
			if lane.QuotaSummary == "" && l.QuotaSummary != "" {
				lane.QuotaSummary = strings.TrimSpace(core.Sanitize(l.QuotaSummary))
			}
			if lane.SpendSummary == "" && l.SpendSummary != "" {
				lane.SpendSummary = strings.TrimSpace(core.Sanitize(l.SpendSummary))
			}
			if l.Offline {
				addOffline(host)
			}
			for _, it := range l.Items {
				it.Host = rewriteRemoteFactoryHost(it.Host, host)
				if strings.Contains(it.Key, ":local:") {
					it.Key = strings.Replace(it.Key, ":local:", ":"+it.Host+":", 1)
				} else if it.Key == "" {
					it.Key = it.Kind + ":" + it.Host + ":" + it.ID
				}
				addLaneItem(lane, it)
			}
		}
		for _, it := range res.snap.Attention {
			it.Host = rewriteRemoteFactoryHost(it.Host, peerName)
			addAttn(it)
		}
		for _, ev := range res.snap.Events {
			ev.Host = rewriteRemoteFactoryHost(ev.Host, peerName)
			addEvent(ev)
		}
		for _, h := range res.snap.OfflineHosts {
			addOffline(rewriteRemoteFactoryHost(h, peerName))
		}
	}

	lanes := make([]core.FactoryHostLane, 0, len(laneByKey))
	totalRuns, totalAgents := 0, 0
	for _, lane := range laneByKey {
		sort.SliceStable(lane.Items, func(i, j int) bool {
			if lane.Items[i].Stalled != lane.Items[j].Stalled {
				return lane.Items[i].Stalled
			}
			if lane.Items[i].Kind != lane.Items[j].Kind {
				return lane.Items[i].Kind == "run"
			}
			return lane.Items[i].ID < lane.Items[j].ID
		})
		active, blocked, stalled := 0, 0, 0
		for _, it := range lane.Items {
			switch it.Kind {
			case "agent":
				totalAgents++
			default:
				totalRuns++
			}
			if it.Stalled {
				stalled++
			} else if isAttentionLaneItem(it) {
				blocked++
			} else if it.Kind == "session" {
				if it.Tone == core.ToneOK { // an idle session is listed, but nothing is active
					active++
				}
			} else if it.State != string(core.RunSettled) && it.State != string(core.RunCanceled) {
				active++
			}
		}
		lane.ActiveCount = active
		lane.BlockedCount = blocked
		lane.StalledCount = stalled
		lanes = append(lanes, *lane)
	}
	sort.Slice(lanes, func(i, j int) bool {
		if lanes[i].StalledCount != lanes[j].StalledCount {
			return lanes[i].StalledCount > lanes[j].StalledCount
		}
		if lanes[i].BlockedCount != lanes[j].BlockedCount {
			return lanes[i].BlockedCount > lanes[j].BlockedCount
		}
		if lanes[i].ActiveCount != lanes[j].ActiveCount {
			return lanes[i].ActiveCount > lanes[j].ActiveCount
		}
		return lanes[i].Host < lanes[j].Host
	})

	sort.SliceStable(attention, func(i, j int) bool {
		pi, pj := factoryAttentionPriority(attention[i].Kind), factoryAttentionPriority(attention[j].Kind)
		if pi != pj {
			return pi < pj
		}
		if attention[i].ID != attention[j].ID {
			return attention[i].ID < attention[j].ID
		}
		return attention[i].Host < attention[j].Host
	})

	var offlineHosts []string
	if len(offlineByKey) > 0 {
		offlineHosts = make([]string, 0, len(offlineByKey))
		for _, h := range offlineByKey {
			offlineHosts = append(offlineHosts, h)
		}
		sort.Strings(offlineHosts)
	}

	return core.FactorySnapshot{
		CollectedAt:   base.CollectedAt,
		Attention:     attention,
		Lanes:         lanes,
		Events:        events,
		OfflineHosts:  offlineHosts,
		TotalRuns:     totalRuns,
		TotalAgents:   totalAgents,
		NeedsYouCount: len(attention),
		HostCount:     len(lanes),
	}
}

// factoryAdapterArgv is the factory.v1 adapter argv for this run: the
// wiring's resolver (app.LambeAdapterArgv in production), or the default
// below when Deps carries none. Demo mode never uses an adapter.
func factoryAdapterArgv(d Deps, o Options) []string {
	if o.Demo {
		return nil
	}
	if d.FactoryAdapter != nil {
		return d.FactoryAdapter(o)
	}
	return defaultFactoryAdapterArgv(d, o)
}

// factorySources is the adapters read beside factoryAdapterArgv's. Demo mode has none.
func factorySources(d Deps, o Options) []core.FactorySource {
	if o.Demo || d.FactorySources == nil {
		return nil
	}
	return d.FactorySources(o)
}

// factorySourceModules runs each source's own doctor, so one that cannot be read fails `doctor` too.
func factorySourceModules(ctx context.Context, srcs []core.FactorySource) []core.ModuleReport {
	out := make([]core.ModuleReport, len(srcs))
	var wg sync.WaitGroup
	for i, s := range srcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checks, err := core.NewFactoryClient(s.Command).Doctor(ctx)
			if err != nil {
				checks = []core.Check{{Name: "adapter", Status: core.StatusFail, Detail: core.Sanitize(err.Error())}}
			}
			for j := range checks {
				checks[j].Detail, checks[j].Fix = core.Sanitize(checks[j].Detail), core.Sanitize(checks[j].Fix)
			}
			out[i] = core.ModuleReport{ID: "factory-" + s.Name, Name: "Factory source: " + s.Name,
				Detection: core.Detection{State: core.Ready}, Checks: checks}
		}()
	}
	wg.Wait()
	return out
}

// defaultFactoryAdapterArgv is the fallback when no wiring resolver is set
// (tests): ABACUS_FACTORY_ADAPTER (a JSON list of words) wins, else the
// factory_adapter setting, else the built-in lambe adapter when lambe is
// found the way the rest of abacus finds it — ABACUS_LAMBE_BIN, then the
// lambe_path setting, then an installed add-on, a legacy hash-dir copy, or
// PATH. The resolved binary and config are passed to the adapter, so it runs
// the same lambe abacus resolved.
func defaultFactoryAdapterArgv(d Deps, o Options) []string {
	if v := strings.TrimSpace(d.getenv("ABACUS_FACTORY_ADAPTER")); v != "" {
		if argv, err := core.ParseFactoryAdapter(v); err == nil {
			return argv
		}
		return nil
	}
	var cfg core.Config
	if st, err := configStore(d); err == nil {
		if c, err := st.Load(); err == nil {
			cfg = c
		}
	}
	if len(cfg.FactoryAdapter) > 0 {
		return cfg.FactoryAdapter
	}
	explicit := d.getenv("ABACUS_LAMBE_BIN")
	if explicit == "" {
		explicit = cfg.LambePath
	}
	f, _ := core.LocateFound("lambe", explicit, exec.LookPath)
	if f.Bin == "" {
		return nil
	}
	self, err := os.Executable()
	if err != nil || self == "" {
		return nil
	}
	argv := []string{self, "adapter", "lambe", "--lambe-bin", f.Bin}
	if cfgPath := lambeConfigDefault(d, o, cfg); cfgPath != "" {
		argv = append(argv, "--lambe-config", cfgPath)
	}
	if d := d.getenv("ABACUS_LAMBE_STATE_DIR"); d != "" {
		argv = append(argv, "--lambe-state-dir", d)
	}
	return argv
}

// lambeConfigDefault is the lambe config the default resolver passes: the
// --lambe-config flag, then ABACUS_LAMBE_CONFIG, then the saved lambe_config
// when its file is still there.
func lambeConfigDefault(d Deps, o Options, cfg core.Config) string {
	if o.LambeConfig != "" {
		return o.LambeConfig
	}
	if v := d.getenv("ABACUS_LAMBE_CONFIG"); v != "" {
		return v
	}
	if cfg.LambeConfig != "" {
		if fi, err := os.Stat(cfg.LambeConfig); err == nil && fi.Mode().IsRegular() {
			return cfg.LambeConfig
		}
	}
	return ""
}

// readFactoryAdapterQueues reads one adapter's runs, queue, history and
// attention and builds the Queues report from them. All four must succeed
// for the adapter to replace the in-process Queues read; a partial answer
// falls back to the in-process read, never a half-merged one.
func readFactoryAdapterQueues(ctx context.Context, argv []string) (core.QueuesReport, bool) {
	client := core.NewFactoryClient(argv)
	runs, err := client.Runs(ctx)
	if err != nil {
		return core.QueuesReport{}, false
	}
	queue, err := client.Queue(ctx)
	if err != nil {
		return core.QueuesReport{}, false
	}
	history, err := client.History(ctx)
	if err != nil {
		return core.QueuesReport{}, false
	}
	attn, err := client.Attention(ctx)
	if err != nil {
		return core.QueuesReport{}, false
	}
	return core.QueuesReportFromAdapter(runs, queue, history, attn), true
}

func factoryAttentionPriority(kind string) int {
	switch kind {
	case core.FactorySourceError:
		return -1
	case "needs-input":
		return 0
	case "stalled":
		return 1
	case "failed":
		return 2
	case "blocked":
		return 3
	case "quota":
		return 4
	default:
		return 5
	}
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
			case "agent":
				agents++
			default:
				runs++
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
	if it.Kind == "session" { // its adapter sets the tone; an old failure keeps its state and stops asking
		return false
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
			fmt.Fprintf(w, "    [%s] %s", item.Reason, item.Label())
			if item.Host != "" {
				fmt.Fprintf(w, "  @%s", item.Host)
			}
			if item.Since != "" {
				fmt.Fprintf(w, "  (%s)", item.Since)
			}
			if item.Detail != "" {
				fmt.Fprintf(w, "  - %s", item.Detail)
			}
			if item.URL != "" {
				fmt.Fprintf(w, "  %s", item.URL)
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
				if it.Kind == "session" {
					for _, s := range []string{it.Actor, it.Duration, it.Step} {
						if s != "" {
							fmt.Fprintf(w, "  %s", s)
						}
					}
				}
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
