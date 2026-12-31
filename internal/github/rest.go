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

	// A page holds at most defaultPerPage issues; pre-size for the first page.
	issues := make([]core.TaskIssue, 0, defaultPerPage)
	var warnings []string
	idxByID := make(map[string]int, defaultPerPage)
	visited := make(map[string]struct{}, p.maxPages)

	for page := 1; page <= p.maxPages && nextURL != ""; page++ {
		visited[nextURL] = struct{}{}
		pageIssues, headers, _, err := p.doGETCachedIssuesPage(ctx, nextURL, page)
		if err != nil {
			return core.TaskSnapshot{}, err
		}
		for _, mapped := range pageIssues {
			issues = appendOrUpdateIssue(issues, idxByID, mapped)
		}

		next := parseNextLink(headers.Get("Link"))
		if next != "" {
			parsedNext, err := p.baseURL.Parse(next)
			if err != nil || !sameOrigin(parsedNext, p.baseURL) {
				warnings = append(warnings, "stopped pagination: Link header pointed outside GitHub API origin")
				break
			}
			nextStr := parsedNext.String()
			if _, seen := visited[nextStr]; seen {
				warnings = append(warnings, `stopped pagination: repeated Link rel="next" URL`)
				break
			}
			if page == p.maxPages {
				warnings = append(warnings, fmt.Sprintf("truncated after %d pages (%d issues loaded)", p.maxPages, len(issues)))
				break
			}
			nextURL = nextStr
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
	body, _, _, err := p.doGETCached(ctx, endpoint)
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

	body, headers, status, err := p.doGETCached(ctx, endpoint)
	if err != nil {
		return "", fmt.Errorf("%w: %w", core.ErrFingerprintFailed, err)
	}

	p.fpMu.Lock()
	cachedFP := p.lastFP
	p.fpMu.Unlock()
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
	p.lastFP = fp
	p.fpMu.Unlock()
	return fp, nil
}

func (p *Provider) doGETCached(ctx context.Context, rawURL string) ([]byte, http.Header, int, error) {
	cached, hasCached := p.lookupETag(rawURL)
	body, headers, status, err := p.doGETConditional(ctx, rawURL, cached.etag)
	if err != nil {
		return nil, headers, status, err
	}
	if status == http.StatusNotModified {
		if !hasCached {
			return nil, headers, status, fmt.Errorf("GitHub returned HTTP 304 without cached response for %s", rawURL)
		}
		merged := p.touchETag(rawURL, cached, headers)
		return cached.body, merged, status, nil
	}

	p.storeETag(rawURL, headers, body, nil, false)
	return body, headers, status, nil
}

// doGETCachedIssuesPage fetches one REST issues page and caches the mapped issues alongside
// the ETag entry so subsequent HTTP 304 responses skip JSON decoding and dependency parsing.
func (p *Provider) doGETCachedIssuesPage(ctx context.Context, rawURL string, page int) ([]core.TaskIssue, http.Header, int, error) {
	cached, hasCached := p.lookupETag(rawURL)
	body, headers, status, err := p.doGETConditional(ctx, rawURL, cached.etag)
	if err != nil {
		return nil, headers, status, err
	}
	if status == http.StatusNotModified {
		if !hasCached {
			return nil, headers, status, fmt.Errorf("GitHub returned HTTP 304 without cached response for %s", rawURL)
		}
		merged := p.touchETag(rawURL, cached, headers)
		if cached.hasParsedIssues {
			return cloneTaskIssues(cached.parsedIssues), merged, status, nil
		}
		decoded, decErr := decodeRestIssuesPage(cached.body, page)
		if decErr != nil {
			return nil, merged, status, decErr
		}
		p.cacheParsedIssues(rawURL, cached.etag, decoded)
		return decoded, merged, status, nil
	}

	decoded, decErr := decodeRestIssuesPage(body, page)
	if decErr != nil {
		return nil, headers, status, decErr
	}
	p.storeETag(rawURL, headers, body, decoded, true)
	return decoded, headers, status, nil
}

func decodeRestIssuesPage(body []byte, page int) ([]core.TaskIssue, error) {
	var pageItems []restIssue
	if err := json.Unmarshal(body, &pageItems); err != nil {
		return nil, fmt.Errorf("decode GitHub issues page %d: %w", page, err)
	}
	out := make([]core.TaskIssue, 0, len(pageItems))
	for _, raw := range pageItems {
		if raw.PullRequest != nil {
			continue // GitHub's /issues endpoint includes pull requests.
		}
		out = append(out, mapRestIssue(raw, ""))
	}
	return out, nil
}

func (p *Provider) cacheParsedIssues(rawURL, etag string, issues []core.TaskIssue) {
	if etag == "" {
		return
	}
	cloned := cloneTaskIssues(issues)
	p.cacheMu.Lock()
	if cur, ok := p.etagCache[rawURL]; ok && cur.etag == etag {
		cur.parsedIssues = cloned
		cur.hasParsedIssues = true
		p.etagCache[rawURL] = cur
	}
	p.cacheMu.Unlock()
}

func (p *Provider) lookupETag(rawURL string) (etagCacheEntry, bool) {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	entry, ok := p.etagCache[rawURL]
	return entry, ok
}

func (p *Provider) touchETag(rawURL string, cached etagCacheEntry, freshHeaders http.Header) http.Header {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	p.cacheHits++
	p.cacheSeq++

	base := cached.headers
	if cur, ok := p.etagCache[rawURL]; ok && cur.headers != nil {
		base = cur.headers
	}
	merged := base.Clone()
	if merged == nil {
		merged = make(http.Header, len(freshHeaders))
	}
	for k, vv := range freshHeaders {
		merged[k] = append([]string(nil), vv...)
	}
	if cur, ok := p.etagCache[rawURL]; ok {
		if newETag := strings.TrimSpace(freshHeaders.Get("ETag")); newETag != "" {
			cur.etag = newETag
		}
		cur.headers = merged
		cur.lastUsed = p.cacheSeq
		p.etagCache[rawURL] = cur
	}
	return merged.Clone()
}

func (p *Provider) storeETag(rawURL string, headers http.Header, body []byte, parsedIssues []core.TaskIssue, hasParsed bool) {
	etag := strings.TrimSpace(headers.Get("ETag"))

	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	p.cacheMisses++
	if p.etagCache == nil {
		p.etagCache = make(map[string]etagCacheEntry)
	}
	if etag == "" {
		delete(p.etagCache, rawURL)
		return
	}
	var cachedIssues []core.TaskIssue
	if hasParsed {
		cachedIssues = cloneTaskIssues(parsedIssues)
	}
	p.cacheSeq++
	p.etagCache[rawURL] = etagCacheEntry{
		etag:            etag,
		body:            body,
		headers:         headers.Clone(),
		parsedIssues:    cachedIssues,
		hasParsedIssues: hasParsed,
		lastUsed:        p.cacheSeq,
	}
	for len(p.etagCache) > maxETagCacheEntries {
		var oldestKey string
		var oldestSeq uint64
		first := true
		for k, v := range p.etagCache {
			if first || v.lastUsed < oldestSeq {
				oldestKey = k
				oldestSeq = v.lastUsed
				first = false
			}
		}
		if oldestKey == "" {
			break
		}
		delete(p.etagCache, oldestKey)
	}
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
		retryHint := formatRetryAfter(hdr.Get("Retry-After"), p.now())
		resetHint := formatRateLimitReset(hdr.Get("X-RateLimit-Reset"))
		isPrimary := hdr.Get("X-RateLimit-Remaining") == "0"
		lowerMsg := strings.ToLower(msg)
		isSecondary := retryHint != "" || strings.Contains(lowerMsg, "secondary rate limit")
		if isPrimary || isSecondary || status == http.StatusTooManyRequests || strings.Contains(lowerMsg, "rate limit") {
			authHint := ""
			if p.token == "" {
				authHint = "; configure a GitHub token for higher limits"
			}
			kind := "rate limit exceeded"
			if isSecondary && !isPrimary {
				kind = "secondary rate limit exceeded"
			}
			return fmt.Errorf("GitHub API %s (HTTP %d%s%s)%s", kind, status, resetHint, retryHint, authHint)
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

func formatRetryAfter(raw string, now time.Time) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if sec, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if sec < 0 {
			sec = 0
		}
		return fmt.Sprintf(", retry after %ds", sec)
	}
	if t, err := http.ParseTime(trimmed); err == nil {
		secs := int64(t.Sub(now).Round(time.Second).Seconds())
		if secs > 0 {
			return fmt.Sprintf(", retry after %ds (at %s)", secs, t.UTC().Format(time.RFC3339))
		}
		return ", retry after " + t.UTC().Format(time.RFC3339)
	}
	return ", retry after " + core.Sanitize(trimmed)
}

func appendOrUpdateIssue(issues []core.TaskIssue, idxByID map[string]int, item core.TaskIssue) []core.TaskIssue {
	if idx, exists := idxByID[item.ID]; exists {
		if item.UpdatedAt.After(issues[idx].UpdatedAt) {
			issues[idx] = item
		}
		return issues
	}
	idxByID[item.ID] = len(issues)
	return append(issues, item)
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
