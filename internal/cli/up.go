package cli

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/localtasks"
	"github.com/andrew-bierman/abacus/internal/probes"
)

const upUsage = "usage: up [--config PATH] [--listen ADDR] [--token-env VAR] [--ttl DURATION] [--tasks-dir PATH] [--no-qr] [--once] [--json]\n\n" +
	"Starts the host HTTP probe server serving TTL-cached abacus.*.v1 probe contracts (/quota, /spend, /tasks, /cards), live /factory snapshots, and /pair discovery metadata, and prints the pairing URL + QR code.\n"

func runUp(rest []string, d Deps) int {
	fs := newFlagSet("up")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	cfgPath := fs.String("config", "", "path to declarative config.toml")
	listen := fs.String("listen", "", "listen address (default from config.toml or 127.0.0.1:8443)")
	tokenEnv := fs.String("token-env", "", "env var holding optional bearer token")
	ttl := fs.Duration("ttl", 60*time.Second, "probe cache TTL")
	tasksDir := fs.String("tasks-dir", "", "local tasks directory/file (tk, tasks.json, Markdown) to serve at /tasks")
	noQR := fs.Bool("no-qr", false, "omit pairing QR code")
	once := fs.Bool("once", false, "start, print pairing info, and exit immediately")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprint(d.Err, upUsage)
		return core.ExitUsage
	}

	resolvedListen := strings.TrimSpace(*listen)
	resolvedTokenEnv := strings.TrimSpace(*tokenEnv)
	resolvedPath := strings.TrimSpace(*cfgPath)
	if resolvedPath == "" {
		if p, err := core.DefaultDeclarativeConfigPath(); err == nil {
			if _, statErr := os.Stat(p); statErr == nil {
				resolvedPath = p
			}
		}
	}
	var configuredProbes []core.ProbeConfig
	var localTaskSources []core.LocalTaskSourceConfig
	var cfg core.DeclarativeConfig
	if resolvedPath != "" {
		var err error
		cfg, err = core.LoadDeclarativeConfig(resolvedPath)
		if err != nil {
			fmt.Fprintf(d.Err, "up: load %s: %v\n", core.Sanitize(resolvedPath), err)
			return core.ExitFail
		}
		if resolvedListen == "" && cfg.Hub.Listen != "" {
			resolvedListen = cfg.Hub.Listen
		}
		if resolvedTokenEnv == "" && cfg.Hub.TokenEnv != "" {
			resolvedTokenEnv = cfg.Hub.TokenEnv
		}
		configuredProbes = cfg.Probes
		localTaskSources = append(localTaskSources, cfg.Tasks.LocalTasks...)
	} else {
		hasCCSwap := false
		for _, presetName := range probes.PresetNames() {
			if presetName == "cswap" && hasCCSwap {
				continue
			}
			if _, lookErr := exec.LookPath(presetName); lookErr == nil {
				if presetName == "ccswap" {
					hasCCSwap = true
				}
				configuredProbes = append(configuredProbes, core.ProbeConfig{Name: presetName, Preset: presetName})
			}
		}
	}
	if td := strings.TrimSpace(*tasksDir); td != "" {
		localTaskSources = append(localTaskSources, core.LocalTaskSourceConfig{Path: td})
	}
	if resolvedListen == "" {
		resolvedListen = "127.0.0.1:8443"
	}

	var resolvedProbes []core.ProbeConfig
	for _, cp := range configuredProbes {
		rp, err := probes.ResolveProbePreset(cp)
		if err != nil {
			fmt.Fprintf(d.Err, "up: probe %q: %v\n", cp.Name, err)
			return core.ExitFail
		}
		resolvedProbes = append(resolvedProbes, rp)
	}

	var bearer string
	if resolvedTokenEnv != "" {
		bearer = d.getenv(resolvedTokenEnv)
		if bearer == "" {
			fmt.Fprintf(d.Err, "up: warning: $%s is unset; serving without bearer auth\n", core.Sanitize(resolvedTokenEnv))
		}
	}

	var dropins []probes.Dropin
	if dir, derr := probes.DefaultDropinsDir(); derr == nil {
		if found, ferr := probes.DiscoverDropins(dir); ferr == nil {
			dropins = found
		}
	}

	// The commands and scripts that answer a request run without the tokens abacus itself uses.
	dropEnv := probeTokenEnv(cfg, resolvedTokenEnv)
	hostname, _ := os.Hostname()
	srv := probes.NewHostServer(probes.HostServerConfig{
		Host:              hostname,
		ListenAddr:        resolvedListen,
		BearerToken:       bearer,
		DefaultTTL:        *ttl,
		QuotaProducer:     withoutProbeEnv(buildQuotaProducer(hostname, resolvedProbes, dropins, d.getenv), dropEnv),
		SpendProducer:     withoutProbeEnv(buildSpendProducer(hostname, resolvedProbes, dropins, d.getenv), dropEnv),
		TasksProducer:     withoutProbeEnv(buildTasksProducer(hostname, resolvedProbes, dropins, localTaskSources, d.getenv), dropEnv),
		CardsDeckProducer: withoutProbeEnv(buildCardsDeckProducer(hostname, resolvedProbes, dropins, d.getenv), dropEnv),
		FactoryProducer:   buildFactoryProducer(d),
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	boundAddr, shutdown, err := srv.Start(ctx)
	if err != nil {
		fmt.Fprintf(d.Err, "up: %v\n", err)
		return core.ExitFail
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = shutdown(shutCtx)
	}()

	pairURL := buildPairingURL(boundAddr)
	// Prefer the canonical abacus://pair URI (token redacted in logs, QR
	// carries the real token) when the endpoint is scannable from another
	// device. Any Encode failure — loopback-only bind, bad probe name, or
	// a URI over the QR byte cap — falls back to the plain endpoint URL,
	// and says so instead of silently dropping the pairing URI.
	pairURI, qrPayload := "", pairURL
	if encoded, err := (PairingURI{
		Version: PairingURIVersion,
		Host:    hostname,
		URL:     pairURL,
		Token:   bearer,
		Probes:  probeNames(resolvedProbes),
	}).Encode(); err == nil {
		pairURI = encoded
		qrPayload = encoded
	} else {
		fmt.Fprintf(d.Err, "up: pairing URI unavailable (%s); using plain URL\n", core.Sanitize(err.Error()))
	}
	redactedPairingURI := ""
	if pairURI != "" {
		redactedPairingURI = (PairingURI{Version: PairingURIVersion, Host: hostname, URL: pairURL, Token: "***", Probes: probeNames(resolvedProbes)}).RedactedString()
	}
	joinCmd := buildJoinCommand(pairURL, hostname, resolvedTokenEnv)
	if *asJSON {
		jsonOut(d.Out, struct {
			URL         string   `json:"url"`
			PairingURI  string   `json:"pairing_uri,omitempty"`
			JoinCommand string   `json:"join_command,omitempty"`
			Listen      string   `json:"listen"`
			Host        string   `json:"host"`
			TokenEnv    string   `json:"token_env,omitempty"`
			AuthSet     bool     `json:"auth_set"`
			Endpoints   []string `json:"endpoints"`
		}{
			URL:         pairURL,
			PairingURI:  redactedPairingURI,
			JoinCommand: joinCmd,
			Listen:      boundAddr,
			Host:        hostname,
			TokenEnv:    resolvedTokenEnv,
			AuthSet:     bearer != "",
			Endpoints:   []string{"/healthz", "/pair", "/quota", "/spend", "/tasks", "/cards", "/factory"},
		})
	} else {
		fmt.Fprintf(d.Out, "Serving probes on %s (pairing URL: %s)\n", boundAddr, pairURL)
		if pairURI != "" {
			fmt.Fprintf(d.Out, "  Pairing URI: %s\n", redactedPairingURI)
		}
		fmt.Fprintf(d.Out, "  Endpoints: %s/quota  %s/spend  %s/tasks  %s/cards  %s/factory  %s/pair  %s/healthz\n", pairURL, pairURL, pairURL, pairURL, pairURL, pairURL, pairURL)
		if bearer != "" {
			fmt.Fprintf(d.Out, "  Auth: bearer token from $%s\n", resolvedTokenEnv)
		}
		if joinCmd != "" {
			fmt.Fprintf(d.Out, "  Join from hub: %s\n", joinCmd)
		}
		if !*noQR {
			fmt.Fprintf(d.Out, "\nScan to pair host:\n%s", probes.RenderPairingQR(qrPayload))
		}
	}

	if *once {
		return core.ExitOK
	}

	<-ctx.Done()
	return core.ExitOK
}

// probeNames returns the names of resolved probes, in order, for a pairing URI.
func probeNames(list []core.ProbeConfig) []string {
	names := make([]string, 0, len(list))
	for _, p := range list {
		if name := strings.TrimSpace(p.Name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func buildJoinCommand(pairURL, host, tokenEnv string) string {
	u, err := url.Parse(strings.TrimSpace(pairURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	q := u.Query()
	if cleanHost := strings.TrimSpace(core.Sanitize(host)); cleanHost != "" {
		q.Set("host", cleanHost)
	}
	flag := ""
	if cleanEnv := strings.TrimSpace(core.Sanitize(tokenEnv)); pairingTokenEnv(cleanEnv) {
		q.Set("token_env", cleanEnv)
	} else if initEnvVarNameRE.MatchString(cleanEnv) {
		flag = " --token-env " + cleanEnv // a URL may not choose this one
	}
	u.RawQuery = q.Encode()
	return fmt.Sprintf("%s init --join '%s'%s --yes", brand.Name, u.String(), flag)
}

func buildPairingURL(boundAddr string) string {
	host, port, err := net.SplitHostPort(boundAddr)
	if err != nil {
		return "http://" + boundAddr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		if tsIP := tailscaleIPv4(); tsIP != "" {
			host = tsIP
		} else if lanIP := firstLANIPv4(); lanIP != "" {
			host = lanIP
		} else {
			host = "127.0.0.1"
		}
	}
	return "http://" + net.JoinHostPort(host, port)
}

func tailscaleIPv4() string {
	if _, err := exec.LookPath("tailscale"); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tailscale", "ip", "-4").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if ip := net.ParseIP(line); ip != nil && ip.To4() != nil {
		return ip.String()
	}
	return ""
}

func firstLANIPv4() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}
		if v4 := ipNet.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ""
}

const maxConcurrentUpProbes = 4

// withoutProbeEnv runs a producer with names kept from the probe commands and drop-ins it starts.
func withoutProbeEnv[T any](produce func(context.Context) (T, error), names []string) func(context.Context) (T, error) {
	if produce == nil {
		return nil
	}
	return func(ctx context.Context) (T, error) { return produce(probes.WithoutEnv(ctx, names...)) }
}

func collectProbePayloads[T any](ctx context.Context, list []core.ProbeConfig, dropins []probes.Dropin, getenv func(string) string) []T {
	total := len(list) + len(dropins)
	if total == 0 || ctx.Err() != nil {
		return nil
	}
	results := make([]T, total)
	ok := make([]bool, total)
	sem := make(chan struct{}, maxConcurrentUpProbes)
	var wg sync.WaitGroup
loop:
	for i := 0; i < total; i++ {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func(idx int) {
			defer func() {
				<-sem
				wg.Done()
			}()
			var decoded any
			var err error
			if idx < len(list) {
				decoded, err = executeAndValidateProbe(ctx, list[idx], getenv)
			} else {
				decoded, err = probes.RunDropin(ctx, dropins[idx-len(list)])
			}
			if err == nil {
				if typed, match := decoded.(T); match {
					results[idx] = typed
					ok[idx] = true
				}
			}
		}(i)
	}
	wg.Wait()
	var out []T
	for i := range results {
		if ok[i] {
			out = append(out, results[i])
		}
	}
	return out
}

func buildQuotaProducer(hostname string, list []core.ProbeConfig, dropins []probes.Dropin, getenv func(string) string) func(context.Context) (probes.QuotaPayload, error) {
	var quotaProbes []core.ProbeConfig
	for _, p := range list {
		if p.Contract == probes.SchemaQuotaV1 {
			quotaProbes = append(quotaProbes, p)
		}
	}
	if len(quotaProbes) == 0 && len(dropins) == 0 {
		return nil
	}
	return func(ctx context.Context) (probes.QuotaPayload, error) {
		out := probes.QuotaPayload{
			Schema:      probes.SchemaQuotaV1,
			Host:        hostname,
			CollectedAt: time.Now().UTC().Format(time.RFC3339),
			Entries:     []probes.QuotaEntry{},
		}
		for _, q := range collectProbePayloads[probes.QuotaPayload](ctx, quotaProbes, dropins, getenv) {
			out.Entries = append(out.Entries, q.Entries...)
		}
		return out, nil
	}
}

func buildSpendProducer(hostname string, list []core.ProbeConfig, dropins []probes.Dropin, getenv func(string) string) func(context.Context) (probes.SpendPayload, error) {
	var spendProbes []core.ProbeConfig
	for _, p := range list {
		if p.Contract == probes.SchemaSpendV1 {
			spendProbes = append(spendProbes, p)
		}
	}
	if len(spendProbes) == 0 && len(dropins) == 0 {
		return nil
	}
	return func(ctx context.Context) (probes.SpendPayload, error) {
		out := probes.SpendPayload{
			Schema:      probes.SchemaSpendV1,
			Host:        hostname,
			Currency:    "USD",
			CollectedAt: time.Now().UTC().Format(time.RFC3339),
			Entries:     []probes.SpendEntry{},
		}
		for _, s := range collectProbePayloads[probes.SpendPayload](ctx, spendProbes, dropins, getenv) {
			out.Entries = append(out.Entries, s.Entries...)
		}
		return out, nil
	}
}

func buildTasksProducer(hostname string, list []core.ProbeConfig, dropins []probes.Dropin, localSources []core.LocalTaskSourceConfig, getenv func(string) string) func(context.Context) (probes.TasksPayload, error) {
	var tasksProbes []core.ProbeConfig
	for _, p := range list {
		if p.Contract == probes.SchemaTasksV1 {
			tasksProbes = append(tasksProbes, p)
		}
	}
	if len(tasksProbes) == 0 && len(dropins) == 0 && len(localSources) == 0 {
		return nil
	}
	return func(ctx context.Context) (probes.TasksPayload, error) {
		out := probes.TasksPayload{
			Schema:      probes.SchemaTasksV1,
			Host:        hostname,
			CollectedAt: time.Now().UTC().Format(time.RFC3339),
			Entries:     []probes.TaskEntry{},
		}
		var localEntries [][]probes.TaskEntry
		if len(localSources) > 0 {
			localEntries = make([][]probes.TaskEntry, len(localSources))
			sem := make(chan struct{}, maxConcurrentUpProbes)
			var wg sync.WaitGroup
		localLoop:
			for i, lt := range localSources {
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					break localLoop
				}
				wg.Add(1)
				go func(idx int, path string) {
					defer func() {
						<-sem
						wg.Done()
					}()
					snap, err := localtasks.NewProvider(path).Snapshot(ctx)
					if err != nil {
						return
					}
					entries := make([]probes.TaskEntry, 0, len(snap.Issues))
					for _, issue := range snap.Issues {
						entry := probes.TaskEntry{
							ID:          issue.ID,
							Title:       issue.Title,
							Status:      issue.Status,
							Type:        issue.Type,
							Assignee:    issue.Assignee,
							Description: issue.Description,
							Notes:       issue.Notes,
							Labels:      issue.Labels,
						}
						if issue.Priority >= 0 && issue.Priority <= 4 {
							p := issue.Priority
							entry.Priority = &p
						}
						if len(issue.Deps) > 0 {
							deps := make([]string, 0, len(issue.Deps))
							for _, dep := range issue.Deps {
								if strings.TrimSpace(dep.DependsOn) != "" {
									deps = append(deps, dep.DependsOn)
								}
							}
							entry.DependsOn = deps
						}
						if !issue.CreatedAt.IsZero() {
							entry.CreatedAt = issue.CreatedAt.UTC().Format(time.RFC3339)
						}
						if !issue.UpdatedAt.IsZero() {
							entry.UpdatedAt = issue.UpdatedAt.UTC().Format(time.RFC3339)
						}
						if !issue.ClosedAt.IsZero() {
							entry.ClosedAt = issue.ClosedAt.UTC().Format(time.RFC3339)
						}
						entries = append(entries, entry)
					}
					localEntries[idx] = entries
				}(i, lt.Path)
			}
			wg.Wait()
			for _, batch := range localEntries {
				out.Entries = append(out.Entries, batch...)
			}
		}
		for _, tp := range collectProbePayloads[probes.TasksPayload](ctx, tasksProbes, dropins, getenv) {
			out.Entries = append(out.Entries, tp.Entries...)
		}
		return out, nil
	}
}

func buildCardsDeckProducer(hostname string, list []core.ProbeConfig, dropins []probes.Dropin, getenv func(string) string) func(context.Context) ([]probes.CardPayload, error) {
	var cardProbes []core.ProbeConfig
	for _, p := range list {
		if p.Contract == probes.SchemaCardV1 {
			cardProbes = append(cardProbes, p)
		}
	}
	if len(cardProbes) == 0 && len(dropins) == 0 {
		return nil
	}
	return func(ctx context.Context) ([]probes.CardPayload, error) {
		total := len(cardProbes) + len(dropins)
		batches := make([][]probes.CardPayload, total)
		sem := make(chan struct{}, maxConcurrentUpProbes)
		var wg sync.WaitGroup
	loop:
		for i := 0; i < total; i++ {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				break loop
			}
			wg.Add(1)
			go func(idx int) {
				defer func() {
					<-sem
					wg.Done()
				}()
				var decoded any
				var err error
				if idx < len(cardProbes) {
					decoded, err = executeAndValidateProbe(ctx, cardProbes[idx], getenv)
				} else {
					decoded, err = probes.RunDropin(ctx, dropins[idx-len(cardProbes)])
				}
				if err != nil {
					return
				}
				switch v := decoded.(type) {
				case probes.CardPayload:
					if v.Host == "" {
						v.Host = hostname
					}
					batches[idx] = []probes.CardPayload{v}
				case []probes.CardPayload:
					out := make([]probes.CardPayload, len(v))
					copy(out, v)
					for j := range out {
						if out[j].Host == "" {
							out[j].Host = hostname
						}
					}
					batches[idx] = out
				}
			}(i)
		}
		wg.Wait()

		var cards []probes.CardPayload
		for _, batch := range batches {
			cards = append(cards, batch...)
		}
		if len(cards) == 0 {
			cards = append(cards, probes.CardPayload{
				Schema:      probes.SchemaCardV1,
				ID:          "host-status",
				Title:       hostname,
				Host:        hostname,
				CollectedAt: time.Now().UTC().Format(time.RFC3339),
				Blocks: []probes.CardBlock{
					{Type: probes.BlockBadge, Label: "status", Value: "online"},
				},
			})
		}
		return cards, nil
	}
}

func buildCardsProducer(hostname string, list []core.ProbeConfig, dropins []probes.Dropin, getenv func(string) string) func(context.Context) (probes.CardPayload, error) {
	var cardProbes []core.ProbeConfig
	for _, p := range list {
		if p.Contract == probes.SchemaCardV1 {
			cardProbes = append(cardProbes, p)
		}
	}
	if len(cardProbes) == 0 && len(dropins) == 0 {
		return nil
	}
	return func(ctx context.Context) (probes.CardPayload, error) {
		for _, p := range cardProbes {
			decoded, err := executeAndValidateProbe(ctx, p, getenv)
			if err != nil {
				continue
			}
			if c, ok := decoded.(probes.CardPayload); ok {
				if c.Host == "" {
					c.Host = hostname
				}
				return c, nil
			}
		}
		for _, dr := range dropins {
			decoded, err := probes.RunDropin(ctx, dr)
			if err != nil {
				continue
			}
			if c, ok := decoded.(probes.CardPayload); ok {
				if c.Host == "" {
					c.Host = hostname
				}
				return c, nil
			}
		}
		return probes.CardPayload{
			Schema:      probes.SchemaCardV1,
			ID:          "host-status",
			Title:       hostname,
			Host:        hostname,
			CollectedAt: time.Now().UTC().Format(time.RFC3339),
			Blocks: []probes.CardBlock{
				{Type: probes.BlockBadge, Label: "status", Value: "online"},
			},
		}, nil
	}
}

func buildFactoryProducer(d Deps) func(context.Context) (core.FactorySnapshot, error) {
	if d.Build == nil {
		return nil
	}
	return func(ctx context.Context) (core.FactorySnapshot, error) {
		reg := d.detect(ctx, Options{LongLived: true})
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
		now := time.Now()
		if d.Now != nil {
			now = d.Now()
		}
		return core.BuildFactorySnapshot(core.FactoryInput{
			Queues: q,
			Agents: a,
			Tasks:  ts,
			Now:    now,
		}), nil
	}
}
