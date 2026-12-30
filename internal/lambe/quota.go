package lambe

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	cswapShortWindowMinutes = 300
	cswapLongWindowMinutes  = 10080
)

// Quota queries GET /api/v1/quota across all discovered local Lambe descriptors
// and explicitly configured Tailscale peers concurrently (bounded at
// maxConcurrentSources). Sources that are unreachable or do not yet implement
// /api/v1/quota are skipped cleanly without failing healthy hosts.
func (m *Module) Quota(ctx context.Context, includeSpend bool) ([]QuotaResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	srcs := m.quotaSources(ctx)
	if len(srcs) == 0 {
		return nil, nil
	}
	type result struct {
		q  QuotaResponse
		ok bool
	}
	results := make([]result, len(srcs))
	sem := make(chan struct{}, maxConcurrentSources)
	var wg sync.WaitGroup
sourcesLoop:
	for i := range srcs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break sourcesLoop
		}
		wg.Add(1)
		go func(i int) {
			defer func() {
				<-sem
				wg.Done()
			}()
			q, err := m.readSourceQuota(ctx, srcs[i], includeSpend)
			if err == nil {
				results[i] = result{q: q, ok: true}
			}
		}(i)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]QuotaResponse, 0, len(results))
	for _, r := range results {
		if r.ok {
			out = append(out, r.q)
		}
	}
	return out, nil
}

// QuotaRateLimits reads cached host cswap quota over Lambe's HTTP/Tailscale
// state API and converts it into deduplicated core.RateLimit entries (keeping
// the freshest reading per account across hosts). Returns nil when no stateapi
// host exposes available cswap quota so CLI callers may fall back gracefully.
func (m *Module) QuotaRateLimits(ctx context.Context) ([]core.RateLimit, error) {
	resps, err := m.Quota(ctx, false)
	if err != nil || len(resps) == 0 {
		return nil, err
	}
	type acctKey struct {
		harness string
		account string
	}
	type keyed struct {
		limit core.RateLimit
		ts    time.Time
		order int
	}
	byAccount := make(map[acctKey]keyed, len(resps))
	seq := 0
	for _, q := range resps {
		for _, rl := range QuotaToRateLimits(q, "") {
			key := acctKey{harness: strings.ToLower(rl.Harness), account: strings.ToLower(rl.Account)}
			ts, _ := time.Parse(time.RFC3339, rl.UpdatedAt)
			prev, exists := byAccount[key]
			if !exists || ts.After(prev.ts) {
				byAccount[key] = keyed{limit: rl, ts: ts, order: seq}
				seq++
			}
		}
	}
	if len(byAccount) == 0 {
		return nil, nil
	}
	items := make([]keyed, 0, len(byAccount))
	for _, v := range byAccount {
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].limit.Account != items[j].limit.Account {
			return items[i].limit.Account < items[j].limit.Account
		}
		return items[i].order < items[j].order
	})
	out := make([]core.RateLimit, len(items))
	for i, it := range items {
		out[i] = it.limit
	}
	return out, nil
}

func (m *Module) quotaSources(ctx context.Context) []stateSource {
	if m.o.Demo {
		return nil
	}
	var descs []Descriptor
	if dir := m.stateDir(ctx); dir != "" {
		opts := DiscoverOptions{
			StateDir: dir,
			Selector: m.selector(),
			Identity: m.o.Identity,
			PidAlive: m.o.PidAlive,
		}
		if all := DiscoverAll(opts); len(all) > 0 {
			descs = all
		}
	}
	peers, _ := m.loadPeers()
	srcs := make([]stateSource, 0, len(descs)+len(peers))
	for i := range descs {
		srcs = append(srcs, stateSource{desc: &descs[i]})
	}
	for i := range peers {
		srcs = append(srcs, stateSource{peer: &peers[i]})
	}
	return srcs
}

func (m *Module) readSourceQuota(ctx context.Context, s stateSource, includeSpend bool) (QuotaResponse, error) {
	var (
		c        *Client
		err      error
		peerName string
	)
	if s.peer != nil {
		peerName = s.peer.Name
		c, err = NewPeerClient(*s.peer, m.o.Timeout)
	} else {
		c, err = NewClient(*s.desc, m.o.Timeout)
	}
	if err != nil {
		return QuotaResponse{}, err
	}
	q, err := c.Quota(ctx, includeSpend)
	if err != nil {
		return QuotaResponse{}, err
	}
	if q.Daemon.Machine == "" && peerName != "" {
		q.Daemon.Machine = peerName
	}
	return q, nil
}

// QuotaToRateLimits converts one Lambe GET /api/v1/quota response into
// sanitized core.RateLimit entries preserving pace projection fields.
func QuotaToRateLimits(q QuotaResponse, fallbackHost string) []core.RateLimit {
	if !q.Cswap.Available || len(q.Cswap.Accounts) == 0 {
		return nil
	}
	host := strings.TrimSpace(core.Sanitize(q.Daemon.Machine))
	if host == "" {
		host = strings.TrimSpace(core.Sanitize(fallbackHost))
	}
	out := make([]core.RateLimit, 0, len(q.Cswap.Accounts))
	for _, a := range q.Cswap.Accounts {
		if (a.FiveHour == nil || a.FiveHour.Pct == nil) && (a.SevenDay == nil || a.SevenDay.Pct == nil) {
			continue
		}
		account := strings.TrimSpace(core.Sanitize(a.Alias))
		if account == "" {
			account = strings.TrimSpace(core.Sanitize(a.Email))
		}
		if account == "" {
			account = "account"
		}
		updated := normalizeQuotaTS(a.UsageFetchedAt)
		if updated == "" {
			updated = normalizeQuotaTS(q.Cswap.AsOf)
		}
		if updated == "" {
			updated = normalizeQuotaTS(q.AsOf)
		}
		rl := core.RateLimit{
			Harness:            core.HarnessClaude,
			Account:            account,
			Plan:               strings.TrimSpace(core.Sanitize(a.Plan)),
			ShortWindowMinutes: cswapShortWindowMinutes,
			LongWindowMinutes:  cswapLongWindowMinutes,
			SourceHost:         host,
			UpdatedAt:          updated,
		}
		if a.FiveHour != nil {
			rl.FiveHourPct = validPctPtr(a.FiveHour.Pct)
			rl.FiveHourResets = normalizeQuotaTS(a.FiveHour.ResetsAt)
			rl.FiveHourExpectedPct = validPctPtr(a.FiveHour.ExpectedPct)
			rl.FiveHourAheadOfPace = copyBoolPtr(a.FiveHour.AheadOfPace)
			rl.FiveHourWillLast = copyBoolPtr(a.FiveHour.WillLastToReset)
			rl.FiveHourExhaustionAt = normalizeQuotaTS(a.FiveHour.ProjectedExhaustionAt)
		}
		if a.SevenDay != nil {
			rl.SevenDayPct = validPctPtr(a.SevenDay.Pct)
			rl.SevenDayResets = normalizeQuotaTS(a.SevenDay.ResetsAt)
			rl.SevenDayExpectedPct = validPctPtr(a.SevenDay.ExpectedPct)
			rl.SevenDayAheadOfPace = copyBoolPtr(a.SevenDay.AheadOfPace)
			rl.SevenDayWillLast = copyBoolPtr(a.SevenDay.WillLastToReset)
			rl.SevenDayExhaustionAt = normalizeQuotaTS(a.SevenDay.ProjectedExhaustionAt)
		}
		if rl.FiveHourPct == nil && rl.SevenDayPct == nil {
			continue
		}
		out = append(out, rl)
	}
	return out
}

func validPctPtr(p *float64) *float64 {
	if p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 0 || *p > 1000 {
		return nil
	}
	v := *p
	return &v
}

func copyBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func normalizeQuotaTS(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return ""
}
