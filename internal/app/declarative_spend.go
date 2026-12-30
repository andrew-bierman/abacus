package app

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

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
	if len(hosts) == 1 {
		if hosts[0].Fetcher != nil {
			p, err := hosts[0].Fetcher.FetchSpend(ctx)
			results[0] = res{payload: p, err: err}
		}
	} else {
		sem := make(chan struct{}, min(maxConcurrentHTTPProbes, len(hosts)))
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
	}

	summary.Hosts = make([]HubSpendHostSummary, 0, len(hosts))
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

// Card converts the aggregated fleet spend summary into a validated abacus.card.v1 card.
func (s HubSpendSummary) Card(collectedAt string) probes.CardPayload {
	if strings.TrimSpace(collectedAt) == "" {
		collectedAt = time.Now().UTC().Format(time.RFC3339)
	}
	cur := strings.TrimSpace(core.Sanitize(s.Currency))
	if cur == "" {
		cur = "USD"
	}
	blocks := []probes.CardBlock{
		{
			Type:  probes.BlockStat,
			Label: "Fleet Spend",
			Value: fmt.Sprintf("$%.2f", s.TotalUSD),
			Unit:  cur,
			Tone:  "info",
		},
	}
	if s.TotalTokens > 0 {
		blocks = append(blocks, probes.CardBlock{
			Type:  probes.BlockStat,
			Label: "Total Tokens",
			Value: formatFleetTokens(s.TotalTokens),
			Tone:  "neutral",
		})
	}
	if len(s.Unreachable) > 0 {
		blocks = append(blocks, probes.CardBlock{
			Type:  probes.BlockBadge,
			Label: fmt.Sprintf("%d offline", len(s.Unreachable)),
			Text:  strings.Join(s.Unreachable, ", "),
			Tone:  "warn",
		})
	}
	if len(s.Hosts) > 0 {
		rows := make([][]string, 0, len(s.Hosts))
		for _, h := range s.Hosts {
			tok := "-"
			if h.TotalTokens > 0 {
				tok = formatFleetTokens(h.TotalTokens)
			}
			rows = append(rows, []string{
				h.Host,
				fmt.Sprintf("$%.2f", h.CostUSD),
				tok,
			})
		}
		blocks = append(blocks, probes.CardBlock{
			Type: probes.BlockTable,
			Columns: []probes.TableColumn{
				{Key: "host", Label: "Host", Align: probes.AlignLeft},
				{Key: "cost", Label: "Cost", Align: probes.AlignRight},
				{Key: "tokens", Label: "Tokens", Align: probes.AlignRight},
			},
			Rows: rows,
		})
	}
	return probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "fleet-spend",
		Title:       "Fleet AI Spend",
		Subtitle:    fmt.Sprintf("%d host(s)", len(s.Hosts)),
		Icon:        "dollarsign.circle",
		Tone:        "info",
		CollectedAt: collectedAt,
		Blocks:      blocks,
		Actions: []probes.CardAction{
			{Kind: probes.ActionRefresh, Label: "Refresh", Target: "fleet-spend"},
		},
	}
}

// FetchHubSpendCards concurrently polls /spend across all [[hub.hosts]] peers and
// synthesizes validated abacus.card.v1 cards (per-host + fleet summary when >1 host).
func FetchHubSpendCards(ctx context.Context, hosts []HubSpendHost) []probes.CardPayload {
	if len(hosts) == 0 || ctx.Err() != nil {
		return nil
	}
	type res struct {
		payload probes.SpendPayload
		err     error
	}
	results := make([]res, len(hosts))
	if len(hosts) == 1 {
		if hosts[0].Fetcher != nil {
			p, err := hosts[0].Fetcher.FetchSpend(ctx)
			results[0] = res{payload: p, err: err}
		}
	} else {
		sem := make(chan struct{}, min(maxConcurrentHTTPProbes, len(hosts)))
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
	}

	cards := make([]probes.CardPayload, 0, len(hosts))
	for i, r := range results {
		if hosts[i].Fetcher == nil || r.err != nil {
			continue
		}
		c := probes.SpendToCard(r.payload, hosts[i].Name)
		if err := c.Validate(); err == nil {
			cards = append(cards, c)
		}
	}
	sort.Slice(cards, func(i, j int) bool {
		if cards[i].Host != cards[j].Host {
			return cards[i].Host < cards[j].Host
		}
		return cards[i].ID < cards[j].ID
	})
	return cards
}

func formatFleetTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	default:
		return strconv.FormatInt(n, 10)
	}
}

// FormatHostSpendMap formats per-host spend summaries (e.g. "$12.50 · 150.0K tok")
// suitable for core.FactoryInput.HostSpend.
func FormatHostSpendMap(summary HubSpendSummary) map[string]string {
	if len(summary.Hosts) == 0 {
		return nil
	}
	out := make(map[string]string, len(summary.Hosts))
	for _, h := range summary.Hosts {
		host := strings.TrimSpace(core.Sanitize(h.Host))
		if host == "" {
			continue
		}
		label := fmt.Sprintf("$%.2f", h.CostUSD)
		if h.TotalTokens > 0 {
			label += " · " + formatFleetTokens(h.TotalTokens)
		}
		out[host] = label
	}
	return out
}
