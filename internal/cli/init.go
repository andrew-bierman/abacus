package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

const initUsage = "usage: init [--out PATH] [--mode local|hub|client] [--listen ADDR] [--tailscale] [--probe-peers] [--reachable-only] [--include-mobile] [--join URL] [--host NAME] [--token-env VAR] [--merge] [--yes] [--dry-run] [--force] [--json] [--demo]\n\n" +
	"Detects installed companion tools, local project tasks, and optional Tailscale peers, or joins a remote host URL into config.toml.\n"

const (
	maxConcurrentPeerProbes = 6
	peerHealthProbeTimeout  = 1500 * time.Millisecond
)

var initEnvVarNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type companionTool struct {
	Name        string `json:"name"`
	Role        string `json:"role"`
	InstallHint string `json:"install_hint"`
	Path        string `json:"path,omitempty"`
	Installed   bool   `json:"installed"`
}

var companionCatalog = []companionTool{
	{Name: "git", Role: "git repositories", InstallHint: "Install git via your package manager"},
	{Name: "gh", Role: "GitHub Issues & Projects", InstallHint: "brew install gh"},
	{Name: "ccswap", Role: "multi-harness AI quota probe (preferred)", InstallHint: "brew install andrew-bierman/tap/ccswap"},
	{Name: "cswap", Role: "AI quota probe", InstallHint: "brew install andrew-bierman/tap/cswap"},
	{Name: "ccusage", Role: "Claude Code spend probe", InstallHint: "npm i -g ccusage"},
	{Name: "codexbar", Role: "Codex/Claude quota probe", InstallHint: "brew install steipete/tap/codexbar"},
	{Name: "rex", Role: "terminal mux", InstallHint: "https://www.superlogical.com/rex"},
	{Name: "lambe", Role: "agent supervisor", InstallHint: "brew install andrew-bierman/tap/lambe"},
	{Name: "pigeon", Role: "agent messaging & approval", InstallHint: "brew install andrew-bierman/tap/pigeon"},
	{Name: "tk", Role: "local Markdown tickets", InstallHint: "brew install wedow/tools/ticket"},
	{Name: "bd", Role: "Beads issue tracker", InstallHint: "brew install steveyegge/beads/bd"},
	{Name: "tailscale", Role: "tailnet peer discovery", InstallHint: "https://tailscale.com/download"},
	{Name: "claude", Role: "Claude Code CLI", InstallHint: "npm i -g @anthropic-ai/claude-code"},
	{Name: "codex", Role: "Codex CLI", InstallHint: "npm i -g @openai/codex"},
	{Name: "opencode", Role: "OpenCode CLI", InstallHint: "npm i -g opencode-ai"},
}

type tailscalePeer struct {
	Name      string `json:"name"`
	DNSName   string `json:"dns_name"`
	URL       string `json:"url"`
	OS        string `json:"os,omitempty"`
	Reachable bool   `json:"reachable,omitempty"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
}

type joinedHostSummary struct {
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	BearerTokenEnv string   `json:"bearer_token_env,omitempty"`
	Reachable      bool     `json:"reachable"`
	AuthRequired   bool     `json:"auth_required,omitempty"`
	Endpoints      []string `json:"endpoints,omitempty"`
	LatencyMS      int64    `json:"latency_ms,omitempty"`
}

type pairDiscoveryInfo struct {
	Host         string   `json:"host"`
	AuthRequired bool     `json:"auth_required"`
	TTLSeconds   int      `json:"ttl_seconds"`
	Endpoints    []string `json:"endpoints"`
}

type initReportMeta struct {
	Merged            bool               `json:"merged,omitempty"`
	AddedHosts        int                `json:"added_hosts,omitempty"`
	UpdatedHosts      int                `json:"updated_hosts,omitempty"`
	SkippedMobile     int                `json:"skipped_mobile,omitempty"`
	JoinedHost        *joinedHostSummary `json:"joined_host,omitempty"`
	BootstrapCommands []string           `json:"bootstrap_commands,omitempty"`
}

type initOptions struct {
	LookPath        func(string) (string, error)
	Cwd             func() (string, error)
	TailscaleStatus func(context.Context) ([]byte, error)
	ProbeHealth     func(ctx context.Context, baseURL string) (bool, time.Duration)
}

func runInit(rest []string, d Deps) int {
	return runInitWith(rest, d, initOptions{})
}

func runInitWith(rest []string, d Deps, opts initOptions) int {
	fs := newFlagSet("init")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	outPath := fs.String("out", "", "path to write config.toml (default: ~/.config/"+brand.Name+"/config.toml)")
	modeFlag := fs.String("mode", "", "hub mode: local, hub, or client (default: local, or hub with --tailscale/--join)")
	listenFlag := fs.String("listen", "", "hub listen address (default: 127.0.0.1:8443, or 0.0.0.0:8443 in hub mode)")
	withTailscale := fs.Bool("tailscale", false, "discover online Tailscale peers and populate [[hub.hosts]]")
	probePeers := fs.Bool("probe-peers", false, "probe discovered Tailscale peers' /healthz in parallel")
	reachableOnly := fs.Bool("reachable-only", false, "with --tailscale, include only peers whose /healthz responds OK")
	includeMobile := fs.Bool("include-mobile", false, "with --tailscale, include mobile/appliance peers (iOS, Android, tvOS)")
	joinURL := fs.String("join", "", "pair a remote host URL (e.g. from `abacus up`) and merge into config.toml")
	hostAlias := fs.String("host", "", "optional host alias for --join")
	tokenEnvFlag := fs.String("token-env", "", "bearer token env var name for --join (default: ABACUS_HOST_TOKEN)")
	mergeFlag := fs.Bool("merge", false, "merge discovered hosts into an existing config.toml instead of refusing")
	yes := fs.Bool("yes", false, "write config.toml without prompting")
	dryRun := fs.Bool("dry-run", false, "print detected tools and generated config.toml without writing")
	force := fs.Bool("force", false, "overwrite an existing config.toml")
	var o Options
	o.bind(fs, false, true)
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprint(d.Err, initUsage)
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	if o.Demo {
		// A demo plans against an invented machine: nothing here is looked up, opened or contacted.
		if code, refused := refuseDemoWrite(d, "init", *dryRun); refused {
			return code
		}
		for _, f := range []struct {
			name string
			set  bool
		}{{"tailscale", *withTailscale}, {"probe-peers", *probePeers}, {"reachable-only", *reachableOnly}, {"join", strings.TrimSpace(*joinURL) != ""},
			{"merge", *mergeFlag}, {"force", *force}, {"out", strings.TrimSpace(*outPath) != ""}} {
			if f.set {
				return failf(d, core.CodeRefused, "init: --%s is not available in demo mode: it contacts the network or names a real file\n", f.name)
			}
		}
		opts = initOptions{
			LookPath: func(name string) (string, error) { return "/demo/bin/" + name, nil },
			Cwd:      func() (string, error) { return "", nil },
		}
		*outPath = core.DemoDeclarativeConfigPath
	}

	rawJoin := strings.TrimSpace(*joinURL)
	if *reachableOnly && !*withTailscale {
		fmt.Fprintln(d.Err, "init: --reachable-only requires --tailscale")
		return core.ExitUsage
	}
	if *reachableOnly {
		*probePeers = true
	}

	mode := strings.ToLower(strings.TrimSpace(*modeFlag))
	if mode == "" {
		if *withTailscale || rawJoin != "" {
			mode = "hub"
		} else {
			mode = "local"
		}
	}
	switch mode {
	case "local", "hub", "client":
	default:
		fmt.Fprintf(d.Err, "init: --mode %q must be local, hub, or client\n", mode)
		return core.ExitUsage
	}

	listen := strings.TrimSpace(*listenFlag)
	if listen == "" {
		if mode == "hub" {
			listen = "0.0.0.0:8443"
		} else {
			listen = "127.0.0.1:8443"
		}
	}

	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	cwdFn := opts.Cwd
	if cwdFn == nil {
		cwdFn = os.Getwd
	}
	probeFn := opts.ProbeHealth
	if probeFn == nil {
		probeFn = probeHostHealthz
	}

	targetPath := strings.TrimSpace(*outPath)
	if targetPath == "" {
		var err error
		targetPath, err = core.DefaultDeclarativeConfigPath()
		if err != nil {
			fmt.Fprintf(d.Err, "init: %v\n", err)
			return core.ExitFail
		}
	}

	var meta initReportMeta
	var incomingHosts []core.HostConfig

	if rawJoin != "" {
		joined, err := parseJoinHost(rawJoin, *hostAlias, *tokenEnvFlag)
		if err != nil {
			fmt.Fprintf(d.Err, "init: --join: %v\n", err)
			return core.ExitUsage
		}
		probeCtx, cancel := context.WithTimeout(context.Background(), peerHealthProbeTimeout)
		var (
			ok           bool
			lat          time.Duration
			authRequired bool
			endpoints    []string
		)
		if opts.ProbeHealth == nil {
			if pairInfo, pairOK, pairLat := probeHostPairInfo(probeCtx, joined.URL); pairOK {
				ok = true
				lat = pairLat
				authRequired = pairInfo.AuthRequired
				endpoints = pairInfo.Endpoints
				// Auto-adopt the remote host's advertised name when --join was given a bare IP without --host or ?host=.
				explicitAlias := strings.TrimSpace(*hostAlias) != ""
				if !explicitAlias {
					if u, uerr := url.Parse(rawJoin); uerr == nil && strings.TrimSpace(u.Query().Get("host")) != "" {
						explicitAlias = true
					}
				}
				if !explicitAlias && net.ParseIP(joined.Name) != nil {
					if discovered := strings.TrimSpace(core.Sanitize(pairInfo.Host)); discovered != "" {
						joined.Name = discovered
					}
				}
			}
		}
		if !ok {
			ok, lat = probeFn(probeCtx, joined.URL)
		}
		cancel()
		meta.JoinedHost = &joinedHostSummary{
			Name:           joined.Name,
			URL:            joined.URL,
			BearerTokenEnv: joined.BearerTokenEnv,
			Reachable:      ok,
			AuthRequired:   authRequired,
			Endpoints:      endpoints,
			LatencyMS:      lat.Milliseconds(),
		}
		incomingHosts = append(incomingHosts, joined)
	}

	detected, missing := detectCompanions(lookPath)
	cwd, _ := cwdFn()
	var peers []tailscalePeer
	if *withTailscale {
		var skipped int
		peers, skipped = discoverTailscalePeersWith(opts, detected, *includeMobile)
		meta.SkippedMobile = skipped
		if *probePeers && len(peers) > 0 {
			probeCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			peers = probeTailscalePeers(probeCtx, peers, probeFn)
			cancel()
		}
		for _, p := range peers {
			if *reachableOnly && !p.Reachable {
				continue
			}
			incomingHosts = append(incomingHosts, core.HostConfig{Name: p.Name, URL: p.URL})
		}
		meta.BootstrapCommands = buildBootstrapCommands(peers)
	}

	exists := false
	if !o.Demo {
		_, statErr := os.Stat(targetPath)
		exists = statErr == nil
	}
	wantMerge := exists && !*force && (*mergeFlag || rawJoin != "")

	var tomlText string
	if wantMerge {
		existingCfg, err := core.LoadDeclarativeConfig(targetPath)
		if err != nil {
			fmt.Fprintf(d.Err, "init: load existing %s for merge: %v\n", core.Sanitize(targetPath), err)
			return core.ExitFail
		}
		// A discovered peer that did not answer a probe carries only a guessed URL: it must not
		// replace the URL of a host already configured.
		guessed := map[string]bool{}
		for _, p := range peers {
			guessed[strings.ToLower(p.Name)] = !p.Reachable
		}
		for _, h := range existingCfg.Hub.Hosts {
			name := strings.ToLower(strings.TrimSpace(h.Name))
			incomingHosts = slices.DeleteFunc(incomingHosts, func(inc core.HostConfig) bool {
				joined := meta.JoinedHost != nil && strings.EqualFold(inc.Name, meta.JoinedHost.Name)
				return !joined && guessed[name] && strings.ToLower(inc.Name) == name
			})
		}
		merged, added, updated := mergeHostsIntoConfig(existingCfg, incomingHosts)
		meta.Merged = true
		meta.AddedHosts = added
		meta.UpdatedHosts = updated
		tomlText = renderDeclarativeConfig(merged)
	} else {
		var configPeers []tailscalePeer
		for _, h := range incomingHosts {
			configPeers = append(configPeers, tailscalePeer{
				Name: h.Name,
				URL:  h.URL,
			})
		}
		if rawJoin != "" {
			// Preserve custom bearer_token_env on freshly created --join configs too.
			freshTOML := renderDeclarativeConfigTOMLWith(detected, cwd, mode, listen, nil)
			baseCfg, err := core.ParseDeclarativeTOML([]byte(freshTOML))
			if err != nil {
				fmt.Fprintf(d.Err, "init: generated invalid base config: %v\n", err)
				return core.ExitFail
			}
			merged, added, updated := mergeHostsIntoConfig(baseCfg, incomingHosts)
			meta.AddedHosts = added
			meta.UpdatedHosts = updated
			tomlText = renderDeclarativeConfig(merged)
		} else {
			tomlText = renderDeclarativeConfigTOMLWith(detected, cwd, mode, listen, configPeers)
		}
	}

	// Always validate our generated config.toml before writing.
	cfg, err := core.ParseDeclarativeTOML([]byte(tomlText))
	if err == nil {
		err = cfg.Validate()
	}
	if err != nil {
		fmt.Fprintf(d.Err, "init: generated invalid config: %v\n", err)
		return core.ExitFail
	}

	written := false
	if !*dryRun {
		if exists && !*force && !wantMerge {
			if *asJSON {
				jsonOut(d.Out, initReport(targetPath, detected, missing, peers, false, tomlText, meta))
				return core.ExitOK
			}
			fmt.Fprintf(d.Out, "init: %s already exists (pass --merge to add hosts or --force to overwrite)\n", core.Sanitize(targetPath))
			printCompanionSummary(d, detected, missing)
			return core.ExitOK
		}

		if !*yes {
			if !confirmWrite(d, targetPath, detected, missing) {
				fmt.Fprintln(d.Out, "init: canceled (nothing written)")
				return core.ExitOK
			}
		}

		if err := writeConfigAtomic(targetPath, []byte(tomlText)); err != nil {
			fmt.Fprintf(d.Err, "init: write %s: %v\n", core.Sanitize(targetPath), err)
			return core.ExitFail
		}
		written = true
	}

	if *asJSON {
		jsonOut(d.Out, initReport(targetPath, detected, missing, peers, written, tomlText, meta))
		return core.ExitOK
	}

	if meta.JoinedHost != nil {
		status := "unreachable (saved anyway)"
		if meta.JoinedHost.Reachable {
			status = fmt.Sprintf("reachable (%dms)", meta.JoinedHost.LatencyMS)
		}
		fmt.Fprintf(d.Out, "Host %s (%s): %s\n", meta.JoinedHost.Name, meta.JoinedHost.URL, status)
		if meta.JoinedHost.AuthRequired {
			envVar := meta.JoinedHost.BearerTokenEnv
			if envVar == "" {
				envVar = defaultHostTokenEnv
			}
			if d.getenv(envVar) == "" {
				fmt.Fprintf(d.Out, "  Auth required: export %s=<token> before running %s factory/tui\n", core.Sanitize(envVar), brand.Name)
			}
		}
	}
	printCompanionSummary(d, detected, missing)
	if len(peers) > 0 {
		fmt.Fprintf(d.Out, "Tailscale peers (%d):", len(peers))
		for _, p := range peers {
			if *probePeers {
				if p.Reachable {
					fmt.Fprintf(d.Out, " %s(ok)", p.Name)
				} else {
					fmt.Fprintf(d.Out, " %s(offline-probe)", p.Name)
				}
			} else {
				fmt.Fprintf(d.Out, " %s", p.Name)
			}
		}
		fmt.Fprintln(d.Out)
	}
	if meta.SkippedMobile > 0 {
		fmt.Fprintf(d.Out, "Skipped %d mobile/appliance tailnet peer(s) (pass --include-mobile to include)\n", meta.SkippedMobile)
	}
	if len(meta.BootstrapCommands) > 0 {
		fmt.Fprintln(d.Out, "Bootstrap peer hosts not yet serving probes:")
		for _, cmd := range meta.BootstrapCommands {
			fmt.Fprintf(d.Out, "  %s\n", cmd)
		}
	}
	if *dryRun {
		fmt.Fprintf(d.Out, "\n# Dry run (%s)\n%s", core.Sanitize(targetPath), tomlText)
	} else if written {
		if meta.Merged {
			fmt.Fprintf(d.Out, "\nMerged into %s (+%d added, %d updated)\nNext: run `%s config validate %s` or `%s factory`\n",
				core.Sanitize(targetPath), meta.AddedHosts, meta.UpdatedHosts, brand.Name, core.Sanitize(targetPath), brand.Name)
		} else {
			fmt.Fprintf(d.Out, "\nWrote %s\nNext: run `%s up` or `%s config validate %s`\n",
				core.Sanitize(targetPath), brand.Name, brand.Name, core.Sanitize(targetPath))
		}
	}
	return core.ExitOK
}

func detectCompanions(lookPath func(string) (string, error)) (detected []companionTool, missing []companionTool) {
	paths := make([]string, len(companionCatalog))
	var wg sync.WaitGroup
	for i, tool := range companionCatalog {
		wg.Add(1)
		go func(idx int, name string) {
			defer wg.Done()
			if p, err := lookPath(name); err == nil && p != "" {
				paths[idx] = p
			}
		}(i, tool.Name)
	}
	wg.Wait()
	for i, tool := range companionCatalog {
		t := tool
		if paths[i] != "" {
			t.Installed = true
			t.Path = paths[i]
			detected = append(detected, t)
		} else {
			missing = append(missing, t)
		}
	}
	return detected, missing
}

func discoverTailscalePeers(opts initOptions, detected []companionTool) []tailscalePeer {
	peers, _ := discoverTailscalePeersWith(opts, detected, false)
	return peers
}

func discoverTailscalePeersWith(opts initOptions, detected []companionTool, includeMobile bool) ([]tailscalePeer, int) {
	hasTS := false
	for _, t := range detected {
		if t.Name == "tailscale" {
			hasTS = true
			break
		}
	}
	statusFn := opts.TailscaleStatus
	if statusFn == nil {
		if !hasTS {
			return nil, 0
		}
		statusFn = func(ctx context.Context) ([]byte, error) {
			return exec.CommandContext(ctx, "tailscale", "status", "--json").Output()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := statusFn(ctx)
	if err != nil || len(raw) == 0 {
		return nil, 0
	}
	return parseTailscalePeersJSONWith(raw, includeMobile)
}

func isMobileOrApplianceOS(osName string) bool {
	switch strings.ToLower(strings.TrimSpace(osName)) {
	case "ios", "android", "tvos", "watchos":
		return true
	default:
		return false
	}
}

func parseTailscalePeersJSON(raw []byte) []tailscalePeer {
	peers, _ := parseTailscalePeersJSONWith(raw, false)
	return peers
}

func parseTailscalePeersJSONWith(raw []byte, includeMobile bool) ([]tailscalePeer, int) {
	var payload struct {
		Self struct {
			DNSName string `json:"DNSName"`
		} `json:"Self"`
		Peer map[string]struct {
			HostName     string   `json:"HostName"`
			DNSName      string   `json:"DNSName"`
			TailscaleIPs []string `json:"TailscaleIPs"`
			Online       bool     `json:"Online"`
			OS           string   `json:"OS"`
		} `json:"Peer"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, 0
	}
	selfDNS := strings.TrimSuffix(strings.TrimSpace(payload.Self.DNSName), ".")
	var peers []tailscalePeer
	seen := make(map[string]bool)
	skippedMobile := 0
	for _, p := range payload.Peer {
		if !p.Online {
			continue
		}
		osClean := core.Sanitize(strings.TrimSpace(p.OS))
		if !includeMobile && isMobileOrApplianceOS(osClean) {
			skippedMobile++
			continue
		}
		dns := strings.TrimSuffix(core.Sanitize(strings.TrimSpace(p.DNSName)), ".")
		if dns != "" && strings.EqualFold(dns, selfDNS) {
			continue
		}
		addr := dns
		scheme := "https"
		if addr == "" {
			for _, ipStr := range p.TailscaleIPs {
				if ip := net.ParseIP(strings.TrimSpace(ipStr)); ip != nil && ip.To4() != nil {
					addr = ip.String()
					scheme = "http"
					break
				}
			}
		}
		if addr == "" {
			continue
		}
		name := core.Sanitize(strings.TrimSpace(p.HostName))
		if name == "" {
			name, _, _ = strings.Cut(addr, ".")
		}
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		peers = append(peers, tailscalePeer{
			Name:    name,
			DNSName: dns,
			URL:     scheme + "://" + addr + ":8443",
			OS:      osClean,
		})
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].Name < peers[j].Name })
	return peers, skippedMobile
}

func probeTailscalePeers(ctx context.Context, peers []tailscalePeer, probeFn func(context.Context, string) (bool, time.Duration)) []tailscalePeer {
	out := make([]tailscalePeer, len(peers))
	copy(out, peers)
	if len(out) == 0 || probeFn == nil {
		return out
	}
	sem := make(chan struct{}, maxConcurrentPeerProbes)
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			for _, cand := range peerProbeCandidates(out[idx]) {
				pCtx, cancel := context.WithTimeout(ctx, peerHealthProbeTimeout)
				ok, lat := probeFn(pCtx, cand)
				cancel()
				if ok {
					out[idx].URL = cand
					out[idx].Reachable = true
					out[idx].LatencyMS = lat.Milliseconds()
					return
				}
			}
		}(i)
	}
	wg.Wait()
	return out
}

func peerProbeCandidates(p tailscalePeer) []string {
	host := p.DNSName
	if host == "" {
		if u, err := url.Parse(p.URL); err == nil && u.Hostname() != "" {
			host = u.Hostname()
		}
	}
	if host == "" {
		return nil
	}
	// Prefer direct HTTP :8443 (native `abacus up` over Tailscale WireGuard), then HTTPS :8443 and Tailscale Serve HTTPS :443.
	cands := []string{
		"http://" + host + ":8443",
		"https://" + host + ":8443",
	}
	if net.ParseIP(host) == nil {
		cands = append(cands, "https://"+host)
	}
	return cands
}

func probeHostHealthz(ctx context.Context, baseURL string) (bool, time.Duration) {
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/healthz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false, 0
	}
	start := time.Now()
	client := &http.Client{Timeout: peerHealthProbeTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return false, 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK, time.Since(start)
}

func probeHostPairInfo(ctx context.Context, baseURL string) (pairDiscoveryInfo, bool, time.Duration) {
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/v1/pair"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return pairDiscoveryInfo{}, false, 0
	}
	req.Header.Set("Accept", "application/json")
	start := time.Now()
	client := &http.Client{Timeout: peerHealthProbeTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return pairDiscoveryInfo{}, false, 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return pairDiscoveryInfo{}, false, 0
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if err != nil {
		return pairDiscoveryInfo{}, false, 0
	}
	var info pairDiscoveryInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return pairDiscoveryInfo{}, false, 0
	}
	return info, true, time.Since(start)
}

// tokenEnvPrefix bounds the variable names a pairing URL may choose.
var tokenEnvPrefix = strings.ToUpper(brand.Name) + "_"

func pairingTokenEnv(name string) bool { return strings.HasPrefix(name, tokenEnvPrefix) }

const defaultHostTokenEnv = "ABACUS_HOST_TOKEN"

func parseJoinHost(rawURL, hostOverride, tokenEnvOverride string) (core.HostConfig, error) {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return core.HostConfig{}, fmt.Errorf("pairing URL is required")
	}
	if core.Sanitize(raw) != raw {
		return core.HostConfig{}, fmt.Errorf("pairing URL contains control characters")
	}
	if strings.HasPrefix(strings.ToLower(raw), "abacus://") {
		// A scanned abacus://pair URI: parse it strictly, then join the
		// endpoint it carries (the token is one-time, so it becomes the
		// default bearer-token env name unless --token-env overrides it).
		p, err := ParsePairingURI(raw)
		if err != nil {
			return core.HostConfig{}, err
		}
		name := strings.TrimSpace(hostOverride)
		if name == "" {
			name = p.Host
		}
		tokenEnv := strings.TrimSpace(tokenEnvOverride)
		if tokenEnv == "" && p.Token != "" {
			tokenEnv = defaultHostTokenEnv
		}
		if tokenEnv != "" && !initEnvVarNameRE.MatchString(tokenEnv) {
			return core.HostConfig{}, fmt.Errorf("token_env %q must be an environment variable name (e.g. ABACUS_HOST_TOKEN)", core.Sanitize(tokenEnv))
		}
		return core.HostConfig{Name: name, URL: p.URL, BearerTokenEnv: tokenEnv}, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return core.HostConfig{}, fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return core.HostConfig{}, fmt.Errorf("URL scheme must be http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return core.HostConfig{}, fmt.Errorf("URL must include a hostname")
	}
	if u.User != nil {
		return core.HostConfig{}, fmt.Errorf("URL must not embed credentials; pass --token-env instead")
	}

	q := u.Query()
	name := strings.TrimSpace(hostOverride)
	if name == "" {
		name = strings.TrimSpace(q.Get("host"))
	}
	if name == "" {
		h := u.Hostname()
		if net.ParseIP(h) != nil {
			name = h
		} else {
			name, _, _ = strings.Cut(h, ".")
		}
	}
	name = core.Sanitize(strings.TrimSpace(name))
	if name == "" {
		return core.HostConfig{}, fmt.Errorf("cannot derive host name; pass --host NAME")
	}

	tokenEnv := strings.TrimSpace(tokenEnvOverride)
	if tokenEnv == "" {
		tokenEnv = strings.TrimSpace(q.Get("token_env"))
		// The URL comes from somewhere else, and the variable it names is sent to that URL: it
		// must not be able to pick an unrelated secret such as GITHUB_TOKEN.
		if tokenEnv != "" && !pairingTokenEnv(tokenEnv) {
			return core.HostConfig{}, fmt.Errorf("URL names token_env %q outside %s*; pass --token-env to allow it", core.Sanitize(tokenEnv), tokenEnvPrefix)
		}
	}
	if tokenEnv != "" && !initEnvVarNameRE.MatchString(tokenEnv) {
		return core.HostConfig{}, fmt.Errorf("token_env %q must be an environment variable name (e.g. ABACUS_HOST_TOKEN)", core.Sanitize(tokenEnv))
	}

	baseURL := scheme + "://" + u.Host
	if cleanPath := strings.TrimRight(u.Path, "/"); cleanPath != "" {
		baseURL += cleanPath
	}

	return core.HostConfig{
		Name:           name,
		URL:            baseURL,
		BearerTokenEnv: tokenEnv,
	}, nil
}

func mergeHostsIntoConfig(existing core.DeclarativeConfig, incoming []core.HostConfig) (merged core.DeclarativeConfig, added, updated int) {
	merged = existing
	if merged.Version == 0 {
		merged.Version = core.CurrentDeclarativeConfigVersion
	}
	merged.Hub.Hosts = append([]core.HostConfig(nil), existing.Hub.Hosts...)

	for _, inc := range incoming {
		idx := -1
		for i, cur := range merged.Hub.Hosts {
			if strings.EqualFold(strings.TrimSpace(cur.Name), strings.TrimSpace(inc.Name)) {
				idx = i
				break
			}
		}
		if idx >= 0 {
			merged.Hub.Hosts[idx].URL = inc.URL
			if inc.BearerTokenEnv != "" {
				merged.Hub.Hosts[idx].BearerTokenEnv = inc.BearerTokenEnv
			}
			if len(inc.Labels) > 0 {
				merged.Hub.Hosts[idx].Labels = append([]string(nil), inc.Labels...)
			}
			updated++
		} else {
			if inc.BearerTokenEnv == "" {
				inc.BearerTokenEnv = defaultHostTokenEnv
			}
			merged.Hub.Hosts = append(merged.Hub.Hosts, inc)
			added++
		}
	}
	if len(merged.Hub.Hosts) > 0 && (merged.Hub.Mode == "" || strings.EqualFold(merged.Hub.Mode, "local")) {
		merged.Hub.Mode = "hub"
	}
	if merged.Hub.Listen == "" {
		if strings.EqualFold(merged.Hub.Mode, "hub") {
			merged.Hub.Listen = "0.0.0.0:8443"
		} else {
			merged.Hub.Listen = "127.0.0.1:8443"
		}
	}
	if merged.Hub.TokenEnv == "" {
		merged.Hub.TokenEnv = "ABACUS_HOST_TOKEN"
	}
	return merged, added, updated
}

func buildBootstrapCommands(peers []tailscalePeer) []string {
	var cmds []string
	for _, p := range peers {
		if p.Reachable {
			continue
		}
		target := p.Name
		if !core.ValidHandoffHost(target) {
			continue
		}
		cmds = append(cmds, fmt.Sprintf("ssh %s '%s init --mode client --yes && %s up'", target, brand.Name, brand.Name))
	}
	return cmds
}

func renderDeclarativeConfig(cfg core.DeclarativeConfig) string {
	var b strings.Builder
	b.WriteString("# Declarative configuration (~/.config/" + brand.Name + "/config.toml)\n")
	b.WriteString("# Never store raw secrets here; reference environment variable names.\n\n")
	version := cfg.Version
	if version == 0 {
		version = core.CurrentDeclarativeConfigVersion
	}
	b.WriteString("version = " + strconv.Itoa(version) + "\n\n")
	b.WriteString("[hub]\n")
	if cfg.Hub.Mode != "" {
		b.WriteString("mode = " + strconv.Quote(cfg.Hub.Mode) + "\n")
	}
	if cfg.Hub.Listen != "" {
		b.WriteString("listen = " + strconv.Quote(cfg.Hub.Listen) + "\n")
	}
	if cfg.Hub.TokenEnv != "" {
		b.WriteString("token_env = " + strconv.Quote(cfg.Hub.TokenEnv) + "\n")
	}

	for _, h := range cfg.Hub.Hosts {
		b.WriteString("\n[[hub.hosts]]\n")
		b.WriteString("name = " + strconv.Quote(h.Name) + "\n")
		b.WriteString("url = " + strconv.Quote(h.URL) + "\n")
		if h.BearerTokenEnv != "" {
			b.WriteString("bearer_token_env = " + strconv.Quote(h.BearerTokenEnv) + "\n")
		}
		if len(h.Labels) > 0 {
			b.WriteString("labels = " + quoteTOMLArray(h.Labels) + "\n")
		}
	}

	for _, bd := range cfg.Tasks.Beads {
		b.WriteString("\n[[tasks.beads]]\n")
		if bd.Name != "" {
			b.WriteString("name = " + strconv.Quote(bd.Name) + "\n")
		}
		b.WriteString("path = " + strconv.Quote(bd.Path) + "\n")
	}

	for _, lt := range cfg.Tasks.LocalTasks {
		b.WriteString("\n[[tasks.localtasks]]\n")
		if lt.Name != "" {
			b.WriteString("name = " + strconv.Quote(lt.Name) + "\n")
		}
		b.WriteString("path = " + strconv.Quote(lt.Path) + "\n")
		if lt.Kind != "" {
			b.WriteString("kind = " + strconv.Quote(lt.Kind) + "\n")
		}
	}

	for _, gh := range cfg.Tasks.GitHub {
		b.WriteString("\n[[tasks.github]]\n")
		if gh.Name != "" {
			b.WriteString("name = " + strconv.Quote(gh.Name) + "\n")
		}
		b.WriteString("repo = " + strconv.Quote(gh.Repo) + "\n")
		if gh.ProjectNumber > 0 {
			b.WriteString("project_number = " + strconv.Itoa(gh.ProjectNumber) + "\n")
		}
		if gh.TokenEnv != "" {
			b.WriteString("token_env = " + strconv.Quote(gh.TokenEnv) + "\n")
		}
		if gh.IncludeClosed {
			b.WriteString("include_closed = true\n")
		}
	}

	for _, p := range cfg.Probes {
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = " + strconv.Quote(p.Name) + "\n")
		if p.Preset != "" {
			b.WriteString("preset = " + strconv.Quote(p.Preset) + "\n")
		}
		if p.Contract != "" {
			b.WriteString("contract = " + strconv.Quote(p.Contract) + "\n")
		}
		if p.URL != "" {
			b.WriteString("url = " + strconv.Quote(p.URL) + "\n")
		}
		if len(p.Cmd) > 0 {
			b.WriteString("cmd = " + quoteTOMLArray(p.Cmd) + "\n")
		}
		if p.Map != "" {
			b.WriteString("map = " + strconv.Quote(p.Map) + "\n")
		}
		if p.TTLSeconds > 0 {
			b.WriteString("ttl = " + strconv.Itoa(p.TTLSeconds) + "\n")
		}
		if p.BearerTokenEnv != "" {
			b.WriteString("bearer_token_env = " + strconv.Quote(p.BearerTokenEnv) + "\n")
		}
	}

	return b.String()
}

func quoteTOMLArray(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = strconv.Quote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func renderDeclarativeConfigTOML(detected []companionTool, cwd string) string {
	return renderDeclarativeConfigTOMLWith(detected, cwd, "local", "127.0.0.1:8443", nil)
}

func renderDeclarativeConfigTOMLWith(detected []companionTool, cwd, mode, listen string, peers []tailscalePeer) string {
	has := make(map[string]bool, len(detected))
	for _, t := range detected {
		has[t.Name] = true
	}

	var b strings.Builder
	b.WriteString("# Declarative configuration (~/.config/" + brand.Name + "/config.toml)\n")
	b.WriteString("# Never store raw secrets here; reference environment variable names.\n\n")
	b.WriteString("version = 1\n\n")
	b.WriteString("[hub]\n")
	b.WriteString("mode = " + strconv.Quote(mode) + "\n")
	b.WriteString("listen = " + strconv.Quote(listen) + "\n")
	b.WriteString("token_env = \"ABACUS_HOST_TOKEN\"\n")

	for _, p := range peers {
		b.WriteString("\n[[hub.hosts]]\n")
		b.WriteString("name = " + strconv.Quote(p.Name) + "\n")
		b.WriteString("url = " + strconv.Quote(p.URL) + "\n")
		b.WriteString("bearer_token_env = \"ABACUS_HOST_TOKEN\"\n")
	}

	if cwd != "" {
		if _, err := os.Stat(filepath.Join(cwd, ".beads")); err == nil {
			b.WriteString("\n[[tasks.beads]]\n")
			b.WriteString("name = " + strconv.Quote(filepath.Base(cwd)) + "\n")
			b.WriteString("path = " + strconv.Quote(cwd) + "\n")
		}
		if _, err := os.Stat(filepath.Join(cwd, ".tickets")); err == nil {
			b.WriteString("\n[[tasks.localtasks]]\n")
			b.WriteString("name = " + strconv.Quote(filepath.Base(cwd)) + "\n")
			b.WriteString("path = " + strconv.Quote(cwd) + "\n")
			b.WriteString("kind = \"tickets\"\n")
		} else if _, err := os.Stat(filepath.Join(cwd, "tasks.json")); err == nil {
			b.WriteString("\n[[tasks.localtasks]]\n")
			b.WriteString("name = " + strconv.Quote(filepath.Base(cwd)) + "\n")
			b.WriteString("path = " + strconv.Quote(filepath.Join(cwd, "tasks.json")) + "\n")
			b.WriteString("kind = \"json\"\n")
		} else if _, err := os.Stat(filepath.Join(cwd, "tasks.jsonl")); err == nil {
			b.WriteString("\n[[tasks.localtasks]]\n")
			b.WriteString("name = " + strconv.Quote(filepath.Base(cwd)) + "\n")
			b.WriteString("path = " + strconv.Quote(filepath.Join(cwd, "tasks.jsonl")) + "\n")
			b.WriteString("kind = \"jsonl\"\n")
		} else {
			for _, md := range []string{"TASKS.md", "TODO.md"} {
				mdPath := filepath.Join(cwd, md)
				if _, err := os.Stat(mdPath); err == nil {
					b.WriteString("\n[[tasks.localtasks]]\n")
					b.WriteString("name = " + strconv.Quote(filepath.Base(cwd)) + "\n")
					b.WriteString("path = " + strconv.Quote(mdPath) + "\n")
					b.WriteString("kind = \"markdown\"\n")
					break
				}
			}
		}
	}

	if has["ccswap"] {
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = \"ccswap-quota\"\n")
		b.WriteString("preset = \"ccswap\"\n")
		b.WriteString("contract = \"abacus.quota.v1\"\n")
		b.WriteString("cmd = [\"ccswap\", \"list\", \"--json\"]\n")
		b.WriteString("ttl = 60\n")
	} else if has["cswap"] {
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = \"cswap-quota\"\n")
		b.WriteString("preset = \"cswap\"\n")
		b.WriteString("contract = \"abacus.quota.v1\"\n")
		b.WriteString("cmd = [\"cswap\", \"status\", \"--json\"]\n")
		b.WriteString("ttl = 60\n")
	} else if has["codexbar"] {
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = \"codexbar-quota\"\n")
		b.WriteString("preset = \"codexbar\"\n")
		b.WriteString("contract = \"abacus.quota.v1\"\n")
		b.WriteString("cmd = [\"codexbar\", \"--json\"]\n")
		b.WriteString("ttl = 60\n")
	}

	if has["ccusage"] {
		b.WriteString("\n[[probes]]\n")
		b.WriteString("name = \"ccusage-spend\"\n")
		b.WriteString("preset = \"ccusage\"\n")
		b.WriteString("contract = \"abacus.spend.v1\"\n")
		b.WriteString("cmd = [\"ccusage\", \"daily\", \"--json\"]\n")
		b.WriteString("ttl = 300\n")
	}

	return b.String()
}

func confirmWrite(d Deps, targetPath string, detected, missing []companionTool) bool {
	if d.In == nil {
		return false
	}
	printCompanionSummary(d, detected, missing)
	fmt.Fprintf(d.Out, "\nWrite config.toml to %s? [y/N]: ", core.Sanitize(targetPath))
	sc := bufio.NewScanner(d.In)
	if !sc.Scan() {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(sc.Text()))
	return ans == "y" || ans == "yes"
}

func printCompanionSummary(d Deps, detected, missing []companionTool) {
	fmt.Fprintf(d.Out, "Detected tools (%d):", len(detected))
	for _, t := range detected {
		fmt.Fprintf(d.Out, " %s", t.Name)
	}
	fmt.Fprintln(d.Out)
	if len(missing) > 0 {
		fmt.Fprintf(d.Out, "Optional companions not found (%d):\n", len(missing))
		for _, t := range missing {
			fmt.Fprintf(d.Out, "  - %-10s (%s) -> %s\n", t.Name, t.Role, t.InstallHint)
		}
	}
}

func initReport(path string, detected, missing []companionTool, peers []tailscalePeer, written bool, tomlText string, meta initReportMeta) any {
	return struct {
		ConfigPath        string             `json:"config_path"`
		Written           bool               `json:"written"`
		Merged            bool               `json:"merged,omitempty"`
		AddedHosts        int                `json:"added_hosts,omitempty"`
		UpdatedHosts      int                `json:"updated_hosts,omitempty"`
		SkippedMobile     int                `json:"skipped_mobile,omitempty"`
		JoinedHost        *joinedHostSummary `json:"joined_host,omitempty"`
		BootstrapCommands []string           `json:"bootstrap_commands,omitempty"`
		Detected          []companionTool    `json:"detected"`
		Missing           []companionTool    `json:"missing"`
		TailscalePeers    []tailscalePeer    `json:"tailscale_peers,omitempty"`
		ConfigTOML        string             `json:"config_toml"`
	}{
		ConfigPath:        path,
		Written:           written,
		Merged:            meta.Merged,
		AddedHosts:        meta.AddedHosts,
		UpdatedHosts:      meta.UpdatedHosts,
		SkippedMobile:     meta.SkippedMobile,
		JoinedHost:        meta.JoinedHost,
		BootstrapCommands: meta.BootstrapCommands,
		Detected:          detected,
		Missing:           missing,
		TailscalePeers:    peers,
		ConfigTOML:        tomlText,
	}
}

func writeConfigAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
