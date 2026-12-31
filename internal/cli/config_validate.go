package cli

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// ValidationSeverity ranks a semantic config issue.
type ValidationSeverity string

const (
	SeverityError   ValidationSeverity = "error"
	SeverityWarning ValidationSeverity = "warning"
	SeverityHint    ValidationSeverity = "hint"
)

// ValidationIssue is one structured diagnostic from
// ValidateDeclarativeConfigSemantic: a stable rule code, the config path,
// what is wrong, and what to do about it.
type ValidationIssue struct {
	Severity   ValidationSeverity `json:"severity"`
	Code       string             `json:"code"`
	Path       string             `json:"path"`
	Message    string             `json:"message"`
	Suggestion string             `json:"suggestion,omitempty"`
}

// ValidateDeclarativeConfigSemantic runs checks beyond core's structural
// validation: duplicate names (case-insensitive, whitespace-trimmed), TTL
// bounds, SSRF-risky URLs, overlapping hub peers, inline secrets, and hub
// mode consistency. It never fails; callers decide which severities block.
func ValidateDeclarativeConfigSemantic(cfg core.DeclarativeConfig, getenv func(string) string) []ValidationIssue {
	var issues []ValidationIssue
	add := func(sev ValidationSeverity, code, path, msg, suggestion string) {
		issues = append(issues, ValidationIssue{Severity: sev, Code: code, Path: path, Message: msg, Suggestion: suggestion})
	}

	if cfg.Version == 0 {
		add(SeverityHint, "schema-version", "version",
			"version is unset; older config.json / rex-probes setups predate the TOML schema",
			"set version = 1 (the only supported schema version)")
	} else if cfg.Version != core.CurrentDeclarativeConfigVersion {
		add(SeverityError, "schema-version", "version",
			fmt.Sprintf("unsupported schema version %d", cfg.Version),
			fmt.Sprintf("use version = %d", core.CurrentDeclarativeConfigVersion))
	}

	checkDuplicates := func(kind string, names []string) {
		seen := make(map[string]string, len(names))
		for i, name := range names {
			key := strings.ToLower(strings.TrimSpace(name))
			if key == "" {
				continue
			}
			if first, dup := seen[key]; dup {
				add(SeverityError, "duplicate-name", fmt.Sprintf("%s[%d].name", kind, i),
					fmt.Sprintf("duplicate %s name %q (first at index %s); names match case-insensitively", kind, name, first),
					"rename one of them so each name is unique")
			} else {
				seen[key] = strconv.Itoa(i)
			}
		}
	}
	probeNames := make([]string, len(cfg.Probes))
	for i, p := range cfg.Probes {
		probeNames[i] = p.Name
	}
	checkDuplicates("probes", probeNames)
	hostNames := make([]string, len(cfg.Hub.Hosts))
	for i, h := range cfg.Hub.Hosts {
		hostNames[i] = h.Name
	}
	checkDuplicates("hub.hosts", hostNames)
	localNames := make([]string, len(cfg.Tasks.LocalTasks))
	for i, lt := range cfg.Tasks.LocalTasks {
		localNames[i] = lt.Name
	}
	checkDuplicates("tasks.localtasks", localNames)
	ghNames := make([]string, len(cfg.Tasks.GitHub))
	for i, g := range cfg.Tasks.GitHub {
		if strings.TrimSpace(g.Name) != "" {
			ghNames[i] = g.Name
		} else {
			ghNames[i] = g.Repo // unnamed sources collide on their repo
		}
	}
	checkDuplicates("tasks.github", ghNames)
	beadsNames := make([]string, len(cfg.Tasks.Beads))
	for i, b := range cfg.Tasks.Beads {
		beadsNames[i] = b.Name
	}
	checkDuplicates("tasks.beads", beadsNames)

	for i, p := range cfg.Probes {
		path := fmt.Sprintf("probes[%d]", i)
		if p.TTLSeconds > 86400 {
			add(SeverityError, "ttl-bounds", path+".ttl", fmt.Sprintf("ttl %ds exceeds the 24h maximum", p.TTLSeconds), "set ttl to at most 86400 seconds")
		} else if p.TTLSeconds > 3600 {
			add(SeverityWarning, "ttl-bounds", path+".ttl", fmt.Sprintf("ttl %ds is long; cached probe data may go stale", p.TTLSeconds), "consider a ttl of at most 3600 seconds")
		}
		if raw := strings.TrimSpace(p.URL); raw != "" {
			if msg := checkConfigURL(raw); msg != "" {
				add(SeverityError, "probe-url", path+".url", msg, "use an http(s) URL with a real host and no embedded credentials")
			}
		}
		for _, arg := range p.Cmd {
			if looksLikeInlineSecret(arg) {
				add(SeverityWarning, "inline-secret", path+".cmd", "probe command embeds a literal token; secrets belong in environment variables", "pass the token via an env var and reference it by name")
				break
			}
		}
	}

	// Env-var references that are unset at validate time: the config is
	// structurally fine, but the hub/probe will run unauthenticated.
	if getenv != nil {
		checkEnv := func(path, envName string) {
			if strings.TrimSpace(envName) != "" && strings.TrimSpace(getenv(envName)) == "" {
				add(SeverityWarning, "unset-env", path,
					fmt.Sprintf("%s references unset env %s", path, envName),
					"export "+envName+"=... before running")
			}
		}
		checkEnv("hub.token_env", cfg.Hub.TokenEnv)
		for i, h := range cfg.Hub.Hosts {
			checkEnv(fmt.Sprintf("hub.hosts[%d].bearer_token_env", i), h.BearerTokenEnv)
		}
		for i, p := range cfg.Probes {
			checkEnv(fmt.Sprintf("probes[%d].bearer_token_env", i), p.BearerTokenEnv)
		}
		for i, g := range cfg.Tasks.GitHub {
			checkEnv(fmt.Sprintf("tasks.github[%d].token_env", i), g.TokenEnv)
		}
	}

	// Hub peers: canonical endpoint overlap and self-reference via listen.
	seenEndpoints := make(map[string]string)
	for i, h := range cfg.Hub.Hosts {
		path := fmt.Sprintf("hub.hosts[%d]", i)
		if raw := strings.TrimSpace(h.URL); raw != "" {
			if msg := checkConfigURL(raw); msg != "" {
				add(SeverityError, "host-url", path+".url", msg, "use an http(s) URL with a real host and no embedded credentials")
			}
			if key, ok := canonicalEndpoint(raw); ok {
				if first, dup := seenEndpoints[key]; dup {
					add(SeverityError, "host-overlap", path+".url",
						fmt.Sprintf("host %q duplicates the endpoint of %s (canonical %s)", h.Name, first, key),
						"remove one entry or give the hosts distinct endpoints")
				} else {
					seenEndpoints[key] = fmt.Sprintf("hub.hosts[%d] (%s)", i, h.Name)
				}
			}
			if listenOverlapsHost(cfg.Hub.Listen, raw) {
				add(SeverityError, "host-overlap", path+".url",
					fmt.Sprintf("host %q points at this hub's own listen address %s", h.Name, strings.TrimSpace(cfg.Hub.Listen)),
					"remove the self-reference or change hub.listen")
			}
		}
	}

	switch strings.ToLower(strings.TrimSpace(cfg.Hub.Mode)) {
	case "hub":
		if len(cfg.Hub.Hosts) == 0 && strings.TrimSpace(cfg.Hub.Listen) == "" {
			add(SeverityHint, "hub-mode", "hub.mode", "hub mode with no hosts and no listen address does nothing", "add [[hub.hosts]] entries or set hub.listen")
		}
	case "client":
		if strings.TrimSpace(cfg.Hub.Listen) != "" {
			add(SeverityWarning, "hub-mode", "hub.listen", "client mode does not listen; hub.listen is ignored", "remove hub.listen or switch hub.mode to hub")
		}
	case "local":
		if len(cfg.Hub.Hosts) > 0 {
			add(SeverityWarning, "hub-mode", "hub.hosts", "local mode does not fan out to hosts; [[hub.hosts]] is ignored", "switch hub.mode to hub or remove the hosts")
		}
	case "":
		if len(cfg.Hub.Hosts) > 0 {
			add(SeverityHint, "hub-mode", "hub.mode", "hosts are declared but hub.mode is unset", "set hub.mode = \"hub\"")
		}
	}
	return issues
}

// checkConfigURL returns "" for a usable http(s) endpoint, else a problem.
func checkConfigURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "invalid URL: " + err.Error()
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Sprintf("scheme must be http or https, got %q", u.Scheme)
	}
	if u.User != nil {
		return "must not embed credentials (userinfo)"
	}
	if u.Hostname() == "" {
		return "missing host"
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return fmt.Sprintf("invalid port %q", port)
		}
	}
	// SSRF-risky targets, as in validatePairingEndpoint: a hub fetching a
	// loopback/unspecified/link-local URL reaches itself (or the cloud
	// metadata service), not a peer. Shorthand numeric IPv4 forms
	// (127.1, 2130706433, 0x7f000001) parse as loopback too.
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip := parsePairingIP(host); ip != nil {
		switch {
		case ip.IsUnspecified():
			return "host must not be the unspecified address (0.0.0.0 or ::)"
		case ip.IsLoopback():
			return "host must not be loopback: it resolves to this machine, not a peer"
		case ip.IsLinkLocalUnicast() && ip.To4() != nil:
			return "host must not be link-local (169.254.0.0/16, including the cloud metadata address)"
		}
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "host must not be localhost: it resolves to this machine, not a peer"
	}
	return ""
}

// listenOverlapsHost reports whether a hub.listen address and a host URL
// can be the same socket: same port, and either the same host, both
// loopback, or a wildcard listen (:8443, 0.0.0.0:8443, [::]:8443) facing a
// local host (loopback, unspecified, or localhost). A wildcard listen
// binds every interface, so a loopback peer on the same port is the hub
// itself even though the canonical host strings differ.
func listenOverlapsHost(listen, rawURL string) bool {
	listenHost, listenPort, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil || listenPort == "" {
		return false
	}
	if i := strings.IndexByte(listenHost, '%'); i >= 0 {
		listenHost = listenHost[:i]
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	hostPort := u.Port()
	if hostPort == "" {
		if strings.EqualFold(u.Scheme, "https") {
			hostPort = "443"
		} else {
			hostPort = "80"
		}
	}
	if listenPort != hostPort {
		return false
	}
	listenHost = strings.TrimSuffix(strings.ToLower(listenHost), ".")
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if listenHost == "" || listenHost == "0.0.0.0" || listenHost == "::" {
		return isLocalHostName(host)
	}
	if listenHost == host {
		return true
	}
	if ip := parsePairingIP(listenHost); ip != nil && ip.IsLoopback() {
		if other := parsePairingIP(host); other != nil && other.IsLoopback() {
			return true
		}
	}
	return false
}

func isLocalHostName(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := parsePairingIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return false
}

// canonicalEndpoint normalizes scheme://host:port (lowercase, default port
// filled in, trailing dot stripped) so equivalent endpoints compare equal.
func canonicalEndpoint(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "" {
		scheme = "http"
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return scheme + "://" + net.JoinHostPort(host, port), true
}

func looksLikeInlineSecret(s string) bool {
	for _, prefix := range []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"} {
		if strings.Contains(s, prefix) {
			return true
		}
	}
	return false
}
