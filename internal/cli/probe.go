package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

const probeUsage = "usage: probe test <name> [--config PATH] [--json]\n\n" +
	"Runs a configured probe from config.toml, applies its gojq map (if set), and validates the output against abacus.*.v1.\n"

func runProbe(rest []string, d Deps) int {
	if len(rest) == 0 {
		fmt.Fprint(d.Err, probeUsage)
		return core.ExitUsage
	}
	sub, subRest := rest[0], rest[1:]
	if sub != "test" {
		fmt.Fprint(d.Err, probeUsage)
		return core.ExitUsage
	}

	fs := newFlagSet("probe test")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	cfgPath := fs.String("config", "", "path to declarative config.toml")
	// Support both `probe test <name> --config ...` and `probe test --config ... <name>`.
	flagArgs, posArgs := splitProbeFlags(subRest)
	if fs.Parse(flagArgs) != nil {
		return core.ExitUsage
	}
	posArgs = append(posArgs, fs.Args()...)
	if len(posArgs) != 1 {
		fmt.Fprint(d.Err, probeUsage)
		return core.ExitUsage
	}
	probeName := posArgs[0]

	resolvedPath := strings.TrimSpace(*cfgPath)
	if resolvedPath == "" {
		var err error
		resolvedPath, err = core.DefaultDeclarativeConfigPath()
		if err != nil {
			fmt.Fprintf(d.Err, "probe test: %v\n", err)
			return core.ExitFail
		}
	}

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

func writeProbeTestResult(d Deps, name string, asJSON bool, decoded any, err error) int {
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

	if asJSON {
		out := struct {
			Name    string `json:"name"`
			Valid   bool   `json:"valid"`
			Schema  string `json:"schema,omitempty"`
			Entries int    `json:"entries,omitempty"`
			Error   string `json:"error,omitempty"`
			Payload any    `json:"payload,omitempty"`
		}{
			Name:    name,
			Valid:   err == nil,
			Schema:  schema,
			Entries: entries,
			Payload: decoded,
		}
		if err != nil {
			out.Error = err.Error()
		}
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
	fmt.Fprintf(d.Out, "PASS %s (%s, %d entries)\n", core.Sanitize(name), schema, entries)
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
