package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

const probeUsage = "usage: probe <test|render|presets|list> ...\n\n" +
	"Subcommands:\n" +
	"  test <name> [--config PATH] [--json]   Run a configured probe, probes.d drop-in, or preset and validate against abacus.*.v1\n" +
	"  test --all [--config PATH] [--json]    Run every configured [[probes]] entry and probes.d drop-in and validate\n" +
	"  render <name|file|url|-> [--width N] [--ascii] [--bearer-env VAR] [--config PATH]\n" +
	"                                         Validate and render abacus.card.v1 JSON in the terminal\n" +
	"  presets [--json]                       List built-in 1-line probe presets\n" +
	"  list [--config PATH] [--json]          List configured [[probes]] and probes.d drop-ins\n"

func runProbe(rest []string, d Deps) int {
	if len(rest) == 0 {
		fmt.Fprint(d.Err, probeUsage)
		return core.ExitUsage
	}
	sub, subRest := rest[0], rest[1:]
	switch sub {
	case "test":
		return runProbeTest(subRest, d)
	case "render":
		return runProbeRender(subRest, d)
	case "presets":
		return runProbePresets(subRest, d)
	case "list":
		return runProbeList(subRest, d)
	default:
		fmt.Fprint(d.Err, probeUsage)
		return core.ExitUsage
	}
}

func runProbePresets(rest []string, d Deps) int {
	fs := newFlagSet("probe presets")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	if fs.Parse(rest) != nil || fs.NArg() != 0 {
		fmt.Fprint(d.Err, "usage: probe presets [--json]\n")
		return core.ExitUsage
	}
	presets := probes.Presets()
	if *asJSON {
		jsonOut(d.Out, struct {
			Presets []probes.Preset `json:"presets"`
		}{Presets: presets})
		return core.ExitOK
	}
	for _, p := range presets {
		fmt.Fprintf(d.Out, "%-10s %-18s ttl=%ds  %s\n", p.Name, p.Contract, p.DefaultTTLSeconds, p.Description)
	}
	return core.ExitOK
}

type probeDropinSummary struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	TTLSeconds int    `json:"ttl_seconds"`
}

func resolveProbePaths(cfgFlag string) (cfgPath, dropinDir string, err error) {
	if trimmed := strings.TrimSpace(cfgFlag); trimmed != "" {
		return trimmed, filepath.Join(filepath.Dir(trimmed), "probes.d"), nil
	}
	cfgPath, err = core.DefaultDeclarativeConfigPath()
	if err != nil {
		return "", "", err
	}
	dropinDir, _ = probes.DefaultDropinsDir()
	if strings.TrimSpace(dropinDir) == "" {
		dropinDir = filepath.Join(filepath.Dir(cfgPath), "probes.d")
	}
	return cfgPath, dropinDir, nil
}

func loadProbesAndDropins(cfgPath, dropinDir string) (core.DeclarativeConfig, []probes.Dropin, error) {
	dropins, derr := probes.DiscoverDropins(dropinDir)
	if derr != nil {
		return core.DeclarativeConfig{}, nil, fmt.Errorf("discover drop-ins in %s: %w", core.Sanitize(dropinDir), derr)
	}
	cfg, err := core.LoadDeclarativeConfig(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && len(dropins) > 0 {
			return core.DeclarativeConfig{}, dropins, nil
		}
		return core.DeclarativeConfig{}, nil, fmt.Errorf("load %s: %w", core.Sanitize(cfgPath), err)
	}
	return cfg, dropins, nil
}

func runProbeList(rest []string, d Deps) int {
	fs := newFlagSet("probe list")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	cfgPath := fs.String("config", "", "path to declarative config.toml")
	var o Options
	o.bind(fs, false, true)
	if fs.Parse(rest) != nil || fs.NArg() != 0 {
		fmt.Fprint(d.Err, "usage: probe list [--config PATH] [--json] [--demo]\n")
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	var cfg core.DeclarativeConfig
	var dropins []probes.Dropin
	var resolvedPath string
	if o.Demo {
		// Demo data has no config.toml: the list is one probe per built-in preset, and no file is opened.
		if strings.TrimSpace(*cfgPath) != "" {
			fmt.Fprintln(d.Err, "--config cannot be combined with demo mode: demo data ignores config.toml")
			return core.ExitUsage
		}
		resolvedPath = core.DemoDeclarativeConfigPath
		for _, name := range probes.PresetNames() {
			cfg.Probes = append(cfg.Probes, core.ProbeConfig{Name: name, Preset: name})
		}
	} else {
		var dropinDir string
		var err error
		resolvedPath, dropinDir, err = resolveProbePaths(*cfgPath)
		if err != nil {
			fmt.Fprintf(d.Err, "probe list: %v\n", err)
			return core.ExitFail
		}
		cfg, dropins, err = loadProbesAndDropins(resolvedPath, dropinDir)
		if err != nil {
			fmt.Fprintf(d.Err, "probe list: %v\n", err)
			return core.ExitFail
		}
	}
	resolved := make([]core.ProbeConfig, 0, len(cfg.Probes))
	for _, p := range cfg.Probes {
		rp, rerr := probes.ResolveProbePreset(p)
		if rerr != nil {
			fmt.Fprintf(d.Err, "probe list: %v\n", rerr)
			return core.ExitFail
		}
		resolved = append(resolved, rp)
	}
	var dropinSummaries []probeDropinSummary
	if len(dropins) > 0 {
		dropinSummaries = make([]probeDropinSummary, 0, len(dropins))
		for _, dr := range dropins {
			dropinSummaries = append(dropinSummaries, probeDropinSummary{
				Name:       dr.Name,
				Path:       dr.Path,
				TTLSeconds: int(dr.TTL.Seconds()),
			})
		}
	}
	if *asJSON {
		jsonOut(d.Out, struct {
			Config  string               `json:"config"`
			Probes  []core.ProbeConfig   `json:"probes"`
			Dropins []probeDropinSummary `json:"dropins,omitempty"`
		}{Config: resolvedPath, Probes: resolved, Dropins: dropinSummaries})
		return core.ExitOK
	}
	if len(resolved) == 0 && len(dropins) == 0 {
		fmt.Fprintf(d.Out, "no [[probes]] configured in %s (built-in presets: %s)\n", core.Sanitize(resolvedPath), strings.Join(probes.PresetNames(), ", "))
		return core.ExitOK
	}
	for _, p := range resolved {
		src := p.URL
		if src == "" && len(p.Cmd) > 0 {
			src = strings.Join(p.Cmd, " ")
		}
		fmt.Fprintf(d.Out, "%-14s %-18s ttl=%ds  %s\n", core.Sanitize(p.Name), core.Sanitize(p.Contract), p.TTLSeconds, core.Sanitize(src))
	}
	for _, dr := range dropins {
		fmt.Fprintf(d.Out, "%-14s %-18s ttl=%ds  %s\n", core.Sanitize(dr.Name), "drop-in", int(dr.TTL.Seconds()), core.Sanitize(dr.Path))
	}
	return core.ExitOK
}

func runProbeTest(subRest []string, d Deps) int {

	fs := newFlagSet("probe test")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	all := fs.Bool("all", false, "test all configured [[probes]] and probes.d drop-ins")
	cfgPath := fs.String("config", "", "path to declarative config.toml")
	// Support both `probe test <name> --config ...` and `probe test --config ... <name>`.
	flagArgs, posArgs := splitProbeFlags(subRest)
	if fs.Parse(flagArgs) != nil {
		return core.ExitUsage
	}
	posArgs = append(posArgs, fs.Args()...)
	if (*all && len(posArgs) != 0) || (!*all && len(posArgs) != 1) {
		fmt.Fprint(d.Err, probeUsage)
		return core.ExitUsage
	}

	resolvedPath, dropinDir, err := resolveProbePaths(*cfgPath)
	if err != nil {
		fmt.Fprintf(d.Err, "probe test: %v\n", err)
		return core.ExitFail
	}

	if *all {
		return runProbeTestAll(d, resolvedPath, dropinDir, *asJSON)
	}

	probeName := posArgs[0]
	target, err := resolveProbeTarget(resolvedPath, dropinDir, probeName)
	if err != nil {
		return writeProbeTestResult(d, probeName, *asJSON, nil, err)
	}

	ctx := probes.WithoutEnv(context.Background(), probeTokenEnvAt(resolvedPath)...)
	decoded, err := executeProbeTarget(ctx, target, d.getenv)
	return writeProbeTestResult(d, probeName, *asJSON, decoded, err)
}

func runProbeTestAll(d Deps, cfgPath, dropinDir string, asJSON bool) int {
	cfg, dropins, err := loadProbesAndDropins(cfgPath, dropinDir)
	if err != nil {
		fmt.Fprintf(d.Err, "probe test: %v\n", err)
		return core.ExitFail
	}
	ctx := probes.WithoutEnv(context.Background(), probeTokenEnv(cfg)...)
	total := len(cfg.Probes) + len(dropins)
	results := make([]probeTestResult, total)
	if total > 0 {
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for i, p := range cfg.Probes {
			wg.Add(1)
			go func(idx int, pc core.ProbeConfig) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				decoded, perr := executeProbeTarget(ctx, probeTarget{config: &pc}, d.getenv)
				results[idx] = buildProbeTestResult(pc.Name, decoded, perr)
			}(i, p)
		}
		for i, dr := range dropins {
			wg.Add(1)
			go func(idx int, dropin probes.Dropin) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				decoded, perr := executeProbeTarget(ctx, probeTarget{dropin: &dropin}, d.getenv)
				results[idx] = buildProbeTestResult(dropin.Name, decoded, perr)
			}(len(cfg.Probes)+i, dr)
		}
		wg.Wait()
	}
	allOK := true
	for _, r := range results {
		if !r.Valid {
			allOK = false
			break
		}
	}
	if asJSON {
		jsonOut(d.Out, struct {
			Config  string            `json:"config"`
			OK      bool              `json:"ok"`
			Results []probeTestResult `json:"results"`
		}{
			Config:  cfgPath,
			OK:      allOK,
			Results: results,
		})
		if !allOK {
			return core.ExitFail
		}
		return core.ExitOK
	}
	if len(results) == 0 {
		fmt.Fprintf(d.Out, "no [[probes]] configured in %s\n", core.Sanitize(cfgPath))
		return core.ExitOK
	}
	for _, r := range results {
		if r.Valid {
			fmt.Fprintf(d.Out, "PASS  %-14s %-18s entries=%d\n", core.Sanitize(r.Name), core.Sanitize(r.Schema), r.Entries)
		} else {
			fmt.Fprintf(d.Out, "FAIL  %-14s %s\n", core.Sanitize(r.Name), core.Sanitize(r.Error))
		}
	}
	if !allOK {
		return core.ExitFail
	}
	return core.ExitOK
}

type probeTarget struct {
	config *core.ProbeConfig
	dropin *probes.Dropin
}

func resolveProbeTarget(cfgPath, dropinDir, probeName string) (probeTarget, error) {
	cfg, cfgErr := core.LoadDeclarativeConfig(cfgPath)
	if cfgErr == nil {
		for i := range cfg.Probes {
			if cfg.Probes[i].Name == probeName {
				pc := cfg.Probes[i]
				return probeTarget{config: &pc}, nil
			}
		}
	}
	if dropins, derr := probes.DiscoverDropins(dropinDir); derr == nil {
		for i := range dropins {
			if dropins[i].Name == probeName {
				dr := dropins[i]
				return probeTarget{dropin: &dr}, nil
			}
		}
	}
	if _, ok := probes.LookupPreset(probeName); ok {
		return probeTarget{config: &core.ProbeConfig{Name: probeName, Preset: probeName}}, nil
	}
	if cfgErr != nil {
		return probeTarget{}, fmt.Errorf("load %s: %w", core.Sanitize(cfgPath), cfgErr)
	}
	return probeTarget{}, fmt.Errorf("probe %q not found in %s or %s", core.Sanitize(probeName), core.Sanitize(cfgPath), core.Sanitize(dropinDir))
}

func executeProbeTarget(ctx context.Context, target probeTarget, getenv func(string) string) (any, error) {
	if target.dropin != nil {
		return probes.RunDropin(ctx, *target.dropin)
	}
	resolved, err := probes.ResolveProbePreset(*target.config)
	if err != nil {
		return nil, err
	}
	return executeAndValidateProbe(ctx, resolved, getenv)
}

func executeAndValidateProbe(ctx context.Context, p core.ProbeConfig, getenv func(string) string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var raw []byte
	var err error
	switch {
	case strings.TrimSpace(p.URL) != "":
		var token string
		if p.BearerTokenEnv != "" && getenv != nil {
			token = getenv(p.BearerTokenEnv)
		}
		if p.Map == "" {
			fetcher, ferr := probes.NewHTTPFetcher(probes.HTTPConfig{
				URL:         p.URL,
				BearerToken: token,
				Timeout:     10 * time.Second,
			})
			if ferr != nil {
				return nil, ferr
			}
			res, ferr := fetcher.Fetch(ctx)
			if ferr != nil {
				return nil, ferr
			}
			return res.Payload, nil
		}
		raw, err = fetchRawProbeHTTP(ctx, p.URL, token)
	case len(p.Cmd) > 0:
		raw, err = runProbeCommand(ctx, p.Cmd)
	default:
		return nil, fmt.Errorf("probe %q has neither url nor cmd", p.Name)
	}
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(p.Map) != "" {
		raw, err = probes.ApplyProbeMap(ctx, raw, p.Map)
		if err != nil {
			return nil, err
		}
	}

	return probes.DecodeEnvelope(raw)
}

func fetchRawProbeHTTP(ctx context.Context, url, bearer string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("probe HTTP %d (%s)", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, probes.MaxPayloadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > probes.MaxPayloadBytes {
		return nil, probes.ErrPayloadTooLarge
	}
	return body, nil
}

// probeTokenEnv lists the variables config.toml names as bearer tokens for abacus's own HTTP layers
// (the hub's, each host's, each probe's) with the default host token and any extra names. Probe
// commands and drop-ins run without them (probes.WithoutEnv). The tokens of other tools, such as
// the one [[tasks.github]] names, stay: probes call those tools.
func probeTokenEnv(cfg core.DeclarativeConfig, extra ...string) []string {
	names := append([]string{defaultHostTokenEnv, cfg.Hub.TokenEnv}, extra...)
	for _, h := range cfg.Hub.Hosts {
		names = append(names, h.BearerTokenEnv)
	}
	for _, p := range cfg.Probes {
		names = append(names, p.BearerTokenEnv)
	}
	return names
}

// probeTokenEnvAt is probeTokenEnv for the config file at path; a file that does not load names
// only the default.
func probeTokenEnvAt(path string) []string {
	cfg, _ := core.LoadDeclarativeConfig(path)
	return probeTokenEnv(cfg)
}

func runProbeCommand(ctx context.Context, argv []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = probes.CommandEnv(ctx, os.Environ())
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, max: probes.MaxPayloadBytes + 1}
	cmd.Stderr = &limitedWriter{buf: &stderr, max: 4096}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(core.Sanitize(stderr.String()))
		if msg != "" {
			return nil, fmt.Errorf("command failed (%v): %s", err, msg)
		}
		return nil, fmt.Errorf("command failed: %w", err)
	}
	if stdout.Len() > probes.MaxPayloadBytes {
		return nil, probes.ErrPayloadTooLarge
	}
	return stdout.Bytes(), nil
}

type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	rem := w.max - w.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = w.buf.Write(p[:rem])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	return len(p), nil
}

type probeTestResult struct {
	Name    string `json:"name"`
	Valid   bool   `json:"valid"`
	Schema  string `json:"schema,omitempty"`
	Entries int    `json:"entries,omitempty"`
	Error   string `json:"error,omitempty"`
	Payload any    `json:"payload,omitempty"`
}

func buildProbeTestResult(name string, decoded any, err error) probeTestResult {
	var schema string
	var entries int
	switch v := decoded.(type) {
	case probes.QuotaPayload:
		schema = v.Schema
		entries = len(v.Entries)
	case probes.SpendPayload:
		schema = v.Schema
		entries = len(v.Entries)
	case probes.TasksPayload:
		schema = v.Schema
		entries = len(v.Entries)
	case probes.CardPayload:
		schema = v.Schema
		entries = len(v.Blocks)
	case []probes.CardPayload:
		schema = probes.SchemaCardV1
		entries = len(v)
	}
	out := probeTestResult{
		Name:    name,
		Valid:   err == nil,
		Schema:  schema,
		Entries: entries,
		Payload: decoded,
	}
	if err != nil {
		out.Error = err.Error()
	}
	return out
}

func runProbeRender(subRest []string, d Deps) int {
	fs := newFlagSet("probe render")
	fs.SetOutput(d.Err)
	width := fs.Int("width", 80, "terminal render width (20..240)")
	ascii := fs.Bool("ascii", false, "render using ASCII borders and glyphs")
	cfgPath := fs.String("config", "", "path to declarative config.toml")
	bearerEnv := fs.String("bearer-env", "", "env var holding optional bearer token for HTTP URLs")

	flagArgs, posArgs := splitProbeFlags(subRest, "width", "bearer-env")
	if fs.Parse(flagArgs) != nil {
		return core.ExitUsage
	}
	posArgs = append(posArgs, fs.Args()...)
	if len(posArgs) != 1 {
		fmt.Fprint(d.Err, "usage: probe render <name|file|url|-> [--width N] [--ascii] [--bearer-env VAR] [--config PATH]\n")
		return core.ExitUsage
	}
	if *width < 20 || *width > 240 {
		fmt.Fprintf(d.Err, "probe render: --width must be between 20 and 240 (got %d)\n", *width)
		return core.ExitUsage
	}

	target := posArgs[0]
	cards, err := loadCardsForRender(target, strings.TrimSpace(*cfgPath), strings.TrimSpace(*bearerEnv), d)
	if err != nil {
		fmt.Fprintf(d.Err, "probe render: %v\n", err)
		return core.ExitFail
	}
	if len(cards) == 0 {
		fmt.Fprintln(d.Out, "No probe cards reported.")
		return core.ExitOK
	}

	if d.RenderCards == nil {
		fmt.Fprintln(d.Err, "probe render: no card renderer in this build")
		return core.ExitFail
	}
	if rendered := d.RenderCards(d.Out, cards, *width, *ascii); rendered != "" {
		fmt.Fprintln(d.Out, rendered)
	}
	return core.ExitOK
}

func loadCardsForRender(target, cfgPath, bearerEnv string, d Deps) ([]*probes.CardPayload, error) {
	ctx, cancel := d.withTimeout(10 * time.Second)
	defer cancel()

	switch {
	case target == "-":
		if d.In == nil {
			return nil, fmt.Errorf("stdin is empty")
		}
		raw, err := io.ReadAll(io.LimitReader(d.In, probes.MaxPayloadBytes+1))
		if err != nil {
			return nil, err
		}
		if len(raw) > probes.MaxPayloadBytes {
			return nil, probes.ErrPayloadTooLarge
		}
		return decodeCardPayloads(raw)

	case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://"):
		var token string
		if bearerEnv != "" {
			token = d.getenv(bearerEnv)
		}
		raw, err := fetchRawProbeHTTP(ctx, target, token)
		if err != nil {
			return nil, err
		}
		return decodeCardPayloads(raw)
	}

	if fi, err := os.Stat(target); err == nil && !fi.IsDir() {
		if fi.Size() > probes.MaxPayloadBytes {
			return nil, probes.ErrPayloadTooLarge
		}
		raw, err := os.ReadFile(target)
		if err != nil {
			return nil, err
		}
		return decodeCardPayloads(raw)
	}

	resolvedPath, dropinDir, err := resolveProbePaths(cfgPath)
	if err != nil {
		return nil, err
	}
	pt, err := resolveProbeTarget(resolvedPath, dropinDir, target)
	if err != nil {
		return nil, err
	}
	decoded, err := executeProbeTarget(probes.WithoutEnv(ctx, probeTokenEnvAt(resolvedPath)...), pt, d.getenv)
	if err != nil {
		return nil, err
	}
	switch v := decoded.(type) {
	case probes.CardPayload:
		cp := v
		return []*probes.CardPayload{&cp}, nil
	case []probes.CardPayload:
		out := make([]*probes.CardPayload, len(v))
		for i := range v {
			cp := v[i]
			out[i] = &cp
		}
		return out, nil
	default:
		if schema := buildProbeTestResult(target, decoded, nil).Schema; schema != "" {
			return nil, fmt.Errorf("probe %q returned %q, not %q", core.Sanitize(target), core.Sanitize(schema), probes.SchemaCardV1)
		}
		return nil, fmt.Errorf("probe %q did not return an %s payload", core.Sanitize(target), probes.SchemaCardV1)
	}
}

func decodeCardPayloads(raw []byte) ([]*probes.CardPayload, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty card payload")
	}
	if trimmed[0] == '[' {
		deck, err := probes.DecodeCards(trimmed)
		if err != nil {
			return nil, err
		}
		out := make([]*probes.CardPayload, len(deck))
		for i := range deck {
			cp := deck[i]
			out[i] = &cp
		}
		return out, nil
	}
	card, err := probes.DecodeCard(trimmed)
	if err != nil {
		return nil, err
	}
	return []*probes.CardPayload{&card}, nil
}

func writeProbeTestResult(d Deps, name string, asJSON bool, decoded any, err error) int {
	out := buildProbeTestResult(name, decoded, err)
	if asJSON {
		jsonOut(d.Out, out)
		if err != nil {
			return core.ExitFail
		}
		return core.ExitOK
	}

	if err != nil {
		fmt.Fprintf(d.Err, "FAIL %s: %v\n", core.Sanitize(name), err)
		return core.ExitFail
	}
	fmt.Fprintf(d.Out, "PASS %s (%s, %d entries)\n", core.Sanitize(name), out.Schema, out.Entries)
	return core.ExitOK
}

// splitProbeFlags lets flags follow the positional argument; --config and valueFlags take the next argument.
func splitProbeFlags(args []string, valueFlags ...string) (flags, pos []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a != "-" && strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			name := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
			if (name == "config" || slices.Contains(valueFlags, name)) && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	return flags, pos
}
