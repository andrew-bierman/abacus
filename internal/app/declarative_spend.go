package app

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

// HubSpendHost pairs a [[hub.hosts]] peer name with a /spend HTTPFetcher.
type HubSpendHost struct {
	Name    string
	Fetcher *probes.HTTPFetcher
}

// HubSpendHostSummary captures aggregated spend and token totals for one host.
type HubSpendHostSummary struct {
	Host        string  `json:"host"`
	Currency    string  `json:"currency,omitempty"`
	CostUSD     float64 `json:"cost_usd"`
	TotalTokens int64   `json:"total_tokens,omitempty"`
	Entries     int     `json:"entries"`
	Stale       bool    `json:"stale,omitempty"`
}

// HubSpendSummary aggregates abacus.spend.v1 payloads across [[hub.hosts]] peers.
type HubSpendSummary struct {
	Currency    string                `json:"currency"`
	TotalUSD    float64               `json:"total_usd"`
	TotalTokens int64                 `json:"total_tokens,omitempty"`
	Hosts       []HubSpendHostSummary `json:"hosts"`
	Unreachable []string              `json:"unreachable,omitempty"`
}

// BuildHubSpendHosts constructs /spend HTTPFetchers for every [[hub.hosts]] entry in config.toml.
func BuildHubSpendHosts(cfg core.DeclarativeConfig, e Env) []HubSpendHost {
	if len(cfg.Hub.Hosts) == 0 {
		return nil
	}
	var out []HubSpendHost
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
		f, err := probes.NewHTTPFetcher(probes.HTTPConfig{URL: base + "/spend", BearerToken: token})
		if err != nil {
			continue
		}
		out = append(out, HubSpendHost{Name: strings.TrimSpace(h.Name), Fetcher: f})
	}
	return out
}

// FetchHubSpend concurrently polls /spend across all [[hub.hosts]] peers,
// aggregating per-host and fleet-wide USD spend and token totals while recording unreachable peers.
func FetchHubSpend(ctx context.Context, hosts []HubSpendHost) HubSpendSummary {
	summary := HubSpendSummary{Currency: "USD"}
	if len(hosts) == 0 || ctx.Err() != nil {
		return summary
	}
	type res struct {
		payload probes.SpendPayload
		err     error
	}
	results := make([]res, len(hosts))
	sem := make(chan struct{}, maxConcurrentHTTPProbes)
	var wg sync.WaitGroup
loop:
	for i := range hosts {
		if hosts[i].Fetcher == nil {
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
			p, err := hosts[i].Fetcher.FetchSpend(ctx)
			results[i] = res{payload: p, err: err}
		}(i)
	}
	wg.Wait()

	for i, r := range results {
		if hosts[i].Fetcher == nil {
			continue
		}
		hostName := strings.TrimSpace(core.Sanitize(hosts[i].Name))
		if r.err != nil {
			if hostName != "" {
				summary.Unreachable = append(summary.Unreachable, hostName)
			}
			continue
		}
		if hostName == "" {
			hostName = strings.TrimSpace(core.Sanitize(r.payload.Host))
		}
		if hostName == "" {
			hostName = "unknown"
		}
		cur := strings.TrimSpace(core.Sanitize(r.payload.Currency))
		if cur == "" {
			cur = "USD"
		}
		var cost float64
		var tokens int64
		if r.payload.Totals != nil {
			if r.payload.Totals.CostUSD != nil {
				cost = *r.payload.Totals.CostUSD
			}
			if r.payload.Totals.Tokens != nil && r.payload.Totals.Tokens.Total != nil {
				tokens = *r.payload.Totals.Tokens.Total
			}
		} else {
			for _, ent := range r.payload.Entries {
				if ent.CostUSD != nil {
					cost += *ent.CostUSD
				}
				if ent.Tokens != nil && ent.Tokens.Total != nil {
					tokens += *ent.Tokens.Total
				}
			}
		}
		summary.TotalUSD += cost
		summary.TotalTokens += tokens
		summary.Hosts = append(summary.Hosts, HubSpendHostSummary{
			Host:        hostName,
			Currency:    cur,
			CostUSD:     cost,
			TotalTokens: tokens,
			Entries:     len(r.payload.Entries),
			Stale:       r.payload.Stale,
		})
	}
	sort.Slice(summary.Hosts, func(i, j int) bool {
		return summary.Hosts[i].Host < summary.Hosts[j].Host
	})
	sort.Strings(summary.Unreachable)
	return summary
}
