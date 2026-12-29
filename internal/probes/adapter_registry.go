package probes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// AdapterSource identifies where an adapter definition originated.
// Discovery precedence from lowest to highest is:
// builtin-preset / builtin-template < path-plugin < dropin < custom.
type AdapterSource string

const (
	AdapterSourceBuiltinPreset   AdapterSource = "builtin-preset"
	AdapterSourceBuiltinTemplate AdapterSource = "builtin-template"
	AdapterSourcePathPlugin      AdapterSource = "path-plugin"
	AdapterSourceDropin          AdapterSource = "dropin"
	AdapterSourceCustom          AdapterSource = "custom"
)

const (
	defaultAdapterTTLSeconds     = 60
	defaultAdapterTimeoutSeconds = 10
	maxAdapterNameLen            = 64
)

var (
	adapterNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	adapterEnvRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	supportedList = []string{
		SchemaCardV1,
		SchemaQuotaV1,
		SchemaSpendV1,
		SchemaTasksV1,
	}
	supportedSet = map[string]struct{}{
		SchemaQuotaV1: {},
		SchemaSpendV1: {},
		SchemaTasksV1: {},
		SchemaCardV1:  {},
	}
)

// SupportedContracts returns the sorted list of versioned abacus.*.v1 probe contracts.
func SupportedContracts() []string {
	out := make([]string, len(supportedList))
	copy(out, supportedList)
	return out
}

// IsSupportedContract reports whether schema is a known abacus.*.v1 contract identifier.
func IsSupportedContract(schema string) bool {
	_, ok := supportedSet[strings.TrimSpace(schema)]
	return ok
}

// AdapterSpec describes a CLI-to-JSON host adapter managed by AdapterRegistry.
// All fields are declarative metadata; constructing or inspecting an AdapterSpec
// never executes host commands or touches the network.
type AdapterSpec struct {
	Name           string        `json:"name"`
	Description    string        `json:"description,omitempty"`
	Provider       string        `json:"provider,omitempty"`
	Contract       string        `json:"contract,omitempty"`
	Source         AdapterSource `json:"source"`
	Preset         string        `json:"preset,omitempty"`
	Cmd            []string      `json:"cmd,omitempty"`
	Map            string        `json:"map,omitempty"`
	ScriptPath     string        `json:"script_path,omitempty"`
	ScriptTemplate string        `json:"script_template,omitempty"`
	TTLSeconds     int           `json:"ttl_seconds"`
	TimeoutSeconds int           `json:"timeout_seconds,omitempty"`
	RequiredBins   []string      `json:"required_bins,omitempty"`
	EnvVars        []string      `json:"env_vars,omitempty"`
	Tags           []string      `json:"tags,omitempty"`
}

func (s AdapterSpec) clone() AdapterSpec {
	c := s
	if s.Cmd != nil {
		c.Cmd = append([]string(nil), s.Cmd...)
	}
	if s.RequiredBins != nil {
		c.RequiredBins = append([]string(nil), s.RequiredBins...)
	}
	if s.EnvVars != nil {
		c.EnvVars = append([]string(nil), s.EnvVars...)
	}
	if s.Tags != nil {
		c.Tags = append([]string(nil), s.Tags...)
	}
	return c
}

// Validate checks adapter naming, contract identifier, gojq map syntax, bounds,
// and environment variable names without executing external commands.
func (s AdapterSpec) Validate() error {
	name := strings.ToLower(strings.TrimSpace(s.Name))
	if name == "" {
		return errors.New("adapter name is required")
	}
	if len(name) > maxAdapterNameLen || !adapterNameRE.MatchString(name) {
		return fmt.Errorf("invalid adapter name %q: must match %s", s.Name, adapterNameRE.String())
	}
	if hasControlChar(s.Description) || hasControlChar(s.Provider) {
		return fmt.Errorf("adapter %q: description and provider must not contain control characters", name)
	}
	if s.Contract != "" && !IsSupportedContract(s.Contract) {
		return fmt.Errorf("adapter %q: unsupported contract %q (supported: %s)", name, s.Contract, strings.Join(supportedList, ", "))
	}
	if s.TTLSeconds < 0 {
		return fmt.Errorf("adapter %q: ttl_seconds must be >= 0, got %d", name, s.TTLSeconds)
	}
	if s.TimeoutSeconds < 0 {
		return fmt.Errorf("adapter %q: timeout_seconds must be >= 0, got %d", name, s.TimeoutSeconds)
	}
	if len(s.Cmd) == 0 && strings.TrimSpace(s.ScriptPath) == "" && strings.TrimSpace(s.ScriptTemplate) == "" && strings.TrimSpace(s.Preset) == "" {
		return fmt.Errorf("adapter %q: at least one of cmd, script_path, script_template, or preset is required", name)
	}
	for i, arg := range s.Cmd {
		if hasControlChar(arg) {
			return fmt.Errorf("adapter %q: cmd[%d] must not contain control characters", name, i)
		}
	}
	if strings.TrimSpace(s.ScriptPath) != "" && hasControlChar(s.ScriptPath) {
		return fmt.Errorf("adapter %q: script_path must not contain control characters", name)
	}
	for i, env := range s.EnvVars {
		if !adapterEnvRE.MatchString(env) {
			return fmt.Errorf("adapter %q: env_vars[%d] %q must be a valid environment variable name", name, i, env)
		}
	}
	if strings.TrimSpace(s.Map) != "" {
		if _, err := compileProbeMap(s.Map); err != nil {
			return fmt.Errorf("adapter %q: invalid gojq map: %w", name, err)
		}
	}
	return nil
}

// DiscoverOptions configures filesystem discovery of custom rex-* plugins and probes.d/ drop-ins.
type DiscoverOptions struct {
	// DropinDirs lists directories scanned for SwiftBar-style executable scripts (e.g. ~/.config/abacus/probes.d).
	DropinDirs []string
	// PluginDirs lists PATH-like directories scanned for rex-probe-* or rex-*-<contract> executables.
	// Earlier directories take precedence over later directories for the same plugin name.
	PluginDirs []string
	// IncludeDefaultDropinDir prepends DefaultDropinsDir() to DropinDirs when true.
	IncludeDefaultDropinDir bool
}

// SkippedAdapter records a file skipped during discovery along with its reason.
type SkippedAdapter struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// DiscoverReport summarizes the outcome of AdapterRegistry.Discover.
type DiscoverReport struct {
	Added    []AdapterSpec    `json:"added,omitempty"`
	Replaced []string         `json:"replaced,omitempty"`
	Skipped  []SkippedAdapter `json:"skipped,omitempty"`
}

// DropinScriptOptions customizes generated SwiftBar-style probes.d/ scripts.
type DropinScriptOptions struct {
	// TTL overrides the adapter's default TTLSeconds when > 0.
	TTL time.Duration
	// Extension sets the filename suffix (defaults to ".sh").
	Extension string
	// Shebang sets the script interpreter line (defaults to "#!/usr/bin/env bash").
	Shebang string
}

// ConfigStanzaOptions customizes generated [[probes]] config.toml stanzas.
type ConfigStanzaOptions struct {
	// ExpandPreset forces emitting explicit contract/cmd/map fields instead of preset = "...".
	ExpandPreset bool
	// DropinPath, when non-empty, emits cmd = [DropinPath] instead of inline cmd/map.
	DropinPath string
	// Contract supplies or overrides the abacus.*.v1 contract when generating a stanza for
	// an adapter without a declared contract (such as an unhinted custom drop-in).
	Contract string
	// BearerTokenEnv optionally adds bearer_token_env = "..." (must be an env var name).
	BearerTokenEnv string
	// IncludeComments adds descriptive comment headers above each [[probes]] stanza.
	IncludeComments bool
}

// AdapterValidationResult holds the decoded payload and non-fatal diagnostics
// produced by validating adapter JSON output against an abacus.*.v1 contract.
type AdapterValidationResult struct {
	Adapter      string   `json:"adapter,omitempty"`
	Schema       string   `json:"schema"`
	Payload      any      `json:"-"`
	PayloadBytes int      `json:"payload_bytes"`
	Warnings     []string `json:"warnings,omitempty"`
}

// AdapterRegistry manages built-in presets, built-in rex-* CLI templates,
// discovered probes.d/ drop-ins, PATH rex-* plugins, and custom adapters.
// All methods are safe for concurrent use.
type AdapterRegistry struct {
	mu       sync.RWMutex
	adapters map[string]AdapterSpec
}

// NewEmptyAdapterRegistry returns a registry with no preloaded adapters.
func NewEmptyAdapterRegistry() *AdapterRegistry {
	return &AdapterRegistry{
		adapters: make(map[string]AdapterSpec),
	}
}

// NewAdapterRegistry returns a registry preloaded with all built-in presets
// (ccswap, cswap, ccusage, codexbar) and built-in rex-* templates
// (claude-code, gemini-cli, opencode, beads-summary).
func NewAdapterRegistry() *AdapterRegistry {
	r := NewEmptyAdapterRegistry()
	for _, p := range Presets() {
		spec := AdapterSpec{
			Name:           p.Name,
			Description:    p.Description,
			Provider:       presetProvider(p.Name),
			Contract:       p.Contract,
			Source:         AdapterSourceBuiltinPreset,
			Preset:         p.Name,
			Cmd:            append([]string(nil), p.Cmd...),
			Map:            p.Map,
			TTLSeconds:     p.DefaultTTLSeconds,
			TimeoutSeconds: defaultAdapterTimeoutSeconds,
			RequiredBins:   presetRequiredBins(p.Cmd),
			Tags:           []string{"builtin", "preset"},
		}
		r.adapters[spec.Name] = spec
	}
	for _, tmpl := range builtinAdapterTemplates() {
		r.adapters[tmpl.Name] = tmpl.clone()
	}
	return r
}

// Register validates and inserts (or replaces) an adapter definition.
func (r *AdapterRegistry) Register(spec AdapterSpec) error {
	spec.Name = strings.ToLower(strings.TrimSpace(spec.Name))
	if spec.Source == "" {
		spec.Source = AdapterSourceCustom
	}
	if spec.TTLSeconds == 0 {
		spec.TTLSeconds = defaultAdapterTTLSeconds
	}
	if spec.TimeoutSeconds == 0 {
		spec.TimeoutSeconds = defaultAdapterTimeoutSeconds
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	r.adapters[spec.Name] = spec.clone()
	r.mu.Unlock()
	return nil
}

// Unregister removes an adapter by name, reporting whether it existed.
func (r *AdapterRegistry) Unregister(name string) bool {
	key := strings.ToLower(strings.TrimSpace(name))
	r.mu.Lock()
	_, existed := r.adapters[key]
	if existed {
		delete(r.adapters, key)
	}
	r.mu.Unlock()
	return existed
}

// Lookup returns a defensive copy of a registered adapter by name.
func (r *AdapterRegistry) Lookup(name string) (AdapterSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	r.mu.RLock()
	spec, ok := r.adapters[key]
	r.mu.RUnlock()
	if !ok {
		return AdapterSpec{}, false
	}
	return spec.clone(), true
}

// List returns all registered adapters sorted deterministically by name.
func (r *AdapterRegistry) List() []AdapterSpec {
	r.mu.RLock()
	out := make([]AdapterSpec, 0, len(r.adapters))
	for _, spec := range r.adapters {
		out = append(out, spec.clone())
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// ListByContract returns all adapters matching contract (for example SchemaSpendV1), sorted by name.
func (r *AdapterRegistry) ListByContract(contract string) []AdapterSpec {
	want := strings.TrimSpace(contract)
	all := r.List()
	out := make([]AdapterSpec, 0, len(all))
	for _, spec := range all {
		if spec.Contract == want {
			out = append(out, spec)
		}
	}
	return out
}

// ListBySource returns all adapters matching source, sorted by name.
func (r *AdapterRegistry) ListBySource(source AdapterSource) []AdapterSpec {
	all := r.List()
	out := make([]AdapterSpec, 0, len(all))
	for _, spec := range all {
		if spec.Source == source {
			out = append(out, spec)
		}
	}
	return out
}

// Discover scans configured plugin and probes.d/ drop-in directories for safe,
// owner-executable, non-group/world-writable adapters and merges them into the registry.
// Missing directories are ignored without error.
func (r *AdapterRegistry) Discover(opts DiscoverOptions) (DiscoverReport, error) {
	var report DiscoverReport

	// 1. Scan PATH-like plugin directories first (earlier dir wins on collision).
	seenPlugins := make(map[string]struct{})
	for _, rawDir := range opts.PluginDirs {
		dir, err := normalizeDiscoverDir(rawDir)
		if err != nil || dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return report, fmt.Errorf("discover plugins in %s: %w", dir, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") || entry.IsDir() {
				continue
			}
			adapterName, contract, ttl, matched := parseRexPluginFilename(name)
			if !matched {
				continue
			}
			fullPath := filepath.Join(dir, name)
			if reason := checkSafeExecutable(fullPath); reason != "" {
				report.Skipped = append(report.Skipped, SkippedAdapter{Path: fullPath, Reason: reason})
				continue
			}
			if !adapterNameRE.MatchString(adapterName) {
				report.Skipped = append(report.Skipped, SkippedAdapter{Path: fullPath, Reason: "invalid adapter name"})
				continue
			}
			if _, already := seenPlugins[adapterName]; already {
				continue
			}
			seenPlugins[adapterName] = struct{}{}

			spec := AdapterSpec{
				Name:           adapterName,
				Description:    fmt.Sprintf("Discovered rex-* host plugin (%s)", name),
				Contract:       contract,
				Source:         AdapterSourcePathPlugin,
				Cmd:            []string{fullPath},
				ScriptPath:     fullPath,
				TTLSeconds:     durationToTTLSeconds(ttl),
				TimeoutSeconds: defaultAdapterTimeoutSeconds,
				Tags:           []string{"discovered", "path-plugin"},
			}
			merged, replaced := r.mergeDiscovered(spec)
			if replaced {
				report.Replaced = append(report.Replaced, merged.Name)
			}
			report.Added = append(report.Added, merged)
		}
	}

	// 2. Scan SwiftBar-style probes.d/ drop-in directories (override built-ins and path plugins).
	dropinDirs := make([]string, 0, len(opts.DropinDirs)+1)
	if opts.IncludeDefaultDropinDir {
		if defDir, err := DefaultDropinsDir(); err == nil && defDir != "" {
			dropinDirs = append(dropinDirs, defDir)
		}
	}
	dropinDirs = append(dropinDirs, opts.DropinDirs...)

	for _, rawDir := range dropinDirs {
		dir, err := normalizeDiscoverDir(rawDir)
		if err != nil || dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return report, fmt.Errorf("discover dropins in %s: %w", dir, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") || entry.IsDir() {
				continue
			}
			fullPath := filepath.Join(dir, name)
			if reason := checkSafeExecutable(fullPath); reason != "" {
				report.Skipped = append(report.Skipped, SkippedAdapter{Path: fullPath, Reason: reason})
				continue
			}
			probeName, ttl := parseDropinFilename(name)
			adapterName := strings.ToLower(strings.TrimSpace(probeName))
			if !adapterNameRE.MatchString(adapterName) {
				report.Skipped = append(report.Skipped, SkippedAdapter{Path: fullPath, Reason: "invalid adapter name"})
				continue
			}
			spec := AdapterSpec{
				Name:           adapterName,
				Description:    fmt.Sprintf("Discovered probes.d drop-in (%s)", name),
				Contract:       inferContractFromName(adapterName),
				Source:         AdapterSourceDropin,
				Cmd:            []string{fullPath},
				ScriptPath:     fullPath,
				TTLSeconds:     durationToTTLSeconds(ttl),
				TimeoutSeconds: defaultAdapterTimeoutSeconds,
				Tags:           []string{"discovered", "dropin"},
			}
			merged, replaced := r.mergeDiscovered(spec)
			if replaced {
				report.Replaced = append(report.Replaced, merged.Name)
			}
			report.Added = append(report.Added, merged)
		}
	}

	sort.Slice(report.Added, func(i, j int) bool {
		if report.Added[i].Name != report.Added[j].Name {
			return report.Added[i].Name < report.Added[j].Name
		}
		return report.Added[i].ScriptPath < report.Added[j].ScriptPath
	})
	sort.Strings(report.Replaced)
	sort.Slice(report.Skipped, func(i, j int) bool {
		return report.Skipped[i].Path < report.Skipped[j].Path
	})
	return report, nil
}

func (r *AdapterRegistry) mergeDiscovered(spec AdapterSpec) (merged AdapterSpec, replaced bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.adapters[spec.Name]; ok {
		replaced = true
		// Preserve contract/provider metadata from a shadowed built-in when the
		// drop-in or plugin filename didn't encode an explicit contract suffix.
		if spec.Contract == "" && existing.Contract != "" {
			spec.Contract = existing.Contract
		}
		if spec.Provider == "" && existing.Provider != "" {
			spec.Provider = existing.Provider
		}
	}
	stored := spec.clone()
	r.adapters[spec.Name] = stored
	return stored.clone(), replaced
}

// ValidatePayload decodes rawJSON via DecodeEnvelope and verifies that it matches
// the registered adapter's declared contract (when present).
func (r *AdapterRegistry) ValidatePayload(adapterName string, rawJSON []byte) (AdapterValidationResult, error) {
	key := strings.ToLower(strings.TrimSpace(adapterName))
	expectedContract := ""
	if key != "" {
		if spec, ok := r.Lookup(key); ok {
			expectedContract = spec.Contract
		}
	}
	res, err := ValidateContractPayload(expectedContract, rawJSON)
	if err != nil {
		if key != "" {
			return AdapterValidationResult{}, fmt.Errorf("adapter %q: %w", key, err)
		}
		return AdapterValidationResult{}, err
	}
	res.Adapter = key
	return res, nil
}

// ValidateContractPayload validates rawJSON against Abacus's versioned probe contracts
// (abacus.quota.v1, abacus.spend.v1, abacus.tasks.v1, abacus.card.v1) and optionally
// asserts that the decoded envelope matches expectedContract.
func ValidateContractPayload(expectedContract string, rawJSON []byte) (AdapterValidationResult, error) {
	expected := strings.TrimSpace(expectedContract)
	if expected != "" && !IsSupportedContract(expected) {
		return AdapterValidationResult{}, fmt.Errorf("unsupported expected contract %q", expected)
	}
	decoded, err := DecodeEnvelope(rawJSON)
	if err != nil {
		return AdapterValidationResult{}, err
	}

	res := AdapterValidationResult{
		Payload:      decoded,
		PayloadBytes: len(rawJSON),
	}

	switch p := decoded.(type) {
	case QuotaPayload:
		res.Schema = SchemaQuotaV1
		res.Warnings = collectCommonWarnings(p.Host, p.TTLSeconds, p.Stale, p.Error, len(p.Entries), "entries")
	case SpendPayload:
		res.Schema = SchemaSpendV1
		res.Warnings = collectCommonWarnings(p.Host, p.TTLSeconds, p.Stale, p.Error, len(p.Entries), "entries")
	case TasksPayload:
		res.Schema = SchemaTasksV1
		res.Warnings = collectCommonWarnings(p.Host, p.TTLSeconds, p.Stale, p.Error, len(p.Entries), "entries")
	case CardPayload:
		res.Schema = SchemaCardV1
		res.Warnings = collectCommonWarnings(p.Host, p.TTLSeconds, p.Stale, p.Error, len(p.Blocks), "blocks")
	case []CardPayload:
		res.Schema = SchemaCardV1
		if len(p) == 0 {
			res.Warnings = append(res.Warnings, "card deck is empty")
		}
		for i, c := range p {
			for _, w := range collectCommonWarnings(c.Host, c.TTLSeconds, c.Stale, c.Error, len(c.Blocks), "blocks") {
				res.Warnings = append(res.Warnings, fmt.Sprintf("cards[%d]: %s", i, w))
			}
		}
	default:
		return AdapterValidationResult{}, fmt.Errorf("unexpected decoded payload type %T", decoded)
	}

	if expected != "" && res.Schema != expected {
		return AdapterValidationResult{}, fmt.Errorf("contract mismatch: expected %q, got %q", expected, res.Schema)
	}
	return res, nil
}

func collectCommonWarnings(host string, ttl *int, stale bool, errMsg string, itemCount int, itemLabel string) []string {
	var warnings []string
	if stale {
		warnings = append(warnings, "payload marked stale")
	}
	if strings.TrimSpace(errMsg) != "" {
		warnings = append(warnings, fmt.Sprintf("payload reports probe error: %s", core.Sanitize(errMsg)))
	}
	if itemCount == 0 {
		warnings = append(warnings, fmt.Sprintf("payload contains 0 %s", itemLabel))
	}
	if strings.TrimSpace(host) == "" {
		warnings = append(warnings, "host field is empty")
	}
	if ttl == nil || *ttl == 0 {
		warnings = append(warnings, "ttl_seconds is omitted or 0")
	}
	return warnings
}

// TransformAndValidate applies a registered adapter's pure-Go gojq map expression
// (if configured) to rawCLIOutput and validates the resulting JSON against the
// adapter's abacus.*.v1 contract. Requires zero host shell execution.
func (r *AdapterRegistry) TransformAndValidate(
	ctx context.Context,
	adapterName string,
	rawCLIOutput []byte,
	now time.Time,
	host string,
) ([]byte, AdapterValidationResult, error) {
	spec, ok := r.Lookup(adapterName)
	if !ok {
		return nil, AdapterValidationResult{}, fmt.Errorf("unknown adapter %q", adapterName)
	}
	payload := rawCLIOutput
	if strings.TrimSpace(spec.Map) != "" {
		var err error
		payload, err = ApplyProbeMapWithVars(ctx, rawCLIOutput, spec.Map, now, host)
		if err != nil {
			return nil, AdapterValidationResult{}, fmt.Errorf("adapter %q map failed: %w", spec.Name, err)
		}
	}
	res, err := r.ValidatePayload(spec.Name, payload)
	if err != nil {
		return nil, AdapterValidationResult{}, err
	}
	return payload, res, nil
}

// DropinFilename formats a SwiftBar-style filename (<name>.<ttl><ext>) that
// round-trips through parseDropinFilename with the exact name and TTL.
func (r *AdapterRegistry) DropinFilename(name string, opts DropinScriptOptions) (string, error) {
	spec, ok := r.Lookup(name)
	if !ok {
		return "", fmt.Errorf("unknown adapter %q", name)
	}
	return dropinFilenameForSpec(spec, opts), nil
}

func dropinFilenameForSpec(spec AdapterSpec, opts DropinScriptOptions) string {
	ttl := opts.TTL
	if ttl <= 0 {
		secs := spec.TTLSeconds
		if secs <= 0 {
			secs = defaultAdapterTTLSeconds
		}
		ttl = time.Duration(secs) * time.Second
	}
	ext := strings.TrimSpace(opts.Extension)
	if ext == "" {
		ext = ".sh"
	} else if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return fmt.Sprintf("%s.%s%s", spec.Name, formatDropinTTL(ttl), ext)
}

// GenerateDropinScript renders a ready-to-install executable probes.d/ script
// and its SwiftBar-style filename for the named adapter.
func (r *AdapterRegistry) GenerateDropinScript(name string, opts DropinScriptOptions) (filename string, script string, err error) {
	spec, ok := r.Lookup(name)
	if !ok {
		return "", "", fmt.Errorf("unknown adapter %q", name)
	}
	filename = dropinFilenameForSpec(spec, opts)

	ttl := opts.TTL
	if ttl <= 0 {
		secs := spec.TTLSeconds
		if secs <= 0 {
			secs = defaultAdapterTTLSeconds
		}
		ttl = time.Duration(secs) * time.Second
	}
	ttlSecs := durationToTTLSeconds(ttl)

	if strings.TrimSpace(spec.ScriptTemplate) != "" {
		body := strings.ReplaceAll(spec.ScriptTemplate, "{{TTL_SECONDS}}", strconv.Itoa(ttlSecs))
		if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		return filename, body, nil
	}

	shebang := strings.TrimSpace(opts.Shebang)
	if shebang == "" {
		shebang = "#!/usr/bin/env bash"
	}

	var b strings.Builder
	b.WriteString(shebang)
	b.WriteString("\n")
	b.WriteString("set -euo pipefail\n")
	b.WriteString(fmt.Sprintf("# Abacus rex-probes drop-in: %s", spec.Name))
	if spec.Contract != "" {
		b.WriteString(fmt.Sprintf(" (%s)", spec.Contract))
	}
	b.WriteString("\n")
	if spec.Description != "" {
		b.WriteString(fmt.Sprintf("# %s\n", strings.ReplaceAll(spec.Description, "\n", " ")))
	}
	b.WriteString("\n")

	if strings.TrimSpace(spec.ScriptPath) != "" && len(spec.Cmd) <= 1 && strings.TrimSpace(spec.Map) == "" {
		b.WriteString("exec ")
		b.WriteString(shellQuote(spec.ScriptPath))
		b.WriteString(" \"$@\"\n")
		return filename, b.String(), nil
	}

	if len(spec.Cmd) == 0 {
		return "", "", fmt.Errorf("adapter %q has no command or script template to render", spec.Name)
	}

	bin := spec.Cmd[0]
	b.WriteString("now=\"${ABACUS_NOW:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}\"\n")
	b.WriteString("host=\"${ABACUS_HOST:-$(hostname -s)}\"\n")
	b.WriteString(fmt.Sprintf("if ! command -v %s >/dev/null 2>&1; then\n", shellQuote(bin)))
	b.WriteString(fmt.Sprintf("  echo \"missing required command: %s\" >&2\n", strings.ReplaceAll(bin, `"`, `\"`)))
	b.WriteString("  exit 127\n")
	b.WriteString("fi\n")

	quotedCmd := make([]string, len(spec.Cmd))
	for i, arg := range spec.Cmd {
		quotedCmd[i] = shellQuote(arg)
	}
	cmdLine := strings.Join(quotedCmd, " ")

	if strings.TrimSpace(spec.Map) == "" {
		b.WriteString("exec ")
		b.WriteString(cmdLine)
		b.WriteString("\n")
		return filename, b.String(), nil
	}

	b.WriteString("if ! command -v jq >/dev/null 2>&1; then\n")
	b.WriteString("  echo \"missing required command: jq\" >&2\n")
	b.WriteString("  exit 127\n")
	b.WriteString("fi\n")
	b.WriteString(cmdLine)
	b.WriteString(" | jq --arg now \"$now\" --arg host \"$host\" ")
	b.WriteString(shellQuote(strings.TrimSpace(spec.Map)))
	b.WriteString("\n")
	return filename, b.String(), nil
}

// WriteDropinScript writes a generated SwiftBar-style drop-in script into dir with
// safe owner-only executable permissions (0700) so DiscoverDropins accepts it immediately.
func (r *AdapterRegistry) WriteDropinScript(dir, name string, opts DropinScriptOptions) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("dropin target directory is required")
	}
	filename, script, err := r.GenerateDropinScript(name, opts)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(filename, `/\`) || strings.Contains(filename, "..") {
		return "", fmt.Errorf("unsafe dropin filename %q", filename)
	}
	absDir, err := normalizeDiscoverDir(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return "", fmt.Errorf("create dropin dir %s: %w", absDir, err)
	}
	fullPath := filepath.Join(absDir, filename)
	if err := os.WriteFile(fullPath, []byte(script), 0o700); err != nil {
		return "", fmt.Errorf("write dropin script %s: %w", fullPath, err)
	}
	if err := os.Chmod(fullPath, 0o700); err != nil {
		return "", fmt.Errorf("chmod dropin script %s: %w", fullPath, err)
	}
	return fullPath, nil
}

// ProbeConfig converts a registered adapter into a validated core.ProbeConfig.
func (r *AdapterRegistry) ProbeConfig(name string, opts ConfigStanzaOptions) (core.ProbeConfig, error) {
	spec, ok := r.Lookup(name)
	if !ok {
		return core.ProbeConfig{}, fmt.Errorf("unknown adapter %q", name)
	}
	if opts.BearerTokenEnv != "" && !adapterEnvRE.MatchString(opts.BearerTokenEnv) {
		return core.ProbeConfig{}, fmt.Errorf("bearer_token_env %q must be a valid environment variable name", opts.BearerTokenEnv)
	}

	contract := strings.TrimSpace(opts.Contract)
	if contract != "" && !IsSupportedContract(contract) {
		return core.ProbeConfig{}, fmt.Errorf("unsupported contract %q", contract)
	}
	if contract == "" {
		contract = spec.Contract
	}

	ttl := spec.TTLSeconds
	if ttl <= 0 {
		ttl = defaultAdapterTTLSeconds
	}

	cfg := core.ProbeConfig{
		Name:           spec.Name,
		TTLSeconds:     ttl,
		BearerTokenEnv: strings.TrimSpace(opts.BearerTokenEnv),
	}

	switch {
	case strings.TrimSpace(opts.DropinPath) != "":
		if contract == "" {
			return core.ProbeConfig{}, fmt.Errorf("adapter %q: contract is required when emitting a drop-in config stanza", spec.Name)
		}
		cfg.Contract = contract
		cfg.Cmd = []string{strings.TrimSpace(opts.DropinPath)}
	case spec.Preset != "" && !opts.ExpandPreset && strings.TrimSpace(spec.ScriptPath) == "":
		cfg.Preset = spec.Preset
	default:
		if contract == "" {
			return core.ProbeConfig{}, fmt.Errorf("adapter %q: contract is required to emit a [[probes]] stanza (pass ConfigStanzaOptions.Contract)", spec.Name)
		}
		cfg.Contract = contract
		switch {
		case strings.TrimSpace(spec.ScriptPath) != "":
			cfg.Cmd = []string{spec.ScriptPath}
		case len(spec.Cmd) > 0:
			cfg.Cmd = append([]string(nil), spec.Cmd...)
			cfg.Map = strings.TrimSpace(spec.Map)
		case strings.TrimSpace(spec.ScriptTemplate) != "":
			cfg.Cmd = []string{filepath.Join("~/.config/abacus/probes.d", dropinFilenameForSpec(spec, DropinScriptOptions{}))}
		default:
			return core.ProbeConfig{}, fmt.Errorf("adapter %q: no command, preset, or drop-in path available", spec.Name)
		}
	}
	return cfg, nil
}

// GenerateConfigStanza renders a single [[probes]] TOML stanza compatible with
// core.ParseDeclarativeTOML and core.DeclarativeConfig.Validate.
func (r *AdapterRegistry) GenerateConfigStanza(name string, opts ConfigStanzaOptions) (string, error) {
	spec, ok := r.Lookup(name)
	if !ok {
		return "", fmt.Errorf("unknown adapter %q", name)
	}
	cfg, err := r.ProbeConfig(name, opts)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	if opts.IncludeComments && spec.Description != "" {
		b.WriteString("# ")
		b.WriteString(strings.ReplaceAll(spec.Description, "\n", " "))
		b.WriteString("\n")
	}
	b.WriteString("[[probes]]\n")
	b.WriteString("name = ")
	b.WriteString(strconv.Quote(cfg.Name))
	b.WriteString("\n")
	if cfg.Preset != "" {
		b.WriteString("preset = ")
		b.WriteString(strconv.Quote(cfg.Preset))
		b.WriteString("\n")
	}
	if cfg.Contract != "" {
		b.WriteString("contract = ")
		b.WriteString(strconv.Quote(cfg.Contract))
		b.WriteString("\n")
	}
	if len(cfg.Cmd) > 0 {
		quoted := make([]string, len(cfg.Cmd))
		for i, arg := range cfg.Cmd {
			quoted[i] = strconv.Quote(arg)
		}
		b.WriteString("cmd = [")
		b.WriteString(strings.Join(quoted, ", "))
		b.WriteString("]\n")
	}
	if cfg.Map != "" {
		b.WriteString("map = ")
		b.WriteString(strconv.Quote(cfg.Map))
		b.WriteString("\n")
	}
	if cfg.TTLSeconds > 0 {
		b.WriteString("ttl = ")
		b.WriteString(strconv.Itoa(cfg.TTLSeconds))
		b.WriteString("\n")
	}
	if cfg.BearerTokenEnv != "" {
		b.WriteString("bearer_token_env = ")
		b.WriteString(strconv.Quote(cfg.BearerTokenEnv))
		b.WriteString("\n")
	}
	return b.String(), nil
}

// GenerateConfigDocument renders a complete version = 1 config.toml document for
// the requested adapter names (or all registered adapters with contracts/presets
// when names is empty) and verifies it with core.ParseDeclarativeTOML.
func (r *AdapterRegistry) GenerateConfigDocument(names []string, opts ConfigStanzaOptions) (string, error) {
	selected := names
	if len(selected) == 0 {
		all := r.List()
		selected = make([]string, 0, len(all))
		for _, spec := range all {
			if spec.Contract != "" || spec.Preset != "" || opts.Contract != "" {
				selected = append(selected, spec.Name)
			}
		}
	}

	var b strings.Builder
	b.WriteString("version = 1\n")
	for _, name := range selected {
		stanza, err := r.GenerateConfigStanza(name, opts)
		if err != nil {
			return "", err
		}
		b.WriteString("\n")
		b.WriteString(stanza)
	}
	doc := b.String()
	parsed, err := core.ParseDeclarativeTOML([]byte(doc))
	if err != nil {
		return "", fmt.Errorf("generated config failed TOML parse: %w", err)
	}
	if err := parsed.Validate(); err != nil {
		return "", fmt.Errorf("generated config failed validation: %w", err)
	}
	return doc, nil
}

func presetProvider(name string) string {
	switch name {
	case "ccusage":
		return "claude"
	case "ccswap", "cswap", "codexbar":
		return "multi"
	default:
		return ""
	}
}

func presetRequiredBins(cmd []string) []string {
	if len(cmd) == 0 {
		return nil
	}
	return []string{cmd[0]}
}

func normalizeDiscoverDir(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", errors.New("cannot resolve home directory")
		}
		if trimmed == "~" {
			trimmed = home
		} else {
			trimmed = filepath.Join(home, trimmed[2:])
		}
	}
	return filepath.Abs(trimmed)
}

func checkSafeExecutable(fullPath string) string {
	fi, err := os.Lstat(fullPath)
	if err != nil {
		return "stat failed"
	}
	if !fi.Mode().IsRegular() {
		return "not regular file"
	}
	mode := fi.Mode().Perm()
	if mode&0o100 == 0 {
		return "not owner-executable"
	}
	if mode&0o022 != 0 {
		return "group/world-writable"
	}
	return ""
}

func parseRexPluginFilename(filename string) (adapterName string, contract string, ttl time.Duration, matched bool) {
	stem, parsedTTL := parseDropinFilename(filename)
	lower := strings.ToLower(strings.TrimSpace(stem))
	if strings.HasPrefix(lower, "rex-probe-") {
		name := strings.TrimPrefix(lower, "rex-probe-")
		if name == "" {
			return "", "", 0, false
		}
		return name, inferContractFromName(name), parsedTTL, true
	}
	if strings.HasPrefix(lower, "rex-") {
		name := strings.TrimPrefix(lower, "rex-")
		inferred := inferContractFromName(name)
		if name == "" || inferred == "" {
			return "", "", 0, false
		}
		return name, inferred, parsedTTL, true
	}
	return "", "", 0, false
}

func inferContractFromName(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasSuffix(lower, "-quota"), strings.HasSuffix(lower, "_quota"):
		return SchemaQuotaV1
	case strings.HasSuffix(lower, "-spend"), strings.HasSuffix(lower, "_spend"):
		return SchemaSpendV1
	case strings.HasSuffix(lower, "-tasks"), strings.HasSuffix(lower, "_tasks"):
		return SchemaTasksV1
	case strings.HasSuffix(lower, "-card"), strings.HasSuffix(lower, "_card"):
		return SchemaCardV1
	default:
		return ""
	}
}

func formatDropinTTL(d time.Duration) string {
	if d <= 0 {
		d = defaultDropinTTL
	}
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d%time.Minute == 0 && d >= 2*time.Minute:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", int(d/time.Second))
	default:
		return d.String()
	}
}

func durationToTTLSeconds(d time.Duration) int {
	if d <= 0 {
		return defaultAdapterTTLSeconds
	}
	secs := int(d / time.Second)
	if secs <= 0 {
		return 1
	}
	return secs
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

const claudeCodeMapExpr = `{
  schema: "abacus.spend.v1",
  probe: "claude-code",
  source: "claude-code telemetry",
  host: $host,
  currency: "USD",
  collected_at: $now,
  ttl_seconds: 120,
  entries: (
    if (.daily | type) == "array" then
      [.daily[] | ({
        provider: "claude",
        period: (.date // .period // "today"),
        tokens: {
          input: (.inputTokens // .input // 0),
          output: (.outputTokens // .output // 0),
          cache_read: (.cacheReadTokens // .cache_read // 0),
          cache_write: (.cacheCreationTokens // .cache_write // 0),
          total: (.totalTokens // .total // ((.inputTokens // .input // 0) + (.outputTokens // .output // 0) + (.cacheReadTokens // .cache_read // 0) + (.cacheCreationTokens // .cache_write // 0)))
        }
      }
      + (if (.model // "") != "" then {model: .model} else {} end)
      + (if (.totalCost // .cost_usd) != null then {cost_usd: (.totalCost // .cost_usd)} else {} end)
      + (if .sessions != null then {sessions: .sessions} else {} end)
      + (if .requests != null then {requests: .requests} else {} end))]
    elif (.modelUsage | type) == "object" then
      [.modelUsage | to_entries[] | ({
        provider: "claude",
        model: .key,
        period: "total",
        tokens: {
          input: (.value.inputTokens // 0),
          output: (.value.outputTokens // 0),
          cache_read: (.value.cacheReadInputTokens // 0),
          cache_write: (.value.cacheCreationInputTokens // 0),
          total: ((.value.inputTokens // 0) + (.value.outputTokens // 0) + (.value.cacheReadInputTokens // 0) + (.value.cacheCreationInputTokens // 0))
        }
      } + (if .value.costUSD != null then {cost_usd: .value.costUSD} else {} end))]
    else
      []
    end
  )
}
+ (
  if (.totals | type) == "object" then
    {
      totals: (
        {period: (.totals.period // "today")}
        + (if (.totals.totalCost // .totals.cost_usd) != null then {cost_usd: (.totals.totalCost // .totals.cost_usd)} else {} end)
        + (if (.totals.totalTokens // .totals.tokens.total) != null then {tokens: {total: (.totals.totalTokens // .totals.tokens.total)}} else {} end)
      )
    }
  else
    {}
  end
)`

const geminiCLIMapExpr = `{
  schema: "abacus.spend.v1",
  probe: "gemini-cli",
  source: "gemini-cli sessions",
  host: $host,
  currency: "USD",
  collected_at: $now,
  ttl_seconds: 120,
  entries: (
    if (.daily | type) == "array" then
      [.daily[] | ({
        provider: "gemini",
        period: (.date // .period // "today"),
        tokens: {
          input: (.input // 0),
          output: (.output // 0),
          cache_read: (.cached // .cache_read // 0),
          reasoning: (.thoughts // .reasoning // 0),
          total: (.total // ((.input // 0) + (.output // 0) + (.cached // .cache_read // 0) + (.thoughts // .reasoning // 0)))
        }
      }
      + (if (.model // "") != "" then {model: .model} else {} end)
      + (if .cost_usd != null then {cost_usd: .cost_usd} else {} end)
      + (if .sessions != null then {sessions: .sessions} else {} end)
      + (if .requests != null then {requests: .requests} else {} end))]
    else
      ((if (.sessions | type) == "array" then .sessions else [.] end)
        | [.[] | (.startTime // $now | tostring | .[0:10]) as $day | (.messages // [])[] | select((.tokens | type) == "object") | {
            day: $day,
            model: (.model // "gemini"),
            input: (.tokens.input // 0),
            output: (.tokens.output // 0),
            cached: (.tokens.cached // 0),
            thoughts: (.tokens.thoughts // 0),
            total: (.tokens.total // ((.tokens.input // 0) + (.tokens.output // 0) + (.tokens.cached // 0) + (.tokens.thoughts // 0)))
          }]
        | group_by([.day, .model])
        | [.[] | {
            provider: "gemini",
            model: .[0].model,
            period: .[0].day,
            requests: length,
            tokens: {
              input: (([.[].input] | add) // 0),
              output: (([.[].output] | add) // 0),
              cache_read: (([.[].cached] | add) // 0),
              reasoning: (([.[].thoughts] | add) // 0),
              total: (([.[].total] | add) // 0)
            }
          }])
    end
  )
}`

const opencodeMapExpr = `{
  schema: "abacus.spend.v1",
  probe: "opencode",
  source: "opencode storage",
  host: $host,
  currency: "USD",
  collected_at: $now,
  ttl_seconds: 120,
  entries: (
    if (type == "object") and ((.daily | type) == "array") then
      [.daily[] | ({
        provider: (.provider // "opencode"),
        period: (.date // .period // "today"),
        tokens: {
          input: (.input // 0),
          output: (.output // 0),
          cache_read: (.cache_read // 0),
          cache_write: (.cache_write // 0),
          reasoning: (.reasoning // 0),
          total: (.total // ((.input // 0) + (.output // 0) + (.cache_read // 0) + (.cache_write // 0) + (.reasoning // 0)))
        }
      }
      + (if (.model // "") != "" then {model: .model} else {} end)
      + (if (.cost_usd // .cost) != null then {cost_usd: (.cost_usd // .cost)} else {} end)
      + (if .sessions != null then {sessions: .sessions} else {} end)
      + (if .requests != null then {requests: .requests} else {} end))]
    else
      ((if type == "array" then . else (.messages // []) end)
        | [.[] | select((.role == null or .role == "assistant") and ((.tokens | type) == "object" or .cost != null)) | {
            provider: (.providerID // .provider // "opencode"),
            model: (.modelID // .model // "unknown"),
            session: (.sessionID // ""),
            period: (if (.date // "") != "" then .date elif (.time.created | type) == "number" then ((.time.created / 1000) | floor | gmtime | strftime("%Y-%m-%d")) else ($now | .[0:10]) end),
            cost: .cost,
            input: (.tokens.input // 0),
            output: (.tokens.output // 0),
            cache_read: (.tokens.cache.read // .tokens.cache_read // 0),
            cache_write: (.tokens.cache.write // .tokens.cache_write // 0),
            reasoning: (.tokens.reasoning // 0)
          }]
        | group_by([.period, .provider, .model])
        | [.[] | ({
            provider: .[0].provider,
            model: .[0].model,
            period: .[0].period,
            requests: length,
            sessions: ([.[] | select(.session != "") | .session] | unique | length),
            tokens: {
              input: (([.[].input] | add) // 0),
              output: (([.[].output] | add) // 0),
              cache_read: (([.[].cache_read] | add) // 0),
              cache_write: (([.[].cache_write] | add) // 0),
              reasoning: (([.[].reasoning] | add) // 0),
              total: (([.[] | (.input + .output + .cache_read + .cache_write + .reasoning)] | add) // 0)
            }
          } + (([.[] | select(.cost != null) | .cost]) as $costs | if ($costs | length) > 0 then {cost_usd: ($costs | add)} else {} end))])
    end
  )
}`

const beadsSummaryMapExpr = `(if type == "array" then . else (.issues // .entries // []) end) as $all
| ($all | length) as $total
| ([$all[] | select((.status // "open") == "open")] | length) as $open
| ([$all[] | select(.status == "in_progress")] | length) as $inprog
| ([$all[] | select(.status == "blocked" or ((.blocked_by | type) == "array" and (.blocked_by | length) > 0))] | length) as $blocked
| ([$all[] | select(.status == "closed" or .status == "done")] | length) as $closed
| ([$all[] | select(.status != "closed" and .status != "done")] | sort_by([(.priority // 4), (.id // "")]) | .[0:8]) as $top
| {
  schema: "abacus.card.v1",
  id: "beads-summary",
  title: "Beads Queue",
  subtitle: ((($total - $closed) | tostring) + " active · " + ($total | tostring) + " total"),
  icon: "checklist",
  tone: (if $blocked > 0 then "warn" elif ($total - $closed) == 0 then "ok" else "info" end),
  probe: "beads-summary",
  source: "bd list --json",
  host: $host,
  collected_at: $now,
  ttl_seconds: 60,
  blocks: [
    {
      type: "section",
      title: "Overview",
      blocks: [
        {type: "stat", label: "Open", value: ($open | tostring), tone: "info"},
        {type: "stat", label: "In Progress", value: ($inprog | tostring), tone: "info"},
        {type: "stat", label: "Blocked", value: ($blocked | tostring), tone: (if $blocked > 0 then "warn" else "muted" end)},
        {type: "stat", label: "Closed", value: ($closed | tostring), tone: "ok"}
      ]
    },
    {
      type: "progress",
      label: "Completion",
      progress: $closed,
      max: (if $total > 0 then $total else 1 end),
      display: (($closed | tostring) + "/" + ($total | tostring))
    },
    {
      type: "table",
      title: "Top Active Issues",
      columns: [
        {key: "id", label: "ID", align: "left"},
        {key: "priority", label: "P", align: "center"},
        {key: "status", label: "Status", align: "left"},
        {key: "title", label: "Title", align: "left"}
      ],
      rows: [$top[] | [
        (.id // "-" | tostring),
        ("P" + ((.priority // 2) | tostring)),
        (.status // "open" | tostring),
        (.title // "(untitled)" | tostring)
      ]]
    }
  ],
  actions: [
    {kind: "refresh", label: "Refresh Beads", target: "beads-summary"}
  ]
}`

func builtinAdapterTemplates() []AdapterSpec {
	return []AdapterSpec{
		{
			Name:           "claude-code",
			Description:    "Claude Code local session and token/spend telemetry (abacus.spend.v1)",
			Provider:       "claude",
			Contract:       SchemaSpendV1,
			Source:         AdapterSourceBuiltinTemplate,
			Cmd:            []string{"ccusage", "daily", "--json"},
			Map:            claudeCodeMapExpr,
			TTLSeconds:     120,
			TimeoutSeconds: 10,
			RequiredBins:   []string{"jq"},
			EnvVars:        []string{"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_INPUT_FILE", "CLAUDE_CODE_PREFER_CCUSAGE"},
			Tags:           []string{"builtin", "template", "claude", "spend"},
		},
		{
			Name:           "gemini-cli",
			Description:    "Gemini CLI local chat session token usage telemetry (abacus.spend.v1)",
			Provider:       "gemini",
			Contract:       SchemaSpendV1,
			Source:         AdapterSourceBuiltinTemplate,
			Cmd:            []string{"rex-probe-gemini-cli"},
			Map:            geminiCLIMapExpr,
			TTLSeconds:     120,
			TimeoutSeconds: 10,
			RequiredBins:   []string{"jq"},
			EnvVars:        []string{"GEMINI_CLI_HOME", "GEMINI_CLI_INPUT_FILE"},
			Tags:           []string{"builtin", "template", "gemini", "spend"},
		},
		{
			Name:           "opencode",
			Description:    "OpenCode local message storage token & cost telemetry (abacus.spend.v1)",
			Provider:       "opencode",
			Contract:       SchemaSpendV1,
			Source:         AdapterSourceBuiltinTemplate,
			Cmd:            []string{"opencode", "stats", "--json"},
			Map:            opencodeMapExpr,
			TTLSeconds:     120,
			TimeoutSeconds: 10,
			RequiredBins:   []string{"jq"},
			EnvVars:        []string{"OPENCODE_DATA_DIR", "OPENCODE_INPUT_FILE", "OPENCODE_USE_CLI"},
			Tags:           []string{"builtin", "template", "opencode", "spend"},
		},
		{
			Name:           "beads-summary",
			Description:    "Beads issue tracker queue summary card via bd list --json (abacus.card.v1)",
			Provider:       "beads",
			Contract:       SchemaCardV1,
			Source:         AdapterSourceBuiltinTemplate,
			Cmd:            []string{"bd", "list", "--json"},
			Map:            beadsSummaryMapExpr,
			TTLSeconds:     60,
			TimeoutSeconds: 10,
			RequiredBins:   []string{"bd", "jq"},
			EnvVars:        []string{"BEADS_DIR", "BEADS_INPUT_FILE", "BEADS_MAX_ROWS"},
			Tags:           []string{"builtin", "template", "beads", "card"},
		},
	}
}
