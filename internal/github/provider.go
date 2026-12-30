package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const maxETagCacheEntries = 256

var (
	_ core.TaskSource        = (*Provider)(nil)
	_ core.TaskProvider      = (*Provider)(nil)
	_ core.TaskReader        = (*Provider)(nil)
	_ core.TaskFingerprinter = (*Provider)(nil)
)

type etagCacheEntry struct {
	etag            string
	body            []byte
	headers         http.Header
	parsedIssues    []core.TaskIssue
	hasParsedIssues bool
	lastUsed        uint64
}

type snapshotFlight struct {
	done chan struct{}
	snap core.TaskSnapshot
	err  error
	cut  bool
}

// Provider reads tasks from GitHub REST Issues or GitHub Projects v2 over HTTPS.
type Provider struct {
	owner         string
	repo          string
	projectNumber int
	token         string
	baseURL       *url.URL
	state         string
	maxPages      int
	client        *http.Client
	now           func() time.Time

	fpMu   sync.Mutex
	lastFP string

	ownerKindMu sync.Mutex
	ownerKind   string // cached GraphQL owner kind ("user" or "organization") once resolved

	snapMu     sync.Mutex
	snapFlight *snapshotFlight

	cacheMu     sync.Mutex
	etagCache   map[string]etagCacheEntry
	cacheSeq    uint64
	cacheHits   int
	cacheMisses int
}

// New validates cfg and returns a ready GitHub task Provider.
func New(cfg Config) (*Provider, error) {
	owner := strings.TrimSpace(cfg.Owner)
	repo := strings.TrimSpace(cfg.Repo)
	if err := validateSegment("owner", owner); err != nil {
		return nil, err
	}
	if repo == "" && cfg.ProjectNumber <= 0 {
		return nil, errors.New("GitHub provider requires either Repo or ProjectNumber > 0")
	}
	if repo != "" {
		if err := validateSegment("repo", repo); err != nil {
			return nil, err
		}
	}
	if cfg.ProjectNumber < 0 {
		return nil, fmt.Errorf("invalid GitHub project number %d", cfg.ProjectNumber)
	}
	token := strings.TrimSpace(cfg.Token)
	if cfg.ProjectNumber > 0 && token == "" {
		return nil, errors.New("GitHub Projects v2 requires a token (GitHub GraphQL API does not allow unauthenticated requests)")
	}

	baseURL, err := validateBaseURL(cfg.BaseURL, cfg.AllowInsecureHTTP)
	if err != nil {
		return nil, err
	}

	state := strings.ToLower(strings.TrimSpace(cfg.State))
	if state == "" {
		state = defaultState
	}
	switch state {
	case "open", "closed", "all":
	default:
		return nil, fmt.Errorf("invalid GitHub issue state %q (expected open, closed, or all)", cfg.State)
	}

	maxPages := cfg.MaxPages
	if maxPages <= 0 {
		maxPages = defaultMaxPages
	}
	if maxPages > maxAllowedPages {
		maxPages = maxAllowedPages
	}

	client := cfg.HTTPClient
	if client == nil {
		client = defaultClient(baseURL)
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Provider{
		owner:         owner,
		repo:          repo,
		projectNumber: cfg.ProjectNumber,
		token:         token,
		baseURL:       baseURL,
		state:         state,
		maxPages:      maxPages,
		client:        client,
		now:           nowFn,
		etagCache:     make(map[string]etagCacheEntry),
	}, nil
}

// TrackerName is the human-readable identifier placed in TaskSnapshot.Tracker.
func (p *Provider) TrackerName() string {
	if p.projectNumber > 0 {
		if p.repo != "" {
			return fmt.Sprintf("%s/%s (project #%d)", p.owner, p.repo, p.projectNumber)
		}
		return fmt.Sprintf("%s/#%d", p.owner, p.projectNumber)
	}
	return p.owner + "/" + p.repo
}

// Root is the canonical stable key placed in TaskSnapshot.Root.
func (p *Provider) Root() string {
	if p.projectNumber > 0 {
		if p.repo != "" {
			return fmt.Sprintf("github:%s/%s/project/%d", p.owner, p.repo, p.projectNumber)
		}
		return fmt.Sprintf("github:%s/project/%d", p.owner, p.projectNumber)
	}
	return fmt.Sprintf("github:%s/%s", p.owner, p.repo)
}

// Snapshot reads a provider-neutral TaskSnapshot from GitHub. Concurrent calls
// share one in-flight REST/GraphQL fetch while still honoring per-caller cancellation.
func (p *Provider) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return core.TaskSnapshot{}, err
	}
	for {
		p.snapMu.Lock()
		if f := p.snapFlight; f != nil {
			p.snapMu.Unlock()
			select {
			case <-f.done:
				if f.cut && ctx.Err() == nil {
					continue
				}
				if f.err != nil {
					return core.TaskSnapshot{}, f.err
				}
				return cloneTaskSnapshot(f.snap), nil
			case <-ctx.Done():
				return core.TaskSnapshot{}, ctx.Err()
			}
		}
		f := &snapshotFlight{done: make(chan struct{}), cut: true}
		p.snapFlight = f
		p.snapMu.Unlock()

		var snap core.TaskSnapshot
		var err error
		func() {
			defer func() {
				f.snap = snap
				f.err = err
				f.cut = err != nil && ctx.Err() != nil
				p.snapMu.Lock()
				if p.snapFlight == f {
					p.snapFlight = nil
				}
				p.snapMu.Unlock()
				close(f.done)
			}()
			if p.projectNumber > 0 {
				snap, err = p.snapshotProject(ctx)
			} else {
				snap, err = p.snapshotRest(ctx)
			}
		}()
		if err != nil {
			return core.TaskSnapshot{}, err
		}
		return cloneTaskSnapshot(snap), nil
	}
}

func cloneTaskIssue(it core.TaskIssue) core.TaskIssue {
	it.Labels = slices.Clone(it.Labels)
	it.Deps = slices.Clone(it.Deps)
	it.Comments = slices.Clone(it.Comments)
	return it
}

func cloneTaskIssues(src []core.TaskIssue) []core.TaskIssue {
	if src == nil {
		return nil
	}
	out := make([]core.TaskIssue, len(src))
	for i, it := range src {
		out[i] = cloneTaskIssue(it)
	}
	return out
}

func cloneTaskSnapshot(s core.TaskSnapshot) core.TaskSnapshot {
	s.Issues = cloneTaskIssues(s.Issues)
	s.Warnings = slices.Clone(s.Warnings)
	s.Unread = slices.Clone(s.Unread)
	return s
}

// Tasks returns a compact TasksReport summary derived from a live Snapshot.
func (p *Provider) Tasks(ctx context.Context) (core.TasksReport, error) {
	snap, err := p.Snapshot(ctx)
	if err != nil {
		return core.TasksReport{}, err
	}
	return summarizeSnapshot(snap), nil
}

// ReadTask re-reads a single GitHub issue (or Projects v2 item) by ID, such as
// "#42", "42", "owner/repo#42", or "draft:<id>".
func (p *Provider) ReadTask(ctx context.Context, id string) (core.Task, error) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return core.Task{}, errors.New("empty GitHub task id")
	}
	if p.projectNumber > 0 {
		return p.readProjectTask(ctx, trimmed)
	}

	owner, repo, number, err := p.parseIssueID(trimmed)
	if err != nil {
		return core.Task{}, err
	}
	return p.readRestTask(ctx, owner, repo, number, "")
}

// Fingerprint returns a cheap change digest for live polling.
// In REST mode it uses a conditional ETag request (304 Not Modified consumes zero
// GitHub rate-limit quota).
func (p *Provider) Fingerprint(ctx context.Context) (string, error) {
	if p.projectNumber > 0 {
		return p.fingerprintProject(ctx)
	}
	return p.fingerprintRest(ctx)
}

func (p *Provider) cacheStats() (hits, misses, entries int) {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	return p.cacheHits, p.cacheMisses, len(p.etagCache)
}

func (p *Provider) parseIssueID(id string) (owner, repo string, number int, err error) {
	if strings.Contains(id, "#") {
		prefix, numStr, ok := strings.Cut(id, "#")
		if !ok {
			return "", "", 0, fmt.Errorf("invalid GitHub issue id %q", id)
		}
		n, convErr := strconv.Atoi(numStr)
		if convErr != nil || n <= 0 {
			return "", "", 0, fmt.Errorf("invalid GitHub issue number in %q", id)
		}
		if prefix == "" {
			return p.owner, p.repo, n, nil
		}
		o, r, slugErr := ParseRepoSlug(prefix)
		if slugErr != nil {
			return "", "", 0, fmt.Errorf("invalid GitHub issue id %q: %w", id, slugErr)
		}
		if !strings.EqualFold(o, p.owner) || !strings.EqualFold(r, p.repo) {
			return "", "", 0, fmt.Errorf("issue %q does not belong to %s/%s", id, p.owner, p.repo)
		}
		return p.owner, p.repo, n, nil
	}
	n, convErr := strconv.Atoi(id)
	if convErr != nil || n <= 0 {
		return "", "", 0, fmt.Errorf("invalid GitHub issue id %q", id)
	}
	return p.owner, p.repo, n, nil
}
