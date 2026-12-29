package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

const probeUsage = "usage: probe <test|presets|list> ...\n\n" +
	"Subcommands:\n" +
	"  test <name> [--config PATH] [--json]   Run a configured probe or built-in preset and validate against abacus.*.v1\n" +
	"  test --all [--config PATH] [--json]    Run every configured [[probes]] entry and validate against abacus.*.v1\n" +
	"  presets [--json]                       List built-in 1-line probe presets\n" +
	"  list [--config PATH] [--json]          List configured [[probes]] with resolved preset defaults\n"

func runProbe(rest []string, d Deps) int {
	if len(rest) == 0 {
		fmt.Fprint(d.Err, probeUsage)
		return core.ExitUsage
	}
	sub, subRest := rest[0], rest[1:]
	switch sub {
	case "test":
		return runProbeTest(subRest, d)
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

func runProbeList(rest []string, d Deps) int {
	fs := newFlagSet("probe list")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	cfgPath := fs.String("config", "", "path to declarative config.toml")
	if fs.Parse(rest) != nil || fs.NArg() != 0 {
		fmt.Fprint(d.Err, "usage: probe list [--config PATH] [--json]\n")
		return core.ExitUsage
	}
	resolvedPath := strings.TrimSpace(*cfgPath)
	if resolvedPath == "" {
		var err error
		resolvedPath, err = core.DefaultDeclarativeConfigPath()
		if err != nil {
			fmt.Fprintf(d.Err, "probe list: %v\n", err)
			return core.ExitFail
		}
	}
	cfg, err := core.LoadDeclarativeConfig(resolvedPath)
	if err != nil {
		fmt.Fprintf(d.Err, "probe list: load %s: %v\n", core.Sanitize(resolvedPath), err)
		return core.ExitFail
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
	if *asJSON {
		jsonOut(d.Out, struct {
			Config string             `json:"config"`
			Probes []core.ProbeConfig `json:"probes"`
		}{Config: resolvedPath, Probes: resolved})
		return core.ExitOK
	}
	if len(resolved) == 0 {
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
	return core.ExitOK
}

func runProbeTest(subRest []string, d Deps) int {

	fs := newFlagSet("probe test")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	all := fs.Bool("all", false, "test all configured [[probes]]")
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

	resolvedPath := strings.TrimSpace(*cfgPath)
	if resolvedPath == "" {
		var err error
		resolvedPath, err = core.DefaultDeclarativeConfigPath()
		if err != nil {
			fmt.Fprintf(d.Err, "probe test: %v\n", err)
			return core.ExitFail
		}
	}

	if *all {
		return runProbeTestAll(d, resolvedPath, *asJSON)
	}

	probeName := posArgs[0]
	target, err := resolveProbeTarget(resolvedPath, probeName)
	if err != nil {
		return writeProbeTestResult(d, probeName, *asJSON, nil, err)
	}

	resolved, err := probes.ResolveProbePreset(*target)
	if err != nil {
		return writeProbeTestResult(d, probeName, *asJSON, nil, err)
	}

	decoded, err := executeAndValidateProbe(context.Background(), resolved, d.getenv)
	return writeProbeTestResult(d, probeName, *asJSON, decoded, err)
}

func runProbeTestAll(d Deps, cfgPath string, asJSON bool) int {
	cfg, err := core.LoadDeclarativeConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(d.Err, "probe test: load %s: %v\n", core.Sanitize(cfgPath), err)
		return core.ExitFail
	}
	results := make([]probeTestResult, len(cfg.Probes))
	if len(cfg.Probes) > 0 {
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for i, p := range cfg.Probes {
			wg.Add(1)
			go func(idx int, pc core.ProbeConfig) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				resolved, rerr := probes.ResolveProbePreset(pc)
				if rerr != nil {
					results[idx] = buildProbeTestResult(pc.Name, nil, rerr)
					return
				}
				decoded, perr := executeAndValidateProbe(context.Background(), resolved, d.getenv)
				results[idx] = buildProbeTestResult(pc.Name, decoded, perr)
			}(i, p)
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

func resolveProbeTarget(cfgPath, probeName string) (*core.ProbeConfig, error) {
	cfg, err := core.LoadDeclarativeConfig(cfgPath)
	if err == nil {
		for i := range cfg.Probes {
			if cfg.Probes[i].Name == probeName {
				return &cfg.Probes[i], nil
			}
		}
		if _, ok := probes.LookupPreset(probeName); !ok {
			return nil, fmt.Errorf("probe %q not found in %s", probeName, core.Sanitize(cfgPath))
		}
	} else if _, ok := probes.LookupPreset(probeName); !ok {
		return nil, fmt.Errorf("load %s: %w", core.Sanitize(cfgPath), err)
	}
	return &core.ProbeConfig{Name: probeName, Preset: probeName}, nil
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

func runProbeCommand(ctx context.Context, argv []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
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

func splitProbeFlags(args []string) (flags, pos []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--config" || a == "-config" {
			flags = append(flags, a)
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			continue
		}
		pos = append(pos, a)
	}
	return flags, pos
}
