package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

const maxConcurrentHTTPProbes = 4

// loadDeclarativeConfig loads the declarative TOML config file from:
//  1. --config <path> (explicit)
//  2. ABACUS_CONFIG env var (explicit)
//  3. Env.DeclarativeConfigPath (default ~/.config/abacus/config.toml in DefaultEnv;
//     empty in hermetic tests unless explicitly configured)
//
// A missing default file is silently ignored. Explicit missing files or invalid TOML
// produce a sanitized warning and return zero config so Abacus degrades gracefully.
func loadDeclarativeConfig(o cli.Options, e Env) (core.DeclarativeConfig, bool, string) {
	path := strings.TrimSpace(o.ConfigFile)
	explicit := path != ""
	if path == "" && e.Getenv != nil {
		if envPath := strings.TrimSpace(e.Getenv("ABACUS_CONFIG")); envPath != "" {
			path = envPath
			explicit = true
		}
	}
	if path == "" {
		path = strings.TrimSpace(e.DeclarativeConfigPath)
	}
	if path == "" {
		return core.DeclarativeConfig{}, false, ""
	}
	expanded, err := expandHomePath(path)
	if err != nil {
		return core.DeclarativeConfig{}, false, fmt.Sprintf("config.toml (%s): %s", core.Sanitize(path), core.Sanitize(err.Error()))
	}
	cfg, err := core.LoadDeclarativeConfig(expanded)
	if err != nil {
		if !explicit && errors.Is(err, os.ErrNotExist) {
			return core.DeclarativeConfig{}, false, ""
		}
		return core.DeclarativeConfig{}, false, fmt.Sprintf("config.toml (%s): %s", core.Sanitize(path), core.Sanitize(err.Error()))
	}
	return cfg, true, ""
}

func expandHomePath(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "~" || strings.HasPrefix(s, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", errors.New("cannot resolve home directory")
		}
		if s == "~" {
			return home, nil
		}
		return filepath.Join(home, s[2:]), nil
	}
	return s, nil
}

type namedProbeFetcher struct {
	name    string
	fetcher *probes.HTTPFetcher
}

// buildHTTPProbeFetchers builds pure-Go HTTPFetchers for every [[probes]] entry in
// config.toml that declares an HTTP/HTTPS url and targets abacus.quota.v1 (or leaves
// contract empty). Command-only probes are never executed here so Abacus remains
// 100% App Store Connect sandbox-safe.
func buildHTTPProbeFetchers(cfg core.DeclarativeConfig, e Env) []namedProbeFetcher {
	if len(cfg.Probes) == 0 {
		return nil
	}
	var out []namedProbeFetcher
	for _, p := range cfg.Probes {
		u := strings.TrimSpace(p.URL)
		if u == "" {
			continue
		}
		if strings.TrimSpace(p.Preset) != "" {
			resolved, err := probes.ResolveProbePreset(p)
			if err != nil {
				if e.Warn != nil {
					e.Warn(fmt.Sprintf("probe %q preset %q ignored: %s", core.Sanitize(p.Name), core.Sanitize(p.Preset), core.Sanitize(err.Error())))
				}
				continue
			}
			p = resolved
		}
		contract := strings.TrimSpace(p.Contract)
		if contract != "" && contract != probes.SchemaQuotaV1 {
			continue
		}
		var token string
		if p.BearerTokenEnv != "" && e.Getenv != nil {
			token = strings.TrimSpace(e.Getenv(p.BearerTokenEnv))
		}
		f, err := probes.NewHTTPFetcher(probes.HTTPConfig{
			URL:         u,
			BearerToken: token,
			DefaultTTL:  time.Duration(p.TTLSeconds) * time.Second,
		})
		if err != nil {
			if e.Warn != nil {
				e.Warn(fmt.Sprintf("probe %q (%s) ignored: %s", core.Sanitize(p.Name), core.Sanitize(u), core.Sanitize(err.Error())))
			}
			continue
		}
		out = append(out, namedProbeFetcher{name: strings.TrimSpace(p.Name), fetcher: f})
	}
	return out
}

// fetchHTTPProbeRateLimits polls all configured HTTP quota probes concurrently
// (bounded concurrency) and merges their sanitized core.RateLimit entries, keeping
// the freshest reading per harness+account. Unreachable probes are skipped cleanly
// so healthy hosts stay live.
func fetchHTTPProbeRateLimits(ctx context.Context, fetchers []namedProbeFetcher) []core.RateLimit {
	if len(fetchers) == 0 || ctx.Err() != nil {
		return nil
	}
	if len(fetchers) == 1 {
		lims, err := fetchers[0].fetcher.FetchRateLimits(ctx, fetchers[0].name)
		if err != nil || len(lims) == 0 {
			return nil
		}
		return mergeRateLimits(lims)
	}
	results := make([][]core.RateLimit, len(fetchers))
	sem := make(chan struct{}, min(maxConcurrentHTTPProbes, len(fetchers)))
	var wg sync.WaitGroup
loop:
	for i := range fetchers {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func(i int) {
			defer func() {
				<-sem
				wg.Done()
			}()
			lims, err := fetchers[i].fetcher.FetchRateLimits(ctx, fetchers[i].name)
			if err == nil && len(lims) > 0 {
				results[i] = lims
			}
		}(i)
	}
	wg.Wait()
	return mergeRateLimits(results...)
}

func lowerPairKey(a, b string) string {
	for i := 0; i < len(a); i++ {
		if a[i] >= 'A' && a[i] <= 'Z' || a[i] >= 0x80 {
			return strings.ToLower(a + "\x00" + b)
		}
	}
	for i := 0; i < len(b); i++ {
		if b[i] >= 'A' && b[i] <= 'Z' || b[i] >= 0x80 {
			return strings.ToLower(a + "\x00" + b)
		}
	}
	return a + "\x00" + b
}

func mergeRateLimits(batches ...[]core.RateLimit) []core.RateLimit {
	total := 0
	for _, batch := range batches {
		total += len(batch)
	}
	if total == 0 {
		return nil
	}
	type keyed struct {
		limit    core.RateLimit
		ts       time.Time
		tsParsed bool
		order    int
	}
	byKey := make(map[string]keyed, total)
	seq := 0
	for _, batch := range batches {
		for _, rl := range batch {
			key := lowerPairKey(rl.Harness, rl.Account)
			prev, exists := byKey[key]
			if !exists {
				byKey[key] = keyed{limit: rl, order: seq}
				seq++
				continue
			}
			if !prev.tsParsed {
				prev.ts, _ = time.Parse(time.RFC3339, prev.limit.UpdatedAt)
				prev.tsParsed = true
				byKey[key] = prev
			}
			ts, _ := time.Parse(time.RFC3339, rl.UpdatedAt)
			if ts.After(prev.ts) {
				byKey[key] = keyed{limit: rl, ts: ts, tsParsed: true, order: seq}
				seq++
			}
		}
	}
	if len(byKey) == 0 {
		return nil
	}
	items := make([]keyed, 0, len(byKey))
	for _, v := range byKey {
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].limit.Harness != items[j].limit.Harness {
			return items[i].limit.Harness < items[j].limit.Harness
		}
		if items[i].limit.Account != items[j].limit.Account {
			return items[i].limit.Account < items[j].limit.Account
		}
		return items[i].order < items[j].order
	})
	out := make([]core.RateLimit, len(items))
	for i, it := range items {
		out[i] = it.limit
	}
	return out
}

// HubHostClient holds pure-Go HTTPFetchers for one [[hub.hosts]] peer.
type HubHostClient struct {
	Name         string
	BaseURL      string
	QuotaFetcher *probes.HTTPFetcher
	TasksFetcher *probes.HTTPFetcher
	CardsFetcher *probes.HTTPFetcher
}

// buildHubHostClients constructs HTTPFetchers for every [[hub.hosts]] entry in config.toml.
func buildHubHostClients(cfg core.DeclarativeConfig, e Env) []HubHostClient {
	if len(cfg.Hub.Hosts) == 0 {
		return nil
	}
	var out []HubHostClient
	seenURLs := make(map[string]struct{}, len(cfg.Hub.Hosts))
	for _, h := range cfg.Hub.Hosts {
		base := strings.TrimRight(strings.TrimSpace(h.URL), "/")
		if base == "" {
			continue
		}
		if _, dup := seenURLs[base]; dup {
			continue
		}
		seenURLs[base] = struct{}{}

		tokenEnv := strings.TrimSpace(h.BearerTokenEnv)
		if tokenEnv == "" {
			tokenEnv = strings.TrimSpace(cfg.Hub.TokenEnv)
		}
		var token string
		if tokenEnv != "" && e.Getenv != nil {
			token = strings.TrimSpace(e.Getenv(tokenEnv))
		}

		qFetcher, qErr := probes.NewHTTPFetcher(probes.HTTPConfig{URL: base + "/quota", BearerToken: token})
		tFetcher, tErr := probes.NewHTTPFetcher(probes.HTTPConfig{URL: base + "/tasks", BearerToken: token})
		cFetcher, cErr := probes.NewHTTPFetcher(probes.HTTPConfig{URL: base + "/cards", BearerToken: token})
		if qErr != nil || tErr != nil || cErr != nil {
			if e.Warn != nil {
				e.Warn(fmt.Sprintf("hub host %q (%s) ignored: invalid URL", core.Sanitize(h.Name), core.Sanitize(base)))
			}
			continue
		}
		out = append(out, HubHostClient{
			Name:         strings.TrimSpace(h.Name),
			BaseURL:      base,
			QuotaFetcher: qFetcher,
			TasksFetcher: tFetcher,
			CardsFetcher: cFetcher,
		})
	}
	return out
}

// FetchHubRateLimits concurrently polls /quota across all [[hub.hosts]] peers,
// skipping unreachable hosts and deduplicating by harness+account.
func FetchHubRateLimits(ctx context.Context, hosts []HubHostClient) []core.RateLimit {
	if len(hosts) == 0 || ctx.Err() != nil {
		return nil
	}
	if len(hosts) == 1 {
		if hosts[0].QuotaFetcher == nil {
			return nil
		}
		lims, err := hosts[0].QuotaFetcher.FetchRateLimits(ctx, hosts[0].Name)
		if err != nil || len(lims) == 0 {
			return nil
		}
		return mergeRateLimits(lims)
	}
	results := make([][]core.RateLimit, len(hosts))
	sem := make(chan struct{}, min(maxConcurrentHTTPProbes, len(hosts)))
	var wg sync.WaitGroup
loop:
	for i := range hosts {
		if hosts[i].QuotaFetcher == nil {
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func(i int) {
			defer func() {
				<-sem
				wg.Done()
			}()
			if lims, err := hosts[i].QuotaFetcher.FetchRateLimits(ctx, hosts[i].Name); err == nil && len(lims) > 0 {
				results[i] = lims
			}
		}(i)
	}
	wg.Wait()
	return mergeRateLimits(results...)
}

// FetchHubTasks concurrently polls /tasks across all [[hub.hosts]] peers,
// deduplicates tasks per workspace+id, and records unreachable peers in Unread.
func FetchHubTasks(ctx context.Context, hosts []HubHostClient) core.TaskSnapshot {
	snap := core.TaskSnapshot{ReadAt: time.Now()}
	if len(hosts) == 0 || ctx.Err() != nil {
		return snap
	}
	type res struct {
		s   core.TaskSnapshot
		err error
	}
	results := make([]res, len(hosts))
	if len(hosts) == 1 {
		if hosts[0].TasksFetcher != nil {
			s, err := hosts[0].TasksFetcher.FetchTaskSnapshot(ctx, hosts[0].Name)
			results[0] = res{s: s, err: err}
		}
	} else {
		sem := make(chan struct{}, min(maxConcurrentHTTPProbes, len(hosts)))
		var wg sync.WaitGroup
	loop:
		for i := range hosts {
			if hosts[i].TasksFetcher == nil {
				continue
			}
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				break loop
			}
			wg.Add(1)
			go func(i int) {
				defer func() {
					<-sem
					wg.Done()
				}()
				s, err := hosts[i].TasksFetcher.FetchTaskSnapshot(ctx, hosts[i].Name)
				results[i] = res{s: s, err: err}
			}(i)
		}
		wg.Wait()
	}

	totalIssues := 0
	for _, r := range results {
		if r.err == nil {
			totalIssues += len(r.s.Issues)
		}
	}
	byKey := make(map[string]core.TaskIssue, totalIssues)
	for i, r := range results {
		if r.err != nil {
			snap.Unread = append(snap.Unread, hosts[i].Name)
			continue
		}
		for _, it := range r.s.Issues {
			if it.Workspace == "" {
				it.Workspace = hosts[i].Name
			}
			key := it.Workspace + "\x00" + it.ID
			prev, exists := byKey[key]
			if !exists || it.UpdatedAt.After(prev.UpdatedAt) {
				byKey[key] = it
			}
		}
	}
	if len(byKey) > 0 {
		snap.Issues = make([]core.TaskIssue, 0, len(byKey))
		for _, it := range byKey {
			snap.Issues = append(snap.Issues, it)
		}
	}
	sort.Slice(snap.Issues, func(i, j int) bool {
		if snap.Issues[i].Priority != snap.Issues[j].Priority {
			return snap.Issues[i].Priority < snap.Issues[j].Priority
		}
		if snap.Issues[i].Workspace != snap.Issues[j].Workspace {
			return snap.Issues[i].Workspace < snap.Issues[j].Workspace
		}
		return snap.Issues[i].ID < snap.Issues[j].ID
	})
	return snap
}

// FetchHubCards concurrently polls /cards across all [[hub.hosts]] peers,
// skipping unreachable hosts and deduplicating by host+id.
func FetchHubCards(ctx context.Context, hosts []HubHostClient) []probes.CardPayload {
	if len(hosts) == 0 || ctx.Err() != nil {
		return nil
	}
	results := make([][]probes.CardPayload, len(hosts))
	if len(hosts) == 1 {
		if hosts[0].CardsFetcher != nil {
			if cards, err := hosts[0].CardsFetcher.FetchCards(ctx); err == nil && len(cards) > 0 {
				results[0] = cards
			}
		}
	} else {
		sem := make(chan struct{}, min(maxConcurrentHTTPProbes, len(hosts)))
		var wg sync.WaitGroup
	loop:
		for i := range hosts {
			if hosts[i].CardsFetcher == nil {
				continue
			}
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				break loop
			}
			wg.Add(1)
			go func(i int) {
				defer func() {
					<-sem
					wg.Done()
				}()
				if cards, err := hosts[i].CardsFetcher.FetchCards(ctx); err == nil && len(cards) > 0 {
					results[i] = cards
				}
			}(i)
		}
		wg.Wait()
	}

	totalCards := 0
	for _, list := range results {
		totalCards += len(list)
	}
	if totalCards == 0 {
		return nil
	}
	type keyedCard struct {
		card     probes.CardPayload
		ts       time.Time
		tsParsed bool
	}
	byKey := make(map[string]keyedCard, totalCards)
	for i, list := range results {
		for _, c := range list {
			if c.Host == "" {
				c.Host = hosts[i].Name
			}
			key := lowerPairKey(c.Host, c.ID)
			prev, exists := byKey[key]
			if !exists {
				byKey[key] = keyedCard{card: c}
				continue
			}
			if !prev.tsParsed {
				prev.ts, _ = time.Parse(time.RFC3339Nano, prev.card.CollectedAt)
				prev.tsParsed = true
				byKey[key] = prev
			}
			ts, _ := time.Parse(time.RFC3339Nano, c.CollectedAt)
			if ts.After(prev.ts) {
				byKey[key] = keyedCard{card: c, ts: ts, tsParsed: true}
			}
		}
	}
	out := make([]probes.CardPayload, 0, len(byKey))
	for _, kc := range byKey {
		out = append(out, kc.card)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// HubFeeds provides live [[hub.hosts]] readers for the TUI Factory and Cards tabs.
// BuildHubFeeds returns nil when no [[hub.hosts]] peers are configured in config.toml.
type HubFeeds struct {
	ReadTasks     func(context.Context) core.TaskSnapshot
	ReadCards     func(context.Context) []*probes.CardPayload
	ReadHostSpend func(context.Context) map[string]string
}

// BuildHubFeeds loads config.toml and returns live [[hub.hosts]] readers if any peers
// are configured (or nil in demo mode or when [[hub.hosts]] is empty).
func BuildHubFeeds(o cli.Options, e Env) *HubFeeds {
	if o.Demo {
		return nil
	}
	declCfg, _, _ := loadDeclarativeConfig(o, e)
	hosts := buildHubHostClients(declCfg, e)
	if len(hosts) == 0 {
		return nil
	}
	spendHosts := BuildHubSpendHosts(declCfg, e)
	feeds := &HubFeeds{
		ReadTasks: func(ctx context.Context) core.TaskSnapshot {
			return FetchHubTasks(ctx, hosts)
		},
		ReadCards: func(ctx context.Context) []*probes.CardPayload {
			raw := FetchHubCards(ctx, hosts)
			if len(raw) == 0 {
				return nil
			}
			out := make([]*probes.CardPayload, len(raw))
			for i := range raw {
				out[i] = &raw[i]
			}
			return out
		},
	}
	if len(spendHosts) > 0 {
		feeds.ReadHostSpend = func(ctx context.Context) map[string]string {
			return FormatHostSpendMap(FetchHubSpend(ctx, spendHosts))
		}
	}
	return feeds
}
