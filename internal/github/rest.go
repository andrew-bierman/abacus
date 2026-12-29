package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

type restLabel struct {
	Name string `json:"name"`
}

type restUser struct {
	Login string `json:"login"`
}

type restIssueType struct {
	Name string `json:"name"`
}

type restIssue struct {
	Number      int            `json:"number"`
	Title       string         `json:"title"`
	Body        string         `json:"body"`
	State       string         `json:"state"`
	StateReason string         `json:"state_reason"`
	Assignee    *restUser      `json:"assignee"`
	Assignees   []restUser     `json:"assignees"`
	Labels      []restLabel    `json:"labels"`
	Type        *restIssueType `json:"type"`
	Comments    int            `json:"comments"`
	CreatedAt   string         `json:"created_at"`
	UpdatedAt   string         `json:"updated_at"`
	ClosedAt    string         `json:"closed_at"`
	PullRequest *struct{}      `json:"pull_request"`
}

func (p *Provider) snapshotRest(ctx context.Context) (core.TaskSnapshot, error) {
	q := url.Values{}
	q.Set("state", p.state)
	q.Set("per_page", strconv.Itoa(defaultPerPage))
	q.Set("sort", "updated")
	q.Set("direction", "desc")
	nextURL := fmt.Sprintf("%s/repos/%s/%s/issues?%s", p.baseURL.String(), url.PathEscape(p.owner), url.PathEscape(p.repo), q.Encode())

	var issues []core.TaskIssue
	var warnings []string
	for page := 1; page <= p.maxPages && nextURL != ""; page++ {
		body, headers, err := p.doGET(ctx, nextURL, "")
		if err != nil {
			return core.TaskSnapshot{}, err
		}
		var pageItems []restIssue
		if err := json.Unmarshal(body, &pageItems); err != nil {
			return core.TaskSnapshot{}, fmt.Errorf("decode GitHub issues page %d: %w", page, err)
		}
		if issues == nil && len(pageItems) > 0 {
			issues = make([]core.TaskIssue, 0, len(pageItems))
		}
		for _, raw := range pageItems {
			if raw.PullRequest != nil {
				continue // GitHub's /issues endpoint includes pull requests.
			}
			issues = append(issues, mapRestIssue(raw, ""))
		}

		next := parseNextLink(headers.Get("Link"))
		if next != "" {
			parsedNext, err := p.baseURL.Parse(next)
			if err != nil || !sameOrigin(parsedNext, p.baseURL) {
				warnings = append(warnings, "stopped pagination: Link header pointed outside GitHub API origin")
				break
			}
			if page == p.maxPages {
				warnings = append(warnings, fmt.Sprintf("truncated after %d pages (%d issues loaded)", p.maxPages, len(issues)))
				break
			}
			nextURL = parsedNext.String()
		} else {
			nextURL = ""
		}
	}

	return core.TaskSnapshot{
		Issues:   issues,
		ReadAt:   p.now().UTC(),
		Tracker:  p.TrackerName(),
		Root:     p.Root(),
		Warnings: warnings,
	}, nil
}

func (p *Provider) readRestTask(ctx context.Context, owner, repo string, number int, qualifyRepo string) (core.Task, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/%s/issues/%d", p.baseURL.String(), url.PathEscape(owner), url.PathEscape(repo), number)
	body, _, err := p.doGET(ctx, endpoint, "")
	if err != nil {
		return core.Task{}, err
	}
	var raw restIssue
	if err := json.Unmarshal(body, &raw); err != nil {
		return core.Task{}, fmt.Errorf("decode GitHub issue #%d: %w", number, err)
	}
	if raw.PullRequest != nil {
		return core.Task{}, fmt.Errorf("GitHub %s/%s#%d is a pull request, not an issue", owner, repo, number)
	}
	return taskFromIssue(mapRestIssue(raw, qualifyRepo)), nil
}

func (p *Provider) fingerprintRest(ctx context.Context) (string, error) {
	q := url.Values{}
	q.Set("state", p.state)
	q.Set("per_page", "1")
	q.Set("sort", "updated")
	q.Set("direction", "desc")
	endpoint := fmt.Sprintf("%s/repos/%s/%s/issues?%s", p.baseURL.String(), url.PathEscape(p.owner), url.PathEscape(p.repo), q.Encode())

	p.fpMu.Lock()
	cachedETag := p.lastETag
	cachedFP := p.lastFP
	p.fpMu.Unlock()

	body, headers, status, err := p.doGETConditional(ctx, endpoint, cachedETag)
	if err != nil {
		return "", fmt.Errorf("%w: %w", core.ErrFingerprintFailed, err)
	}
	if status == http.StatusNotModified && cachedFP != "" {
		return cachedFP, nil
	}

	etag := strings.TrimSpace(headers.Get("ETag"))
	h := sha256.New()
	_, _ = h.Write([]byte("rest:"))
	_, _ = h.Write([]byte(p.owner + "/" + p.repo + ":" + p.state + ":"))
	_, _ = h.Write([]byte(etag))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(body)
	fp := hex.EncodeToString(h.Sum(nil))

	p.fpMu.Lock()
	p.lastETag = etag
	p.lastFP = fp
	p.fpMu.Unlock()
	return fp, nil
}

func (p *Provider) doGET(ctx context.Context, rawURL, ifNoneMatch string) ([]byte, http.Header, error) {
	body, headers, _, err := p.doGETConditional(ctx, rawURL, ifNoneMatch)
	return body, headers, err
}

func (p *Provider) doGETConditional(ctx context.Context, rawURL, ifNoneMatch string) ([]byte, http.Header, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("build GitHub request: %w", err)
	}
	p.applyHeaders(req)
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("GitHub request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return nil, resp.Header, resp.StatusCode, nil
	}
	body, err := readBoundedBody(resp.Body)
	if err != nil {
		return nil, resp.Header, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.Header, resp.StatusCode, p.httpError(resp.StatusCode, resp.Header, body)
	}
	return body, resp.Header, resp.StatusCode, nil
}

func (p *Provider) applyHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersionHeader)
	req.Header.Set("User-Agent", userAgentHeader)
	if p.token != "" {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
}

func readBoundedBody(r io.Reader) ([]byte, error) {
	lr := io.LimitReader(r, maxResponseBytes+1)
	b, err := io.ReadAll(lr)
	if err != nil {
		return nil, fmt.Errorf("read GitHub response: %w", err)
	}
	if len(b) > maxResponseBytes {
		return nil, fmt.Errorf("GitHub response exceeded %d bytes", maxResponseBytes)
	}
	return b, nil
}

func (p *Provider) httpError(status int, hdr http.Header, body []byte) error {
	var apiErr struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &apiErr)
	msg := core.Sanitize(strings.TrimSpace(apiErr.Message))

	switch status {
	case http.StatusUnauthorized:
		if msg != "" {
			return fmt.Errorf("GitHub authentication failed (HTTP 401): %s", msg)
		}
		return fmt.Errorf("GitHub authentication failed (HTTP 401): check token")
	case http.StatusForbidden, http.StatusTooManyRequests:
		if hdr.Get("X-RateLimit-Remaining") == "0" || status == http.StatusTooManyRequests {
			resetHint := formatRateLimitReset(hdr.Get("X-RateLimit-Reset"))
			authHint := ""
			if p.token == "" {
				authHint = "; configure a GitHub token for higher limits"
			}
			return fmt.Errorf("GitHub API rate limit exceeded (HTTP %d%s)%s", status, resetHint, authHint)
		}
		if msg != "" {
			return fmt.Errorf("GitHub API access denied (HTTP %d): %s", status, msg)
		}
		return fmt.Errorf("GitHub API access denied (HTTP %d)", status)
	case http.StatusNotFound:
		target := p.TrackerName()
		if p.token == "" {
			return fmt.Errorf("GitHub %s not found (HTTP 404; if private, configure a token)", target)
		}
		return fmt.Errorf("GitHub %s not found (HTTP 404)", target)
	default:
		if msg != "" {
			return fmt.Errorf("GitHub API error (HTTP %d): %s", status, msg)
		}
		return fmt.Errorf("GitHub API error (HTTP %d)", status)
	}
}

func formatRateLimitReset(raw string) string {
	sec, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || sec <= 0 {
		return ""
	}
	return ", resets at " + time.Unix(sec, 0).UTC().Format(time.RFC3339)
}

// parseNextLink extracts the rel="next" target from an RFC 8288 Link header.
func parseNextLink(linkHeader string) string {
	for _, part := range strings.Split(linkHeader, ",") {
		part = strings.TrimSpace(part)
		if !strings.HasPrefix(part, "<") {
			continue
		}
		end := strings.Index(part, ">")
		if end <= 1 {
			continue
		}
		href := part[1:end]
		params := part[end+1:]
		for _, param := range strings.Split(params, ";") {
			param = strings.TrimSpace(param)
			if param == `rel="next"` || param == "rel=next" {
				return href
			}
		}
	}
	return ""
}
