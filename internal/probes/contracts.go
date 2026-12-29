// Package probes defines Abacus's versioned inbound JSON contracts for external
// host telemetry bridges such as rex-probes. Decoding these payloads requires
// zero bundled CLI binaries and zero host shell execution, keeping Abacus
// sandbox-safe across terminal, daemon, and Mac App Store builds.
package probes

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	// SchemaQuotaV1 identifies the v1 quota and rate-limit host probe payload.
	SchemaQuotaV1 = "abacus.quota.v1"
	// SchemaSpendV1 identifies the v1 AI spend and token-usage host probe payload.
	SchemaSpendV1 = "abacus.spend.v1"

	// MaxPayloadBytes bounds any inbound probe payload so a misbehaving bridge
	// or script cannot exhaust memory.
	MaxPayloadBytes = 1 << 20 // 1 MiB
)

// Envelope inspects the versioned schema tag of any inbound probe payload.
type Envelope struct {
	Schema string `json:"schema"`
}

// QuotaPayload is the Go representation of docs/schema/v1/probe-quota.schema.json.
type QuotaPayload struct {
	Schema      string         `json:"schema"`
	Probe       string         `json:"probe,omitempty"`
	Source      string         `json:"source,omitempty"`
	Host        string         `json:"host,omitempty"`
	CollectedAt string         `json:"collected_at"`
	TTLSeconds  *int           `json:"ttl_seconds,omitempty"`
	Stale       bool           `json:"stale,omitempty"`
	Error       string         `json:"error,omitempty"`
	Entries     []QuotaEntry   `json:"entries"`
	Meta        map[string]any `json:"meta,omitempty"`
}

// QuotaEntry is one provider/account quota snapshot inside QuotaPayload.
type QuotaEntry struct {
	Provider  string         `json:"provider"`
	Account   string         `json:"account,omitempty"`
	Plan      string         `json:"plan,omitempty"`
	Active    *bool          `json:"active,omitempty"`
	Status    string         `json:"status,omitempty"`
	Host      string         `json:"host,omitempty"`
	UpdatedAt string         `json:"updated_at,omitempty"`
	Windows   []QuotaWindow  `json:"windows"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// QuotaWindow describes one rate-limit or allowance window (for example 5h, 7d, monthly).
type QuotaWindow struct {
	Name          string         `json:"name"`
	WindowMinutes int64          `json:"window_minutes,omitempty"`
	UsedPct       *float64       `json:"used_pct,omitempty"`
	RemainingPct  *float64       `json:"remaining_pct,omitempty"`
	Used          *float64       `json:"used,omitempty"`
	Limit         *float64       `json:"limit,omitempty"`
	Unit          string         `json:"unit,omitempty"`
	ResetsAt      string         `json:"resets_at,omitempty"`
	Pace          *QuotaPace     `json:"pace,omitempty"`
	Meta          map[string]any `json:"meta,omitempty"`
}

// EffectiveUsedPct returns UsedPct when present, or derives it from RemainingPct
// or Used/Limit when available. Returns nil when utilization cannot be determined.
func (w QuotaWindow) EffectiveUsedPct() *float64 {
	if w.UsedPct != nil && isValidNonNeg(*w.UsedPct) {
		v := *w.UsedPct
		return &v
	}
	if w.RemainingPct != nil && isValidNonNeg(*w.RemainingPct) {
		v := 100 - *w.RemainingPct
		if v < 0 {
			v = 0
		}
		return &v
	}
	if w.Used != nil && w.Limit != nil && isValidNonNeg(*w.Used) && isValidNonNeg(*w.Limit) && *w.Limit > 0 {
		v := (*w.Used / *w.Limit) * 100
		return &v
	}
	return nil
}

// QuotaPace holds optional burn-rate and pace projection fields for a window.
type QuotaPace struct {
	ExpectedPct           *float64 `json:"expected_pct,omitempty"`
	AheadOfPace           *bool    `json:"ahead_of_pace,omitempty"`
	WillLastToReset       *bool    `json:"will_last_to_reset,omitempty"`
	ProjectedExhaustionAt string   `json:"projected_exhaustion_at,omitempty"`
	BurnRatePerHour       *float64 `json:"burn_rate_per_hour,omitempty"`
}

// SpendPayload is the Go representation of docs/schema/v1/probe-spend.schema.json.
type SpendPayload struct {
	Schema      string         `json:"schema"`
	Probe       string         `json:"probe,omitempty"`
	Source      string         `json:"source,omitempty"`
	Host        string         `json:"host,omitempty"`
	Currency    string         `json:"currency,omitempty"`
	CollectedAt string         `json:"collected_at"`
	TTLSeconds  *int           `json:"ttl_seconds,omitempty"`
	Stale       bool           `json:"stale,omitempty"`
	Error       string         `json:"error,omitempty"`
	Entries     []SpendEntry   `json:"entries"`
	Totals      *SpendTotals   `json:"totals,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
}

// SpendEntry is one provider/account/model/project spend or token-usage row.
type SpendEntry struct {
	Provider           string         `json:"provider"`
	Account            string         `json:"account,omitempty"`
	Model              string         `json:"model,omitempty"`
	Project            string         `json:"project,omitempty"`
	Repo               string         `json:"repo,omitempty"`
	Host               string         `json:"host,omitempty"`
	Period             string         `json:"period"`
	PeriodStart        string         `json:"period_start,omitempty"`
	PeriodEnd          string         `json:"period_end,omitempty"`
	CostUSD            *float64       `json:"cost_usd,omitempty"`
	Amount             *float64       `json:"amount,omitempty"`
	Currency           string         `json:"currency,omitempty"`
	BudgetUSD          *float64       `json:"budget_usd,omitempty"`
	BurnRateUSDPerHour *float64       `json:"burn_rate_usd_per_hour,omitempty"`
	ProjectedPeriodUSD *float64       `json:"projected_period_usd,omitempty"`
	Tokens             *TokenUsage    `json:"tokens,omitempty"`
	Sessions           *int64         `json:"sessions,omitempty"`
	Requests           *int64         `json:"requests,omitempty"`
	UpdatedAt          string         `json:"updated_at,omitempty"`
	Meta               map[string]any `json:"meta,omitempty"`
}

// SpendTotals holds optional pre-aggregated totals across SpendPayload entries.
type SpendTotals struct {
	Period             string         `json:"period,omitempty"`
	CostUSD            *float64       `json:"cost_usd,omitempty"`
	BudgetUSD          *float64       `json:"budget_usd,omitempty"`
	BurnRateUSDPerHour *float64       `json:"burn_rate_usd_per_hour,omitempty"`
	Tokens             *TokenUsage    `json:"tokens,omitempty"`
	Meta               map[string]any `json:"meta,omitempty"`
}

// TokenUsage holds optional token counts for a spend entry or total.
type TokenUsage struct {
	Input      *int64 `json:"input,omitempty"`
	Output     *int64 `json:"output,omitempty"`
	CacheRead  *int64 `json:"cache_read,omitempty"`
	CacheWrite *int64 `json:"cache_write,omitempty"`
	Reasoning  *int64 `json:"reasoning,omitempty"`
	Total      *int64 `json:"total,omitempty"`
}

// DecodeQuota parses and validates an abacus.quota.v1 JSON payload.
// Unknown fields are ignored to preserve forward compatibility with additive producers.
func DecodeQuota(data []byte) (QuotaPayload, error) {
	if err := checkPayloadSize(data); err != nil {
		return QuotaPayload{}, err
	}
	var p QuotaPayload
	if err := json.Unmarshal(data, &p); err != nil {
		return QuotaPayload{}, fmt.Errorf("decode quota probe: %w", err)
	}
	if err := p.Validate(); err != nil {
		return QuotaPayload{}, err
	}
	return p, nil
}

// DecodeSpend parses and validates an abacus.spend.v1 JSON payload.
// Unknown fields are ignored to preserve forward compatibility with additive producers.
func DecodeSpend(data []byte) (SpendPayload, error) {
	if err := checkPayloadSize(data); err != nil {
		return SpendPayload{}, err
	}
	var p SpendPayload
	if err := json.Unmarshal(data, &p); err != nil {
		return SpendPayload{}, fmt.Errorf("decode spend probe: %w", err)
	}
	if err := p.Validate(); err != nil {
		return SpendPayload{}, err
	}
	return p, nil
}

// DecodeEnvelope peeks the payload's schema field and decodes it into
// QuotaPayload (abacus.quota.v1), SpendPayload (abacus.spend.v1),
// TasksPayload (abacus.tasks.v1), CardPayload (abacus.card.v1), or []CardPayload.
func DecodeEnvelope(data []byte) (any, error) {
	if err := checkPayloadSize(data); err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		return DecodeCards(data)
	}
	var env Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("decode probe envelope: %w", err)
	}
	switch env.Schema {
	case SchemaQuotaV1:
		return DecodeQuota(data)
	case SchemaSpendV1:
		return DecodeSpend(data)
	case SchemaTasksV1:
		return DecodeTasks(data)
	case SchemaCardV1:
		return DecodeCard(data)
	case "":
		return nil, errors.New("probe payload missing required schema field")
	default:
		return nil, fmt.Errorf("unsupported probe schema %q", env.Schema)
	}
}

// Validate checks required fields, timestamps, and numeric bounds of QuotaPayload.
func (p QuotaPayload) Validate() error {
	if p.Schema != SchemaQuotaV1 {
		return fmt.Errorf("quota probe schema must be %q, got %q", SchemaQuotaV1, p.Schema)
	}
	if err := validateRFC3339("collected_at", p.CollectedAt, true); err != nil {
		return err
	}
	if p.TTLSeconds != nil && *p.TTLSeconds < 0 {
		return fmt.Errorf("ttl_seconds must be >= 0, got %d", *p.TTLSeconds)
	}
	if p.Entries == nil {
		return errors.New("quota probe missing required entries array")
	}
	for i, e := range p.Entries {
		if strings.TrimSpace(e.Provider) == "" {
			return fmt.Errorf("entries[%d]: missing required provider", i)
		}
		if err := validateRFC3339(fmt.Sprintf("entries[%d].updated_at", i), e.UpdatedAt, false); err != nil {
			return err
		}
		if e.Windows == nil {
			return fmt.Errorf("entries[%d]: missing required windows array", i)
		}
		for j, w := range e.Windows {
			prefix := fmt.Sprintf("entries[%d].windows[%d]", i, j)
			if strings.TrimSpace(w.Name) == "" {
				return fmt.Errorf("%s: missing required name", prefix)
			}
			if w.WindowMinutes < 0 {
				return fmt.Errorf("%s.window_minutes must be >= 1 when set, got %d", prefix, w.WindowMinutes)
			}
			if err := validateNonNegFloat(prefix+".used_pct", w.UsedPct); err != nil {
				return err
			}
			if err := validateNonNegFloat(prefix+".remaining_pct", w.RemainingPct); err != nil {
				return err
			}
			if err := validateNonNegFloat(prefix+".used", w.Used); err != nil {
				return err
			}
			if err := validateNonNegFloat(prefix+".limit", w.Limit); err != nil {
				return err
			}
			if err := validateRFC3339(prefix+".resets_at", w.ResetsAt, false); err != nil {
				return err
			}
			if w.Pace != nil {
				if err := validateNonNegFloat(prefix+".pace.expected_pct", w.Pace.ExpectedPct); err != nil {
					return err
				}
				if err := validateNonNegFloat(prefix+".pace.burn_rate_per_hour", w.Pace.BurnRatePerHour); err != nil {
					return err
				}
				if err := validateRFC3339(prefix+".pace.projected_exhaustion_at", w.Pace.ProjectedExhaustionAt, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Validate checks required fields, timestamps, and numeric bounds of SpendPayload.
func (p SpendPayload) Validate() error {
	if p.Schema != SchemaSpendV1 {
		return fmt.Errorf("spend probe schema must be %q, got %q", SchemaSpendV1, p.Schema)
	}
	if err := validateRFC3339("collected_at", p.CollectedAt, true); err != nil {
		return err
	}
	if p.TTLSeconds != nil && *p.TTLSeconds < 0 {
		return fmt.Errorf("ttl_seconds must be >= 0, got %d", *p.TTLSeconds)
	}
	if p.Entries == nil {
		return errors.New("spend probe missing required entries array")
	}
	for i, e := range p.Entries {
		prefix := fmt.Sprintf("entries[%d]", i)
		if strings.TrimSpace(e.Provider) == "" {
			return fmt.Errorf("%s: missing required provider", prefix)
		}
		if strings.TrimSpace(e.Period) == "" {
			return fmt.Errorf("%s: missing required period", prefix)
		}
		if err := validateRFC3339(prefix+".period_start", e.PeriodStart, false); err != nil {
			return err
		}
		if err := validateRFC3339(prefix+".period_end", e.PeriodEnd, false); err != nil {
			return err
		}
		if err := validateRFC3339(prefix+".updated_at", e.UpdatedAt, false); err != nil {
			return err
		}
		for name, val := range map[string]*float64{
			".cost_usd":               e.CostUSD,
			".amount":                 e.Amount,
			".budget_usd":             e.BudgetUSD,
			".burn_rate_usd_per_hour": e.BurnRateUSDPerHour,
			".projected_period_usd":   e.ProjectedPeriodUSD,
		} {
			if err := validateNonNegFloat(prefix+name, val); err != nil {
				return err
			}
		}
		if err := validateNonNegInt64(prefix+".sessions", e.Sessions); err != nil {
			return err
		}
		if err := validateNonNegInt64(prefix+".requests", e.Requests); err != nil {
			return err
		}
		if err := validateTokens(prefix+".tokens", e.Tokens); err != nil {
			return err
		}
	}
	if p.Totals != nil {
		for name, val := range map[string]*float64{
			"totals.cost_usd":               p.Totals.CostUSD,
			"totals.budget_usd":             p.Totals.BudgetUSD,
			"totals.burn_rate_usd_per_hour": p.Totals.BurnRateUSDPerHour,
		} {
			if err := validateNonNegFloat(name, val); err != nil {
				return err
			}
		}
		if err := validateTokens("totals.tokens", p.Totals.Tokens); err != nil {
			return err
		}
	}
	return nil
}

func checkPayloadSize(data []byte) error {
	if len(data) == 0 {
		return errors.New("probe payload is empty")
	}
	if len(data) > MaxPayloadBytes {
		return fmt.Errorf("probe payload exceeds %d bytes (%d)", MaxPayloadBytes, len(data))
	}
	return nil
}

func validateRFC3339(field, value string, required bool) error {
	if strings.TrimSpace(value) == "" {
		if required {
			return fmt.Errorf("missing required %s", field)
		}
		return nil
	}
	if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
		return fmt.Errorf("%s must be RFC 3339: %w", field, err)
	}
	return nil
}

func isValidNonNeg(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func validateNonNegFloat(field string, v *float64) error {
	if v == nil {
		return nil
	}
	if !isValidNonNeg(*v) {
		return fmt.Errorf("%s must be a finite number >= 0, got %v", field, *v)
	}
	return nil
}

func validateNonNegInt64(field string, v *int64) error {
	if v == nil {
		return nil
	}
	if *v < 0 {
		return fmt.Errorf("%s must be >= 0, got %d", field, *v)
	}
	return nil
}

func validateTokens(prefix string, t *TokenUsage) error {
	if t == nil {
		return nil
	}
	for name, val := range map[string]*int64{
		".input":       t.Input,
		".output":      t.Output,
		".cache_read":  t.CacheRead,
		".cache_write": t.CacheWrite,
		".reasoning":   t.Reasoning,
		".total":       t.Total,
	} {
		if err := validateNonNegInt64(prefix+name, val); err != nil {
			return err
		}
	}
	return nil
}
