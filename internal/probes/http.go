package probes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	defaultHTTPTimeout = 10 * time.Second
	defaultHTTPTTL     = 60 * time.Second
	defaultUserAgent   = "abacus-probes/1.0"

	// maxRemoteTTL is the longest a peer's own answer (Cache-Control max-age or ttl_seconds) can keep a
	// response cached. The cache lives as long as the TUI, serve or Mac helper process, so without a limit
	// one response could pin an old quota or spend reading until that process ends. A longer DefaultTTL is
	// your own setting and is not capped.
	maxRemoteTTL = time.Hour
)

// ErrPayloadTooLarge is returned when an HTTP probe response exceeds MaxPayloadBytes.
var ErrPayloadTooLarge = fmt.Errorf("probe HTTP response exceeds %d bytes", MaxPayloadBytes)

// HTTPConfig configures an HTTPFetcher for plain HTTP/HTTPS abacus.*.v1 probe endpoints.
type HTTPConfig struct {
	URL         string
	BearerToken string
	Timeout     time.Duration
	DefaultTTL  time.Duration
	Client      *http.Client
	Now         func() time.Time
	UserAgent   string
}

// FetchResult is the decoded probe payload returned by HTTPFetcher.Fetch.
type FetchResult struct {
	Payload   any
	Quota     *QuotaPayload
	Spend     *SpendPayload
	Tasks     *TasksPayload
	Card      *CardPayload
	Cards     []CardPayload
	ETag      string
	FetchedAt time.Time
	ExpiresAt time.Time
	FromCache bool
}

type cachedProbe struct {
	result    FetchResult
	etag      string
	expiresAt time.Time
}

type inflightFetch struct {
	done chan struct{}
	res  FetchResult
	err  error
	gen  uint64
}

// HTTPFetcher polls an abacus.quota.v1 or abacus.spend.v1 HTTP/HTTPS endpoint
// in pure Go with bounded payload reads, timeouts, optional bearer auth, TTL caching,
// and in-flight request coalescing.
type HTTPFetcher struct {
	cfg    HTTPConfig
	client *http.Client

	mu       sync.Mutex
	cached   *cachedProbe
	inflight *inflightFetch
	cacheGen uint64
}

// NewHTTPFetcher constructs an HTTPFetcher with sane timeout and TTL defaults.
func NewHTTPFetcher(cfg HTTPConfig) (*HTTPFetcher, error) {
	if err := validateProbeURL(cfg.URL); err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultHTTPTimeout
	}
	if cfg.DefaultTTL == 0 {
		cfg.DefaultTTL = defaultHTTPTTL
	}
	if strings.TrimSpace(cfg.UserAgent) == "" {
		cfg.UserAgent = defaultUserAgent
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: cfg.Timeout}
	}
	return &HTTPFetcher{cfg: cfg, client: client}, nil
}

func (f *HTTPFetcher) now() time.Time {
	if f.cfg.Now != nil {
		return f.cfg.Now()
	}
	return time.Now()
}

// Invalidate clears any cached probe response.
func (f *HTTPFetcher) Invalidate() {
	f.mu.Lock()
	f.cached = nil
	f.cacheGen++
	f.mu.Unlock()
}

// Fetch returns a cached probe response when fresh, coalesces concurrent misses onto a
// single in-flight HTTP request, or fetches, validates, and caches a new payload.
func (f *HTTPFetcher) Fetch(ctx context.Context) (FetchResult, error) {
	if err := ctx.Err(); err != nil {
		return FetchResult{}, err
	}

	now := f.now()
	var prevETag string
	var prevResult *FetchResult
	f.mu.Lock()
	if f.cached != nil {
		if now.Before(f.cached.expiresAt) {
			res := f.cached.result
			res.FromCache = true
			f.mu.Unlock()
			return res, nil
		}
		if f.cached.etag != "" {
			prevETag = f.cached.etag
			cp := f.cached.result
			prevResult = &cp
		}
	}
	if f.inflight != nil {
		call := f.inflight
		f.mu.Unlock()
		select {
		case <-call.done:
			return call.res, call.err
		case <-ctx.Done():
			return FetchResult{}, ctx.Err()
		}
	}
	call := &inflightFetch{done: make(chan struct{}), gen: f.cacheGen}
	f.inflight = call
	f.mu.Unlock()

	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), f.cfg.Timeout)
	go func() {
		defer cancel()
		res, err := f.fetchUncached(fetchCtx, prevETag, prevResult)
		call.res = res
		call.err = err

		f.mu.Lock()
		if err == nil && res.ExpiresAt.After(res.FetchedAt) && f.cacheGen == call.gen {
			f.cached = &cachedProbe{result: res, etag: res.ETag, expiresAt: res.ExpiresAt}
		}
		if f.inflight == call {
			f.inflight = nil
		}
		f.mu.Unlock()
		close(call.done)
	}()

	select {
	case <-call.done:
		return call.res, call.err
	case <-ctx.Done():
		return FetchResult{}, ctx.Err()
	}
}

func (f *HTTPFetcher) fetchUncached(ctx context.Context, prevETag string, prevResult *FetchResult) (FetchResult, error) {

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.cfg.URL, nil)
	if err != nil {
		return FetchResult{}, fmt.Errorf("build probe request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", f.cfg.UserAgent)
	if f.cfg.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+f.cfg.BearerToken)
	}
	if prevETag != "" {
		req.Header.Set("If-None-Match", prevETag)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return FetchResult{}, fmt.Errorf("fetch probe: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && prevResult != nil {
		fetchedAt := f.now()
		res := *prevResult
		res.FetchedAt = fetchedAt
		res.FromCache = true
		if et := strings.TrimSpace(resp.Header.Get("ETag")); et != "" {
			res.ETag = et
		} else {
			res.ETag = prevETag
		}
		ttl := resolveTTL(resp.Header.Get("Cache-Control"), res.Payload, f.cfg.DefaultTTL)
		if ttl > 0 {
			res.ExpiresAt = fetchedAt.Add(ttl)
		}
		return res, nil
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return FetchResult{}, fmt.Errorf("probe HTTP %d (%s)", resp.StatusCode, http.StatusText(resp.StatusCode))
	}

	body, err := readBoundedProbeBody(resp.Body, resp.ContentLength, MaxPayloadBytes)
	if err != nil {
		if errors.Is(err, ErrPayloadTooLarge) {
			return FetchResult{}, err
		}
		return FetchResult{}, fmt.Errorf("read probe body: %w", err)
	}

	decoded, err := DecodeEnvelope(body)
	if err != nil {
		return FetchResult{}, err
	}

	fetchedAt := f.now()
	ttl := resolveTTL(resp.Header.Get("Cache-Control"), decoded, f.cfg.DefaultTTL)
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	res := FetchResult{
		Payload:   decoded,
		ETag:      etag,
		FetchedAt: fetchedAt,
	}
	switch v := decoded.(type) {
	case QuotaPayload:
		q := v
		res.Quota = &q
	case SpendPayload:
		s := v
		res.Spend = &s
	case TasksPayload:
		t := v
		res.Tasks = &t
	case CardPayload:
		c := v
		res.Card = &c
		res.Cards = []CardPayload{c}
	case []CardPayload:
		res.Cards = v
		if len(v) > 0 {
			c := v[0]
			res.Card = &c
		}
	}

	if ttl > 0 {
		res.ExpiresAt = fetchedAt.Add(ttl)
	}

	return res, nil
}

// FetchQuota fetches and returns a validated abacus.quota.v1 payload.
func (f *HTTPFetcher) FetchQuota(ctx context.Context) (QuotaPayload, error) {
	res, err := f.Fetch(ctx)
	if err != nil {
		return QuotaPayload{}, err
	}
	if res.Quota == nil {
		return QuotaPayload{}, fmt.Errorf("expected %q payload, got %T", SchemaQuotaV1, res.Payload)
	}
	return *res.Quota, nil
}

// FetchSpend fetches and returns a validated abacus.spend.v1 payload.
func (f *HTTPFetcher) FetchSpend(ctx context.Context) (SpendPayload, error) {
	res, err := f.Fetch(ctx)
	if err != nil {
		return SpendPayload{}, err
	}
	if res.Spend == nil {
		return SpendPayload{}, fmt.Errorf("expected %q payload, got %T", SchemaSpendV1, res.Payload)
	}
	return *res.Spend, nil
}

// FetchRateLimits fetches an abacus.quota.v1 payload and converts it to sanitized core.RateLimit entries.
func (f *HTTPFetcher) FetchRateLimits(ctx context.Context, fallbackHost string) ([]core.RateLimit, error) {
	q, err := f.FetchQuota(ctx)
	if err != nil {
		return nil, err
	}
	return QuotaToRateLimits(q, fallbackHost, f.now()), nil
}

// FetchTasks fetches and returns a validated abacus.tasks.v1 payload.
func (f *HTTPFetcher) FetchTasks(ctx context.Context) (TasksPayload, error) {
	res, err := f.Fetch(ctx)
	if err != nil {
		return TasksPayload{}, err
	}
	if res.Tasks == nil {
		return TasksPayload{}, fmt.Errorf("expected %q payload, got %T", SchemaTasksV1, res.Payload)
	}
	return *res.Tasks, nil
}

// FetchTaskSnapshot fetches an abacus.tasks.v1 payload and converts it to a sanitized core.TaskSnapshot.
func (f *HTTPFetcher) FetchTaskSnapshot(ctx context.Context, fallbackHost string) (core.TaskSnapshot, error) {
	tp, err := f.FetchTasks(ctx)
	if err != nil {
		return core.TaskSnapshot{}, err
	}
	return TasksToSnapshot(tp, fallbackHost, f.now()), nil
}

// FetchCard fetches and returns a validated abacus.card.v1 payload.
func (f *HTTPFetcher) FetchCard(ctx context.Context) (CardPayload, error) {
	res, err := f.Fetch(ctx)
	if err != nil {
		return CardPayload{}, err
	}
	if res.Card == nil {
		return CardPayload{}, fmt.Errorf("expected %q payload, got %T", SchemaCardV1, res.Payload)
	}
	return *res.Card, nil
}

// FetchCards fetches validated abacus.card.v1 payloads (single card or array) for card-grid consumers.
func (f *HTTPFetcher) FetchCards(ctx context.Context) ([]CardPayload, error) {
	res, err := f.Fetch(ctx)
	if err != nil {
		return nil, err
	}
	if len(res.Cards) > 0 {
		return res.Cards, nil
	}
	if res.Card != nil {
		return []CardPayload{*res.Card}, nil
	}
	if _, ok := res.Payload.([]CardPayload); ok {
		return []CardPayload{}, nil
	}
	return nil, fmt.Errorf("expected %q payload, got %T", SchemaCardV1, res.Payload)
}

func validateProbeURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("probe URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid probe URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("unsupported probe URL scheme %q (expected http or https)", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("probe URL missing host")
	}
	return nil
}

func resolveTTL(cacheControl string, decoded any, defaultTTL time.Duration) time.Duration {
	if ccTTL, ok := parseCacheControlTTL(cacheControl); ok {
		return ccTTL
	}
	switch v := decoded.(type) {
	case QuotaPayload:
		if v.TTLSeconds != nil {
			return clampRemoteTTL(int64(*v.TTLSeconds))
		}
	case SpendPayload:
		if v.TTLSeconds != nil {
			return clampRemoteTTL(int64(*v.TTLSeconds))
		}
	}
	if defaultTTL < 0 {
		return 0
	}
	return defaultTTL
}

// clampRemoteTTL turns a peer's seconds into a duration from 0 to maxRemoteTTL. The limit is applied before
// the multiplication, so a huge value cannot overflow time.Duration.
func clampRemoteTTL(secs int64) time.Duration {
	switch {
	case secs <= 0:
		return 0
	case secs >= int64(maxRemoteTTL/time.Second):
		return maxRemoteTTL
	}
	return time.Duration(secs) * time.Second
}

// readBoundedProbeBody reads at most maxBytes from r, sizing the initial buffer from
// Content-Length when known to avoid repeated buffer growth on large probe payloads.
func readBoundedProbeBody(r io.Reader, contentLength int64, maxBytes int) ([]byte, error) {
	limit := maxBytes + 1
	initCap := 512
	if contentLength > int64(initCap) {
		if contentLength > int64(limit) {
			initCap = limit
		} else {
			initCap = int(contentLength)
		}
	}
	buf := make([]byte, 0, initCap)
	for {
		if len(buf) == cap(buf) {
			if len(buf) >= limit {
				return nil, ErrPayloadTooLarge
			}
			nextCap := cap(buf) * 2
			if nextCap > limit {
				nextCap = limit
			}
			grown := make([]byte, len(buf), nextCap)
			copy(grown, buf)
			buf = grown
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if len(buf) > maxBytes {
			return nil, ErrPayloadTooLarge
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return buf, nil
			}
			return nil, err
		}
	}
}

// parseCacheControlTTL reads how long a Cache-Control header allows a response to be kept, at most
// maxRemoteTTL. It is false when the header does not say.
func parseCacheControlTTL(header string) (time.Duration, bool) {
	if isBlank(header) {
		return 0, false
	}
	const maxAgePrefix = "max-age="
	for rest := header; rest != ""; {
		var part string
		if i := strings.IndexByte(rest, ','); i >= 0 {
			part, rest = rest[:i], rest[i+1:]
		} else {
			part, rest = rest, ""
		}
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.EqualFold(part, "no-store") || strings.EqualFold(part, "no-cache") {
			return 0, true
		}
		if len(part) >= len(maxAgePrefix) && strings.EqualFold(part[:len(maxAgePrefix)], maxAgePrefix) {
			raw := strings.Trim(part[len(maxAgePrefix):], "\"")
			// Out of range, ParseInt returns the nearest int64, which the clamp turns into the limit (or 0).
			secs, err := strconv.ParseInt(raw, 10, 64)
			if err != nil && !errors.Is(err, strconv.ErrRange) {
				continue
			}
			return clampRemoteTTL(secs), true
		}
	}
	return 0, false
}
