// Package github implements a pure-Go HTTPS GitHub Issues and Projects v2 task
// provider for Abacus. Public repositories work out of the box with zero auth
// via the GitHub REST API; setting Token enables private repositories, higher
// rate limits, and GitHub Projects v2 GraphQL boards.
package github

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the public GitHub REST/GraphQL API origin.
	DefaultBaseURL = "https://api.github.com"

	defaultState          = "all"
	defaultMaxPages       = 5
	maxAllowedPages       = 20
	defaultPerPage        = 100
	defaultHTTPTimeout    = 15 * time.Second
	maxResponseBytes      = 16 << 20 // 16 MiB cap per API response
	maxCachedETagEntries  = 128
	apiVersionHeader      = "2022-11-28"
	userAgentHeader       = "abacus-github-provider"
	recentTasksSummaryCap = 20
)

var slugSegmentRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

// Config configures a GitHub Issues or Projects v2 provider.
type Config struct {
	// Owner is the GitHub user or organization login (required).
	Owner string
	// Repo is the repository name. Required for REST Issues mode; optional when
	// ProjectNumber > 0 (Projects v2 can span multiple repositories).
	Repo string
	// ProjectNumber, when > 0, selects GitHub Projects v2 GraphQL mode instead of
	// REST repository issues. Requires Token because GitHub's GraphQL API requires auth.
	ProjectNumber int
	// Token is an optional GitHub PAT / fine-grained token. When empty, REST Issues
	// mode makes unauthenticated HTTPS requests for public repositories.
	Token string
	// BaseURL overrides DefaultBaseURL (for GitHub Enterprise or httptest servers).
	// Non-loopback endpoints must use https unless AllowInsecureHTTP is true.
	BaseURL string
	// AllowInsecureHTTP permits plain http:// against non-loopback BaseURL hosts
	// (intended only for controlled local proxies/tests).
	AllowInsecureHTTP bool
	// State filters REST issues: "open", "closed", or "all" (default "all").
	State string
	// MaxPages bounds API pagination (default 5, capped at 20).
	MaxPages int
	// HTTPClient overrides the default timeout-bounded HTTP client.
	HTTPClient *http.Client
	// Now overrides time.Now for deterministic tests.
	Now func() time.Time
}

// ParseRepoSlug parses "owner/repo", "https://github.com/owner/repo[.git]", or
// "git@github.com:owner/repo[.git]" into validated owner and repo segments.
func ParseRepoSlug(raw string) (owner, repo string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", errors.New("empty GitHub repository slug")
	}

	if strings.HasPrefix(s, "git@github.com:") {
		s = strings.TrimPrefix(s, "git@github.com:")
	} else if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		u, parseErr := url.Parse(s)
		if parseErr != nil {
			return "", "", fmt.Errorf("invalid GitHub URL %q: %w", raw, parseErr)
		}
		if !strings.EqualFold(u.Hostname(), "github.com") {
			return "", "", fmt.Errorf("expected github.com URL, got host %q", u.Hostname())
		}
		s = strings.TrimPrefix(u.Path, "/")
	}

	s = strings.TrimSuffix(strings.Trim(s, "/"), ".git")
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("expected owner/repo, got %q", raw)
	}
	owner, repo = parts[0], parts[1]
	if err := validateSegment("owner", owner); err != nil {
		return "", "", err
	}
	if err := validateSegment("repo", repo); err != nil {
		return "", "", err
	}
	return owner, repo, nil
}

func validateSegment(field, value string) error {
	if value == "" || value == "." || value == ".." || strings.Contains(value, "..") || !slugSegmentRE.MatchString(value) {
		return fmt.Errorf("invalid GitHub %s %q", field, value)
	}
	return nil
}

func validateBaseURL(raw string, allowInsecure bool) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		raw = DefaultBaseURL
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil {
		return nil, fmt.Errorf("invalid GitHub base URL: %w", err)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("invalid GitHub base URL %q: missing host", raw)
	}
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		if allowInsecure || isLoopbackHost(u.Hostname()) {
			return u, nil
		}
		return nil, fmt.Errorf("GitHub base URL %q must use https (got http for non-loopback host)", raw)
	default:
		return nil, fmt.Errorf("unsupported GitHub base URL scheme %q", u.Scheme)
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func defaultClient(base *url.URL) *http.Client {
	return &http.Client{
		Timeout: defaultHTTPTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			// Never forward Authorization to a different origin on redirect.
			if !sameOrigin(req.URL, base) {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}
