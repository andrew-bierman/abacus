package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/andrew-bierman/abacus/internal/brand"
)

const (
	maxDeclarativeConfigBytes       = 1 << 20 // 1 MiB
	CurrentDeclarativeConfigVersion = 1
)

var (
	envVarNameRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	validContracts = map[string]bool{
		"abacus.quota.v1": true,
		"abacus.spend.v1": true,
		"abacus.tasks.v1": true,
		"abacus.card.v1":  true,
	}
	validLocalTaskKinds = map[string]bool{
		"":         true,
		"auto":     true,
		"tickets":  true,
		"json":     true,
		"jsonl":    true,
		"markdown": true,
	}
	validHubModes = map[string]bool{
		"":       true,
		"local":  true,
		"hub":    true,
		"client": true,
	}
)

// DeclarativeConfig is Abacus's dotfile-friendly TOML configuration (~/.config/abacus/config.toml).
// Secrets are never stored inline; authentication references environment variable names only.
type DeclarativeConfig struct {
	Version int                    `json:"version"`
	Tasks   TasksDeclarativeConfig `json:"tasks"`
	Hub     HubConfig              `json:"hub"`
	Probes  []ProbeConfig          `json:"probes,omitempty"`
}

// TasksDeclarativeConfig declares task sources without requiring external daemons.
type TasksDeclarativeConfig struct {
	LocalTasks []LocalTaskSourceConfig  `json:"localtasks,omitempty"`
	GitHub     []GitHubTaskSourceConfig `json:"github,omitempty"`
	Beads      []BeadsSourceConfig      `json:"beads,omitempty"`
}

// LocalTaskSourceConfig configures a local tk/JSON/JSONL/Markdown task folder or file.
type LocalTaskSourceConfig struct {
	Name string `json:"name,omitempty"`
	Path string `json:"path"`
	Kind string `json:"kind,omitempty"`
}

// GitHubTaskSourceConfig configures a GitHub Issues / Projects v2 task source over HTTPS.
type GitHubTaskSourceConfig struct {
	Name          string `json:"name,omitempty"`
	Repo          string `json:"repo"`
	ProjectNumber int    `json:"project_number,omitempty"`
	TokenEnv      string `json:"token_env,omitempty"`
	IncludeClosed bool   `json:"include_closed,omitempty"`
}

// BeadsSourceConfig configures a Beads tracker path.
type BeadsSourceConfig struct {
	Name string `json:"name,omitempty"`
	Path string `json:"path"`
}

// HubConfig configures hub/host fan-out across local and remote Abacus/probe hosts.
type HubConfig struct {
	Mode     string       `json:"mode,omitempty"`
	Listen   string       `json:"listen,omitempty"`
	TokenEnv string       `json:"token_env,omitempty"`
	Hosts    []HostConfig `json:"hosts,omitempty"`
}

// HostConfig declares one remote host endpoint for hub fan-out.
type HostConfig struct {
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	BearerTokenEnv string   `json:"bearer_token_env,omitempty"`
	Labels         []string `json:"labels,omitempty"`
}

// ProbeConfig declares an abacus.quota.v1 / abacus.spend.v1 probe source.
type ProbeConfig struct {
	Name           string   `json:"name"`
	Preset         string   `json:"preset,omitempty"`
	Contract       string   `json:"contract,omitempty"`
	URL            string   `json:"url,omitempty"`
	Cmd            []string `json:"cmd,omitempty"`
	Map            string   `json:"map,omitempty"`
	TTLSeconds     int      `json:"ttl,omitempty"`
	BearerTokenEnv string   `json:"bearer_token_env,omitempty"`
}

// DefaultDeclarativeConfigPath returns $XDG_CONFIG_HOME/abacus/config.toml or ~/.config/abacus/config.toml.
func DefaultDeclarativeConfigPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, brand.Name, "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("cannot resolve home directory for config.toml")
	}
	return filepath.Join(home, ".config", brand.Name, "config.toml"), nil
}

// LoadDeclarativeConfig reads, parses, and validates a declarative TOML config file.
func LoadDeclarativeConfig(path string) (DeclarativeConfig, error) {
	if strings.TrimSpace(path) == "" {
		return DeclarativeConfig{}, errors.New("config path is required")
	}
	f, err := os.Open(path)
	if err != nil {
		return DeclarativeConfig{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return DeclarativeConfig{}, err
	}
	if fi.Size() > maxDeclarativeConfigBytes {
		return DeclarativeConfig{}, fmt.Errorf("config.toml exceeds %d bytes", maxDeclarativeConfigBytes)
	}
	capHint := 512
	if sz := fi.Size(); sz > 0 {
		capHint = int(sz) + 1
	}
	data := make([]byte, 0, capHint)
	r := io.LimitReader(f, maxDeclarativeConfigBytes+1)
	for {
		if len(data) == cap(data) {
			if int64(len(data)) > maxDeclarativeConfigBytes {
				return DeclarativeConfig{}, fmt.Errorf("config.toml exceeds %d bytes", maxDeclarativeConfigBytes)
			}
			nextCap := cap(data) * 2
			if nextCap > maxDeclarativeConfigBytes+1 {
				nextCap = maxDeclarativeConfigBytes + 1
			}
			grown := make([]byte, len(data), nextCap)
			copy(grown, data)
			data = grown
		}
		n, rerr := r.Read(data[len(data):cap(data)])
		data = data[:len(data)+n]
		if int64(len(data)) > maxDeclarativeConfigBytes {
			return DeclarativeConfig{}, fmt.Errorf("config.toml exceeds %d bytes", maxDeclarativeConfigBytes)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return DeclarativeConfig{}, rerr
		}
	}
	cfg, err := ParseDeclarativeTOML(data)
	if err != nil {
		return DeclarativeConfig{}, err
	}
	if err := cfg.Validate(); err != nil {
		return DeclarativeConfig{}, err
	}
	return cfg, nil
}

// DeclarativeConfigExample returns a dotfile-friendly commented config.toml template
// containing only env var references (never raw secrets).
func DeclarativeConfigExample() string {
	return `# Abacus declarative configuration (~/.config/abacus/config.toml)
# Never store raw tokens here; reference environment variables instead.

version = 1

[hub]
mode = "local" # "local", "hub", or "client"

[[hub.hosts]]
name = "macmini"
url = "https://macmini.tailnet.ts.net:8443"
bearer_token_env = "ABACUS_HOST_TOKEN"

[[tasks.localtasks]]
name = "project-tickets"
path = "~/Code/my-project/.tickets"
kind = "tickets" # "auto", "tickets", "json", "jsonl", "markdown"

[[tasks.github]]
name = "upstream"
repo = "owner/repo"
project_number = 1
token_env = "GITHUB_TOKEN"

[[probes]]
name = "claude-quota"
preset = "claude"
contract = "abacus.quota.v1"
url = "https://probes.tailnet.ts.net/quota.json"
bearer_token_env = "ABACUS_PROBE_TOKEN"
ttl = 60
`
}

// Validate checks schema version and every declared source, host, and probe for structural and security invariants.
func (c DeclarativeConfig) Validate() error {
	if c.Version == 0 {
		return fmt.Errorf("version is required (expected version = %d)", CurrentDeclarativeConfigVersion)
	}
	if c.Version != CurrentDeclarativeConfigVersion {
		return fmt.Errorf("unsupported config version %d (expected %d)", c.Version, CurrentDeclarativeConfigVersion)
	}

	for i, lt := range c.Tasks.LocalTasks {
		if strings.TrimSpace(lt.Path) == "" {
			return fmt.Errorf("tasks.localtasks[%d]: path is required", i)
		}
		if Sanitize(lt.Path) != lt.Path {
			return fmt.Errorf("tasks.localtasks[%d]: path contains invalid control characters", i)
		}
		if !filepath.IsAbs(lt.Path) && !strings.HasPrefix(lt.Path, "~/") {
			return fmt.Errorf("tasks.localtasks[%d]: path %q must be absolute or start with ~/", i, lt.Path)
		}
		if !validLocalTaskKinds[strings.ToLower(strings.TrimSpace(lt.Kind))] {
			return fmt.Errorf("tasks.localtasks[%d]: unsupported kind %q", i, lt.Kind)
		}
	}

	for i, gh := range c.Tasks.GitHub {
		if !isValidGitHubRepoSlug(strings.TrimSpace(gh.Repo)) {
			return fmt.Errorf("tasks.github[%d]: repo %q must be owner/name", i, gh.Repo)
		}
		if gh.ProjectNumber < 0 {
			return fmt.Errorf("tasks.github[%d]: project_number must be >= 0", i)
		}
		if err := validateEnvVarName(fmt.Sprintf("tasks.github[%d].token_env", i), gh.TokenEnv); err != nil {
			return err
		}
	}

	for i, b := range c.Tasks.Beads {
		if strings.TrimSpace(b.Path) == "" {
			return fmt.Errorf("tasks.beads[%d]: path is required", i)
		}
		if !filepath.IsAbs(b.Path) && !strings.HasPrefix(b.Path, "~/") {
			return fmt.Errorf("tasks.beads[%d]: path %q must be absolute or start with ~/", i, b.Path)
		}
	}

	if !validHubModes[strings.ToLower(strings.TrimSpace(c.Hub.Mode))] {
		return fmt.Errorf("hub.mode %q must be local, hub, or client", c.Hub.Mode)
	}
	if err := validateEnvVarName("hub.token_env", c.Hub.TokenEnv); err != nil {
		return err
	}

	hostNames := make(map[string]struct{}, len(c.Hub.Hosts))
	for i, h := range c.Hub.Hosts {
		name := strings.TrimSpace(h.Name)
		if name == "" {
			return fmt.Errorf("hub.hosts[%d]: name is required", i)
		}
		if _, dup := hostNames[name]; dup {
			return fmt.Errorf("hub.hosts[%d]: duplicate host name %q", i, name)
		}
		hostNames[name] = struct{}{}
		if err := validateHTTPURL(h.URL); err != nil {
			return fmt.Errorf("hub.hosts[%d] (%s): %w", i, name, err)
		}
		if err := validateEnvVarName(fmt.Sprintf("hub.hosts[%d] (%s).bearer_token_env", i, name), h.BearerTokenEnv); err != nil {
			return err
		}
	}

	probeNames := make(map[string]struct{}, len(c.Probes))
	for i, p := range c.Probes {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return fmt.Errorf("probes[%d]: name is required", i)
		}
		if _, dup := probeNames[name]; dup {
			return fmt.Errorf("probes[%d]: duplicate probe name %q", i, name)
		}
		probeNames[name] = struct{}{}
		if p.Contract != "" && !validContracts[p.Contract] {
			return fmt.Errorf("probes[%d] (%s): unsupported contract %q", i, name, p.Contract)
		}
		if p.Contract == "" && strings.TrimSpace(p.Preset) == "" {
			return fmt.Errorf("probes[%d] (%s): contract or preset is required", i, name)
		}
		hasURL := strings.TrimSpace(p.URL) != ""
		hasCmd := len(p.Cmd) > 0
		hasPreset := strings.TrimSpace(p.Preset) != ""
		if !hasURL && !hasCmd && !hasPreset {
			return fmt.Errorf("probes[%d] (%s): url, cmd, or preset is required", i, name)
		}
		if hasURL {
			if err := validateHTTPURL(p.URL); err != nil {
				return fmt.Errorf("probes[%d] (%s): %w", i, name, err)
			}
		}
		if p.TTLSeconds < 0 {
			return fmt.Errorf("probes[%d] (%s): ttl must be >= 0", i, name)
		}
		if err := validateEnvVarName(fmt.Sprintf("probes[%d] (%s).bearer_token_env", i, name), p.BearerTokenEnv); err != nil {
			return err
		}
	}

	return nil
}

var rawTokenPrefixes = [...]string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}

func hasPrefixFoldASCII(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func isValidEnvVarName(val string) bool {
	if len(val) == 0 {
		return false
	}
	c0 := val[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(val); i++ {
		c := val[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func isValidGitHubRepoSlug(s string) bool {
	slash := strings.IndexByte(s, '/')
	if slash <= 0 || slash == len(s)-1 {
		return false
	}
	isSegChar := func(c byte) bool {
		return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-'
	}
	for i := 0; i < slash; i++ {
		if !isSegChar(s[i]) {
			return false
		}
	}
	for i := slash + 1; i < len(s); i++ {
		if !isSegChar(s[i]) {
			return false
		}
	}
	return true
}

func validateEnvVarName(field, val string) error {
	if val == "" {
		return nil
	}
	for _, prefix := range rawTokenPrefixes {
		if hasPrefixFoldASCII(val, prefix) {
			return fmt.Errorf("%s %q must be an environment variable name (never a raw token)", field, val)
		}
	}
	if !isValidEnvVarName(val) {
		return fmt.Errorf("%s %q must be an environment variable name (never a raw token)", field, val)
	}
	return nil
}

func validateHTTPURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("unsupported url scheme %q (expected http or https)", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("url missing host")
	}
	return nil
}

// ParseDeclarativeTOML parses Abacus's TOML configuration subset into DeclarativeConfig.
func ParseDeclarativeTOML(data []byte) (DeclarativeConfig, error) {
	var cfg DeclarativeConfig
	section := ""
	text := string(data)
	if bytes.IndexByte(data, '\r') >= 0 {
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	}

	lineNum := 0
	rest := text
	for {
		rawLine, after, hasNL := strings.Cut(rest, "\n")
		lineNum++
		line := strings.TrimSpace(stripTOMLComment(rawLine))
		if line != "" {
			if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
				name := strings.TrimSpace(line[2 : len(line)-2])
				switch name {
				case "tasks.localtasks":
					cfg.Tasks.LocalTasks = append(cfg.Tasks.LocalTasks, LocalTaskSourceConfig{})
				case "tasks.github":
					cfg.Tasks.GitHub = append(cfg.Tasks.GitHub, GitHubTaskSourceConfig{})
				case "tasks.beads":
					cfg.Tasks.Beads = append(cfg.Tasks.Beads, BeadsSourceConfig{})
				case "hub.hosts", "hosts":
					name = "hub.hosts"
					cfg.Hub.Hosts = append(cfg.Hub.Hosts, HostConfig{})
				case "probes":
					cfg.Probes = append(cfg.Probes, ProbeConfig{})
				default:
					return DeclarativeConfig{}, fmt.Errorf("line %d: unknown array table [[%s]]", lineNum, name)
				}
				section = name
			} else if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				name := strings.TrimSpace(line[1 : len(line)-1])
				switch name {
				case "tasks", "hub":
					section = name
				default:
					return DeclarativeConfig{}, fmt.Errorf("line %d: unknown section [%s]", lineNum, name)
				}
			} else {
				eq := strings.IndexByte(line, '=')
				if eq <= 0 {
					return DeclarativeConfig{}, fmt.Errorf("line %d: expected key = value", lineNum)
				}
				key := strings.TrimSpace(line[:eq])
				valRaw := strings.TrimSpace(line[eq+1:])
				if err := assignTOMLKey(&cfg, section, key, valRaw); err != nil {
					return DeclarativeConfig{}, fmt.Errorf("line %d: %w", lineNum, err)
				}
			}
		}
		if !hasNL {
			break
		}
		rest = after
	}

	return cfg, nil
}

func assignTOMLKey(cfg *DeclarativeConfig, section, key, valRaw string) error {
	switch section {
	case "":
		switch key {
		case "version", "schema_version":
			n, err := strconv.Atoi(valRaw)
			if err != nil {
				return fmt.Errorf("%s must be an integer: %w", key, err)
			}
			cfg.Version = n
		default:
			return fmt.Errorf("key %q must appear under a section", key)
		}
	case "hub":
		s, err := parseTOMLString(valRaw)
		if err != nil {
			return fmt.Errorf("hub.%s: %w", key, err)
		}
		switch key {
		case "mode":
			cfg.Hub.Mode = s
		case "listen":
			cfg.Hub.Listen = s
		case "token_env":
			cfg.Hub.TokenEnv = s
		default:
			return fmt.Errorf("unknown key hub.%s", key)
		}
	case "hub.hosts":
		h := &cfg.Hub.Hosts[len(cfg.Hub.Hosts)-1]
		switch key {
		case "name":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			h.Name = s
		case "url":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			h.URL = s
		case "bearer_token_env":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			h.BearerTokenEnv = s
		case "labels":
			arr, err := parseTOMLStringArray(valRaw)
			if err != nil {
				return err
			}
			h.Labels = arr
		default:
			return fmt.Errorf("unknown key hub.hosts.%s", key)
		}
	case "tasks.localtasks":
		lt := &cfg.Tasks.LocalTasks[len(cfg.Tasks.LocalTasks)-1]
		s, err := parseTOMLString(valRaw)
		if err != nil {
			return err
		}
		switch key {
		case "name":
			lt.Name = s
		case "path":
			lt.Path = s
		case "kind":
			lt.Kind = s
		default:
			return fmt.Errorf("unknown key tasks.localtasks.%s", key)
		}
	case "tasks.github":
		gh := &cfg.Tasks.GitHub[len(cfg.Tasks.GitHub)-1]
		switch key {
		case "name":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			gh.Name = s
		case "repo":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			gh.Repo = s
		case "token_env":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			gh.TokenEnv = s
		case "project_number":
			n, err := strconv.Atoi(valRaw)
			if err != nil {
				return fmt.Errorf("project_number must be an integer: %w", err)
			}
			gh.ProjectNumber = n
		case "include_closed":
			b, err := strconv.ParseBool(valRaw)
			if err != nil {
				return fmt.Errorf("include_closed must be a boolean: %w", err)
			}
			gh.IncludeClosed = b
		default:
			return fmt.Errorf("unknown key tasks.github.%s", key)
		}
	case "tasks.beads":
		b := &cfg.Tasks.Beads[len(cfg.Tasks.Beads)-1]
		s, err := parseTOMLString(valRaw)
		if err != nil {
			return err
		}
		switch key {
		case "name":
			b.Name = s
		case "path":
			b.Path = s
		default:
			return fmt.Errorf("unknown key tasks.beads.%s", key)
		}
	case "probes":
		p := &cfg.Probes[len(cfg.Probes)-1]
		switch key {
		case "name":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			p.Name = s
		case "preset":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			p.Preset = s
		case "contract":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			p.Contract = s
		case "url":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			p.URL = s
		case "map":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			p.Map = s
		case "bearer_token_env":
			s, err := parseTOMLString(valRaw)
			if err != nil {
				return err
			}
			p.BearerTokenEnv = s
		case "cmd":
			arr, err := parseTOMLStringArray(valRaw)
			if err != nil {
				return err
			}
			p.Cmd = arr
		case "ttl", "ttl_seconds":
			n, err := strconv.Atoi(valRaw)
			if err != nil {
				return fmt.Errorf("%s must be an integer: %w", key, err)
			}
			p.TTLSeconds = n
		default:
			return fmt.Errorf("unknown key probes.%s", key)
		}
	default:
		return fmt.Errorf("key %q must appear under a section", key)
	}
	return nil
}

func stripTOMLComment(line string) string {
	if strings.IndexByte(line, '#') < 0 {
		return line
	}
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && inDouble {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '#' && !inSingle && !inDouble {
			return line[:i]
		}
	}
	return line
}

func parseTOMLString(raw string) (string, error) {
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		s, err := strconv.Unquote(raw)
		if err != nil {
			return "", fmt.Errorf("invalid string literal: %w", err)
		}
		return s, nil
	}
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return raw[1 : len(raw)-1], nil
	}
	return "", fmt.Errorf("expected quoted string, got %q", raw)
}

func parseTOMLStringArray(raw string) ([]string, error) {
	if !strings.HasPrefix(raw, "[") || !strings.HasSuffix(raw, "]") {
		return nil, fmt.Errorf("expected string array [...], got %q", raw)
	}
	inner := strings.TrimSpace(raw[1 : len(raw)-1])
	if inner == "" {
		return nil, nil
	}
	var out []string
	start := 0
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && inDouble {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == ',' && !inSingle && !inDouble {
			item := strings.TrimSpace(inner[start:i])
			if item != "" {
				s, err := parseTOMLString(item)
				if err != nil {
					return nil, err
				}
				out = append(out, s)
			}
			start = i + 1
		}
	}
	if tail := strings.TrimSpace(inner[start:]); tail != "" {
		s, err := parseTOMLString(tail)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}
