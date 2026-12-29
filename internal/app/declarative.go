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
	type result struct {
		limits []core.RateLimit
	}
	results := make([]result, len(fetchers))
	sem := make(chan struct{}, maxConcurrentHTTPProbes)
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
				results[i] = result{limits: lims}
			}
		}(i)
	}
	wg.Wait()

	type keyed struct {
		limit core.RateLimit
		ts    time.Time
		order int
	}
	byKey := map[string]keyed{}
	seq := 0
	for _, r := range results {
		for _, rl := range r.limits {
			key := strings.ToLower(rl.Harness + "\x00" + rl.Account)
			ts, _ := time.Parse(time.RFC3339, rl.UpdatedAt)
			prev, exists := byKey[key]
			if !exists || ts.After(prev.ts) {
				byKey[key] = keyed{limit: rl, ts: ts, order: seq}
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
