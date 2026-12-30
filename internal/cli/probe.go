package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

const probeUsage = "usage: probe <test|render|presets|list> ...\n\n" +
	"Subcommands:\n" +
	"  test <name> [--config PATH] [--json]   Run a configured probe or built-in preset and validate against abacus.*.v1\n" +
	"  test --all [--config PATH] [--json]    Run every configured [[probes]] entry and validate against abacus.*.v1\n" +
	"  render <name|file|url|-> [--width N] [--ascii] [--bearer-env VAR] [--config PATH]\n" +
	"                                         Validate and render abacus.card.v1 JSON in the terminal\n" +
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

	flagArgs, posArgs := splitProbeRenderFlags(subRest)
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

	rendered := renderProbeCardsTerminal(cards, *width, *ascii)
	if rendered != "" {
		fmt.Fprintln(d.Out, rendered)
	}
	return core.ExitOK
}

func renderProbeCardsTerminal(cards []*probes.CardPayload, width int, ascii bool) string {
	var out strings.Builder
	inner := width - 4
	if inner < 16 {
		inner = 16
	}
	hBar, vBar, tl, tr, bl, br := "─", "│", "┌", "┐", "└", "┘"
	fillGlyph, emptyGlyph := "█", "░"
	sparkGlyphs := []rune("▁▂▃▄▅▆▇█")
	if ascii {
		hBar, vBar, tl, tr, bl, br = "-", "|", "+", "+", "+", "+"
		fillGlyph, emptyGlyph = "#", "."
		sparkGlyphs = []rune("._-:=+*#")
	}
	rule := strings.Repeat(hBar, inner+2)

	for ci, card := range cards {
		if card == nil {
			continue
		}
		if ci > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(tl + rule + tr + "\n")
		head := core.Sanitize(card.Title)
		if card.Host != "" {
			head += " @" + core.Sanitize(card.Host)
		}
		if card.Stale {
			head += " [stale]"
		}
		writeCardLine(&out, vBar, head, inner)
		if card.Subtitle != "" {
			writeCardLine(&out, vBar, core.Sanitize(card.Subtitle), inner)
		}
		out.WriteString(vBar + " " + strings.Repeat(hBar, inner) + " " + vBar + "\n")
		renderCardBlocksTerminal(&out, vBar, card.Blocks, inner, 0, fillGlyph, emptyGlyph, sparkGlyphs)
		if len(card.Actions) > 0 {
			labels := make([]string, 0, len(card.Actions))
			for _, a := range card.Actions {
				labels = append(labels, "["+core.Sanitize(a.Label)+"]")
			}
			writeCardLine(&out, vBar, strings.Join(labels, "  "), inner)
		}
		out.WriteString(bl + rule + br)
		if ci+1 < len(cards) {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func renderCardBlocksTerminal(out *strings.Builder, vBar string, blocks []probes.CardBlock, inner, depth int, fillGlyph, emptyGlyph string, sparkGlyphs []rune) {
	pad := strings.Repeat("  ", depth)
	for _, b := range blocks {
		switch b.Type {
		case probes.BlockSection:
			title := core.Sanitize(b.Title)
			if b.Subtitle != "" {
				title += " - " + core.Sanitize(b.Subtitle)
			}
			writeCardLine(out, vBar, pad+title, inner)
			renderCardBlocksTerminal(out, vBar, b.Blocks, inner, depth+1, fillGlyph, emptyGlyph, sparkGlyphs)

		case probes.BlockStat:
			line := pad + core.Sanitize(b.Label) + ": " + core.Sanitize(b.Value)
			if b.Unit != "" {
				line += " " + core.Sanitize(b.Unit)
			}
			if b.Delta != "" {
				line += " (" + core.Sanitize(b.Delta) + ")"
			}
			if b.Hint != "" {
				line += " - " + core.Sanitize(b.Hint)
			}
			writeCardLine(out, vBar, line, inner)

		case probes.BlockBadge:
			text := "[" + core.Sanitize(b.Label)
			if b.Value != "" {
				text += ": " + core.Sanitize(b.Value)
			}
			text += "]"
			writeCardLine(out, vBar, pad+text, inner)

		case probes.BlockProgress:
			maxVal := 100.0
			if b.Max != nil && *b.Max > 0 {
				maxVal = *b.Max
			}
			pct := 0.0
			if b.Progress != nil {
				pct = *b.Progress / maxVal
			}
			if pct < 0 {
				pct = 0
			} else if pct > 1 {
				pct = 1
			}
			barW := 16
			filled := int(pct*float64(barW) + 0.5)
			if filled > barW {
				filled = barW
			}
			disp := core.Sanitize(b.Display)
			if disp == "" {
				disp = fmt.Sprintf("%.0f%%", pct*100)
			}
			bar := "[" + strings.Repeat(fillGlyph, filled) + strings.Repeat(emptyGlyph, barW-filled) + "]"
			writeCardLine(out, vBar, fmt.Sprintf("%s%s %s %s", pad, core.Sanitize(b.Label), bar, disp), inner)

		case probes.BlockKVList:
			if b.Title != "" {
				writeCardLine(out, vBar, pad+core.Sanitize(b.Title), inner)
			}
			for _, it := range b.Items {
				writeCardLine(out, vBar, fmt.Sprintf("%s  %s: %s", pad, core.Sanitize(it.Key), core.Sanitize(it.Value)), inner)
			}

		case probes.BlockTable:
			if b.Title != "" {
				writeCardLine(out, vBar, pad+core.Sanitize(b.Title), inner)
			}
			headers := make([]string, len(b.Columns))
			for i, col := range b.Columns {
				headers[i] = core.Sanitize(col.Label)
			}
			writeCardLine(out, vBar, pad+strings.Join(headers, "  |  "), inner)
			for _, row := range b.Rows {
				cells := make([]string, len(row))
				for i, c := range row {
					cells[i] = core.Sanitize(c)
				}
				writeCardLine(out, vBar, pad+strings.Join(cells, "  |  "), inner)
			}

		case probes.BlockSparkline:
			if len(b.Values) == 0 {
				continue
			}
			minV, maxV := b.Values[0], b.Values[0]
			for _, v := range b.Values[1:] {
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
			if b.Min != nil {
				minV = *b.Min
			}
			if b.Max != nil {
				maxV = *b.Max
			}
			span := maxV - minV
			var sp strings.Builder
			for _, v := range b.Values {
				idx := 0
				if span > 0 {
					idx = int(((v - minV) / span) * float64(len(sparkGlyphs)-1))
				}
				if idx < 0 {
					idx = 0
				} else if idx >= len(sparkGlyphs) {
					idx = len(sparkGlyphs) - 1
				}
				sp.WriteRune(sparkGlyphs[idx])
			}
			label := core.Sanitize(b.Label)
			if label != "" {
				label += ": "
			}
			writeCardLine(out, vBar, pad+label+sp.String(), inner)

		case probes.BlockAction:
			if b.Action != nil {
				writeCardLine(out, vBar, pad+"["+core.Sanitize(b.Action.Label)+"]", inner)
			}
		}
	}
}

func writeCardLine(out *strings.Builder, vBar, text string, inner int) {
	runes := []rune(text)
	if len(runes) > inner {
		if inner > 1 {
			text = string(runes[:inner-1]) + "~"
		} else {
			text = string(runes[:inner])
		}
		runes = []rune(text)
	}
	pad := inner - len(runes)
	if pad < 0 {
		pad = 0
	}
	out.WriteString(vBar + " " + text + strings.Repeat(" ", pad) + " " + vBar + "\n")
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

	resolvedPath := cfgPath
	if resolvedPath == "" {
		var err error
		resolvedPath, err = core.DefaultDeclarativeConfigPath()
		if err != nil {
			return nil, err
		}
	}
	pc, err := resolveProbeTarget(resolvedPath, target)
	if err != nil {
		return nil, err
	}
	resolved, err := probes.ResolveProbePreset(*pc)
	if err != nil {
		return nil, err
	}
	decoded, err := executeAndValidateProbe(ctx, resolved, d.getenv)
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

func splitProbeRenderFlags(args []string) (flags, pos []string) {
	valueFlags := map[string]bool{
		"--config": true, "-config": true,
		"--width": true, "-width": true,
		"--bearer-env": true, "-bearer-env": true,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-" {
			pos = append(pos, a)
			continue
		}
		if valueFlags[a] {
			flags = append(flags, a)
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			// Guard against negative numbers passed after --width without =
			if _, err := strconv.Atoi(a); err == nil {
				pos = append(pos, a)
				continue
			}
			flags = append(flags, a)
			continue
		}
		pos = append(pos, a)
	}
	return flags, pos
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
