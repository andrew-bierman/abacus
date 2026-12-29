package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

const initUsage = "usage: init [--out PATH] [--mode local|hub|client] [--listen ADDR] [--tailscale] [--yes] [--dry-run] [--force] [--json]\n\n" +
	"Detects installed companion tools, local project tasks, and optional Tailscale peers, then writes a version = 1 config.toml.\n"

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
	Name    string `json:"name"`
	DNSName string `json:"dns_name"`
	URL     string `json:"url"`
	OS      string `json:"os,omitempty"`
}

type initOptions struct {
	LookPath        func(string) (string, error)
	Cwd             func() (string, error)
	TailscaleStatus func(context.Context) ([]byte, error)
}

func runInit(rest []string, d Deps) int {
	return runInitWith(rest, d, initOptions{})
}

func runInitWith(rest []string, d Deps, opts initOptions) int {
	fs := newFlagSet("init")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	outPath := fs.String("out", "", "path to write config.toml (default: ~/.config/"+brand.Name+"/config.toml)")
	modeFlag := fs.String("mode", "", "hub mode: local, hub, or client (default: local, or hub with --tailscale)")
	listenFlag := fs.String("listen", "", "hub listen address (default: 127.0.0.1:8443, or 0.0.0.0:8443 in hub mode)")
	withTailscale := fs.Bool("tailscale", false, "discover online Tailscale peers and populate [[hub.hosts]]")
	yes := fs.Bool("yes", false, "write config.toml without prompting")
	dryRun := fs.Bool("dry-run", false, "print detected tools and generated config.toml without writing")
	force := fs.Bool("force", false, "overwrite an existing config.toml")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprint(d.Err, initUsage)
		return core.ExitUsage
	}

	mode := strings.ToLower(strings.TrimSpace(*modeFlag))
	if mode == "" {
		if *withTailscale {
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

	targetPath := strings.TrimSpace(*outPath)
	if targetPath == "" {
		var err error
		targetPath, err = core.DefaultDeclarativeConfigPath()
		if err != nil {
			fmt.Fprintf(d.Err, "init: %v\n", err)
			return core.ExitFail
		}
	}

	detected, missing := detectCompanions(lookPath)
	cwd, _ := cwdFn()
	var peers []tailscalePeer
	if *withTailscale {
		peers = discoverTailscalePeers(opts, detected)
	}
	tomlText := renderDeclarativeConfigTOMLWith(detected, cwd, mode, listen, peers)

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
		if _, statErr := os.Stat(targetPath); statErr == nil && !*force {
			if *asJSON {
				jsonOut(d.Out, initReport(targetPath, detected, missing, peers, false, tomlText))
				return core.ExitOK
			}
			fmt.Fprintf(d.Out, "init: %s already exists (pass --force to overwrite)\n", core.Sanitize(targetPath))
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
		jsonOut(d.Out, initReport(targetPath, detected, missing, peers, written, tomlText))
		return core.ExitOK
	}

	printCompanionSummary(d, detected, missing)
	if len(peers) > 0 {
		fmt.Fprintf(d.Out, "Tailscale peers (%d):", len(peers))
		for _, p := range peers {
			fmt.Fprintf(d.Out, " %s", p.Name)
		}
		fmt.Fprintln(d.Out)
	}
	if *dryRun {
		fmt.Fprintf(d.Out, "\n# Dry run (%s)\n%s", core.Sanitize(targetPath), tomlText)
	} else if written {
		fmt.Fprintf(d.Out, "\nWrote %s\nNext: run `%s up` or `%s config validate %s`\n",
			core.Sanitize(targetPath), brand.Name, brand.Name, core.Sanitize(targetPath))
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
			return nil
		}
		statusFn = func(ctx context.Context) ([]byte, error) {
			return exec.CommandContext(ctx, "tailscale", "status", "--json").Output()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := statusFn(ctx)
	if err != nil || len(raw) == 0 {
		return nil
	}
	return parseTailscalePeersJSON(raw)
}

func parseTailscalePeersJSON(raw []byte) []tailscalePeer {
	var payload struct {
		Self struct {
			DNSName string `json:"DNSName"`
		} `json:"Self"`
		Peer map[string]struct {
			HostName string `json:"HostName"`
			DNSName  string `json:"DNSName"`
			Online   bool   `json:"Online"`
			OS       string `json:"OS"`
		} `json:"Peer"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	selfDNS := strings.TrimSuffix(strings.TrimSpace(payload.Self.DNSName), ".")
	var peers []tailscalePeer
	seen := make(map[string]bool)
	for _, p := range payload.Peer {
		if !p.Online {
			continue
		}
		dns := strings.TrimSuffix(core.Sanitize(strings.TrimSpace(p.DNSName)), ".")
		if dns == "" || strings.EqualFold(dns, selfDNS) {
			continue
		}
		name := core.Sanitize(strings.TrimSpace(p.HostName))
		if name == "" {
			name, _, _ = strings.Cut(dns, ".")
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		peers = append(peers, tailscalePeer{
			Name:    name,
			DNSName: dns,
			URL:     "https://" + dns + ":8443",
			OS:      core.Sanitize(strings.TrimSpace(p.OS)),
		})
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].Name < peers[j].Name })
	return peers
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

	if has["cswap"] {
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

func initReport(path string, detected, missing []companionTool, peers []tailscalePeer, written bool, tomlText string) any {
	return struct {
		ConfigPath     string          `json:"config_path"`
		Written        bool            `json:"written"`
		Detected       []companionTool `json:"detected"`
		Missing        []companionTool `json:"missing"`
		TailscalePeers []tailscalePeer `json:"tailscale_peers,omitempty"`
		ConfigTOML     string          `json:"config_toml"`
	}{
		ConfigPath:     path,
		Written:        written,
		Detected:       detected,
		Missing:        missing,
		TailscalePeers: peers,
		ConfigTOML:     tomlText,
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
