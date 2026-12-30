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
	return decodeQuotaUnchecked(data)
}

func decodeQuotaUnchecked(data []byte) (QuotaPayload, error) {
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
	return decodeSpendUnchecked(data)
}

func decodeSpendUnchecked(data []byte) (SpendPayload, error) {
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
		return decodeCardsUnchecked(data)
	}
	if schema, ok := peekTopLevelSchema(trimmed); ok {
		switch schema {
		case SchemaQuotaV1:
			return decodeQuotaUnchecked(data)
		case SchemaSpendV1:
			return decodeSpendUnchecked(data)
		case SchemaTasksV1:
			return decodeTasksUnchecked(data)
		case SchemaCardV1:
			return decodeCardUnchecked(data)
		}
	}
	var env Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("decode probe envelope: %w", err)
	}
	switch env.Schema {
	case SchemaQuotaV1:
		return decodeQuotaUnchecked(data)
	case SchemaSpendV1:
		return decodeSpendUnchecked(data)
	case SchemaTasksV1:
		return decodeTasksUnchecked(data)
	case SchemaCardV1:
		return decodeCardUnchecked(data)
	case "":
		return nil, errors.New("probe payload missing required schema field")
	default:
		return nil, fmt.Errorf("unsupported probe schema %q", env.Schema)
	}
}

// peekTopLevelSchema scans top-level keys of a JSON object without reflection or allocations so
// DecodeEnvelope avoids parsing valid probe payloads twice. Any escaped, duplicate, non-string, or
// syntactically suspicious input returns ok=false so DecodeEnvelope falls back to json.Unmarshal.
func peekTopLevelSchema(b []byte) (string, bool) {
	n := len(b)
	i := skipJSONWS(b, 0)
	if i >= n || b[i] != '{' {
		return "", false
	}
	i = skipJSONWS(b, i+1)
	if i >= n {
		return "", false
	}
	if b[i] == '}' {
		return "", false
	}

	var schema string
	seenSchema := false
	for {
		keyStart, keyEnd, next, ok := scanPlainJSONString(b, i)
		if !ok {
			return "", false
		}
		i = skipJSONWS(b, next)
		if i >= n || b[i] != ':' {
			return "", false
		}
		i = skipJSONWS(b, i+1)
		if i >= n {
			return "", false
		}

		key := b[keyStart:keyEnd]
		if isSchemaKey(key) {
			if seenSchema {
				return "", false
			}
			valStart, valEnd, valNext, ok := scanPlainJSONString(b, i)
			if !ok {
				return "", false
			}
			seenSchema = true
			schema = string(b[valStart:valEnd])
			i = valNext
		} else {
			nextIdx := skipJSONValue(b, i)
			if nextIdx < 0 {
				return "", false
			}
			i = nextIdx
		}

		i = skipJSONWS(b, i)
		if i >= n {
			return "", false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			if skipJSONWS(b, i+1) != n {
				return "", false
			}
			return schema, seenSchema
		}
		return "", false
	}
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// scanPlainJSONString scans a JSON string literal with no escapes or control characters.
func scanPlainJSONString(b []byte, i int) (start, end, next int, ok bool) {
	if i >= len(b) || b[i] != '"' {
		return 0, 0, 0, false
	}
	i++
	start = i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return start, i, i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return 0, 0, 0, false
		}
		i++
	}
	return 0, 0, 0, false
}

func scanAnyJSONString(b []byte, i int) int {
	if i >= len(b) || b[i] != '"' {
		return -1
	}
	i++
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return i + 1
		}
		if c == '\\' {
			i += 2
			if i > len(b) {
				return -1
			}
			continue
		}
		if c < 0x20 {
			return -1
		}
		i++
	}
	return -1
}

func skipJSONValue(b []byte, i int) int {
	if i >= len(b) {
		return -1
	}
	switch b[i] {
	case '"':
		return scanAnyJSONString(b, i)
	case '{', '[':
		depth := 1
		i++
		for i < len(b) && depth > 0 {
			switch b[i] {
			case '"':
				next := scanAnyJSONString(b, i)
				if next < 0 {
					return -1
				}
				i = next
			case '{', '[':
				depth++
				i++
			case '}', ']':
				depth--
				i++
			default:
				i++
			}
		}
		if depth != 0 {
			return -1
		}
		return i
	default:
		start := i
		for i < len(b) {
			switch b[i] {
			case ' ', '\t', '\n', '\r', ',', '}', ']', ':', '"', '{', '[':
				if i == start {
					return -1
				}
				return i
			default:
				i++
			}
		}
		if i == start {
			return -1
		}
		return i
	}
}

func isSchemaKey(b []byte) bool {
	if len(b) != 6 {
		return false
	}
	return (b[0]|0x20) == 's' &&
		(b[1]|0x20) == 'c' &&
		(b[2]|0x20) == 'h' &&
		(b[3]|0x20) == 'e' &&
		(b[4]|0x20) == 'm' &&
		(b[5]|0x20) == 'a'
}

// Validate checks required fields, timestamps, and numeric bounds of QuotaPayload.
func (p QuotaPayload) Validate() error {
	if p.Schema != SchemaQuotaV1 {
		return fmt.Errorf("quota probe schema must be %q, got %q", SchemaQuotaV1, p.Schema)
	}
	if !isValidRFC3339(p.CollectedAt) {
		if err := validateRFC3339("collected_at", p.CollectedAt, true); err != nil {
			return err
		}
	}
	if p.TTLSeconds != nil && *p.TTLSeconds < 0 {
		return fmt.Errorf("ttl_seconds must be >= 0, got %d", *p.TTLSeconds)
	}
	if p.Entries == nil {
		return errors.New("quota probe missing required entries array")
	}
	for i := range p.Entries {
		e := &p.Entries[i]
		if isBlank(e.Provider) {
			return fmt.Errorf("entries[%d]: missing required provider", i)
		}
		if e.UpdatedAt != "" && !isValidRFC3339(e.UpdatedAt) {
			if err := validateRFC3339(fmt.Sprintf("entries[%d].updated_at", i), e.UpdatedAt, false); err != nil {
				return err
			}
		}
		if e.Windows == nil {
			return fmt.Errorf("entries[%d]: missing required windows array", i)
		}
		for j := range e.Windows {
			w := &e.Windows[j]
			if isBlank(w.Name) {
				return fmt.Errorf("entries[%d].windows[%d]: missing required name", i, j)
			}
			if w.WindowMinutes < 0 {
				return fmt.Errorf("entries[%d].windows[%d].window_minutes must be >= 1 when set, got %d", i, j, w.WindowMinutes)
			}
			if w.UsedPct != nil && !isValidNonNeg(*w.UsedPct) {
				return fmt.Errorf("entries[%d].windows[%d].used_pct must be a finite number >= 0, got %v", i, j, *w.UsedPct)
			}
			if w.RemainingPct != nil && !isValidNonNeg(*w.RemainingPct) {
				return fmt.Errorf("entries[%d].windows[%d].remaining_pct must be a finite number >= 0, got %v", i, j, *w.RemainingPct)
			}
			if w.Used != nil && !isValidNonNeg(*w.Used) {
				return fmt.Errorf("entries[%d].windows[%d].used must be a finite number >= 0, got %v", i, j, *w.Used)
			}
			if w.Limit != nil && !isValidNonNeg(*w.Limit) {
				return fmt.Errorf("entries[%d].windows[%d].limit must be a finite number >= 0, got %v", i, j, *w.Limit)
			}
			if w.ResetsAt != "" && !isValidRFC3339(w.ResetsAt) {
				if err := validateRFC3339(fmt.Sprintf("entries[%d].windows[%d].resets_at", i, j), w.ResetsAt, false); err != nil {
					return err
				}
			}
			if w.Pace != nil {
				if w.Pace.ExpectedPct != nil && !isValidNonNeg(*w.Pace.ExpectedPct) {
					return fmt.Errorf("entries[%d].windows[%d].pace.expected_pct must be a finite number >= 0, got %v", i, j, *w.Pace.ExpectedPct)
				}
				if w.Pace.BurnRatePerHour != nil && !isValidNonNeg(*w.Pace.BurnRatePerHour) {
					return fmt.Errorf("entries[%d].windows[%d].pace.burn_rate_per_hour must be a finite number >= 0, got %v", i, j, *w.Pace.BurnRatePerHour)
				}
				if w.Pace.ProjectedExhaustionAt != "" && !isValidRFC3339(w.Pace.ProjectedExhaustionAt) {
					if err := validateRFC3339(fmt.Sprintf("entries[%d].windows[%d].pace.projected_exhaustion_at", i, j), w.Pace.ProjectedExhaustionAt, false); err != nil {
						return err
					}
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
	if !isValidRFC3339(p.CollectedAt) {
		if err := validateRFC3339("collected_at", p.CollectedAt, true); err != nil {
			return err
		}
	}
	if p.TTLSeconds != nil && *p.TTLSeconds < 0 {
		return fmt.Errorf("ttl_seconds must be >= 0, got %d", *p.TTLSeconds)
	}
	if p.Entries == nil {
		return errors.New("spend probe missing required entries array")
	}
	for i := range p.Entries {
		e := &p.Entries[i]
		if isBlank(e.Provider) {
			return fmt.Errorf("entries[%d]: missing required provider", i)
		}
		if isBlank(e.Period) {
			return fmt.Errorf("entries[%d]: missing required period", i)
		}
		if e.PeriodStart != "" && !isValidRFC3339(e.PeriodStart) {
			if err := validateRFC3339(fmt.Sprintf("entries[%d].period_start", i), e.PeriodStart, false); err != nil {
				return err
			}
		}
		if e.PeriodEnd != "" && !isValidRFC3339(e.PeriodEnd) {
			if err := validateRFC3339(fmt.Sprintf("entries[%d].period_end", i), e.PeriodEnd, false); err != nil {
				return err
			}
		}
		if e.UpdatedAt != "" && !isValidRFC3339(e.UpdatedAt) {
			if err := validateRFC3339(fmt.Sprintf("entries[%d].updated_at", i), e.UpdatedAt, false); err != nil {
				return err
			}
		}
		if e.CostUSD != nil && !isValidNonNeg(*e.CostUSD) {
			return fmt.Errorf("entries[%d].cost_usd must be a finite number >= 0, got %v", i, *e.CostUSD)
		}
		if e.Amount != nil && !isValidNonNeg(*e.Amount) {
			return fmt.Errorf("entries[%d].amount must be a finite number >= 0, got %v", i, *e.Amount)
		}
		if e.BudgetUSD != nil && !isValidNonNeg(*e.BudgetUSD) {
			return fmt.Errorf("entries[%d].budget_usd must be a finite number >= 0, got %v", i, *e.BudgetUSD)
		}
		if e.BurnRateUSDPerHour != nil && !isValidNonNeg(*e.BurnRateUSDPerHour) {
			return fmt.Errorf("entries[%d].burn_rate_usd_per_hour must be a finite number >= 0, got %v", i, *e.BurnRateUSDPerHour)
		}
		if e.ProjectedPeriodUSD != nil && !isValidNonNeg(*e.ProjectedPeriodUSD) {
			return fmt.Errorf("entries[%d].projected_period_usd must be a finite number >= 0, got %v", i, *e.ProjectedPeriodUSD)
		}
		if e.Sessions != nil && *e.Sessions < 0 {
			return fmt.Errorf("entries[%d].sessions must be >= 0, got %d", i, *e.Sessions)
		}
		if e.Requests != nil && *e.Requests < 0 {
			return fmt.Errorf("entries[%d].requests must be >= 0, got %d", i, *e.Requests)
		}
		if suffix, val, bad := invalidTokenField(e.Tokens); bad {
			return fmt.Errorf("entries[%d].tokens%s must be >= 0, got %d", i, suffix, val)
		}
	}
	if p.Totals != nil {
		if p.Totals.CostUSD != nil && !isValidNonNeg(*p.Totals.CostUSD) {
			return fmt.Errorf("totals.cost_usd must be a finite number >= 0, got %v", *p.Totals.CostUSD)
		}
		if p.Totals.BudgetUSD != nil && !isValidNonNeg(*p.Totals.BudgetUSD) {
			return fmt.Errorf("totals.budget_usd must be a finite number >= 0, got %v", *p.Totals.BudgetUSD)
		}
		if p.Totals.BurnRateUSDPerHour != nil && !isValidNonNeg(*p.Totals.BurnRateUSDPerHour) {
			return fmt.Errorf("totals.burn_rate_usd_per_hour must be a finite number >= 0, got %v", *p.Totals.BurnRateUSDPerHour)
		}
		if suffix, val, bad := invalidTokenField(p.Totals.Tokens); bad {
			return fmt.Errorf("totals.tokens%s must be >= 0, got %d", suffix, val)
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

func isBlank(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return strings.TrimSpace(s) == ""
		}
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\v' && c != '\f' {
			return false
		}
	}
	return true
}

func isValidRFC3339(value string) bool {
	_, _, _, _, _, _, _, _, _, ok := parseRFC3339Parts(value)
	return ok
}

func parseRFC3339Fast(value string) (time.Time, bool) {
	y, mo, d, h, m, sec, nsec, off, isUTC, ok := parseRFC3339Parts(value)
	if !ok {
		return time.Time{}, false
	}
	loc := time.UTC
	if !isUTC {
		loc = time.FixedZone("", off)
	}
	return time.Date(y, time.Month(mo), d, h, m, sec, nsec, loc), true
}

// parseRFC3339Parts strictly validates canonical RFC 3339 timestamps accepted by time.RFC3339Nano
// (YYYY-MM-DDTHH:MM:SS[.frac]{Z|[+-]HH:MM}) without allocating or running layout parsing.
func parseRFC3339Parts(s string) (year, month, day, hour, min, sec, nsec, tzOff int, isUTC, ok bool) {
	if len(s) < 20 || s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		return
	}
	y1, ok1 := parse2Digits(s, 0)
	y2, ok2 := parse2Digits(s, 2)
	mo, ok3 := parse2Digits(s, 5)
	d, ok4 := parse2Digits(s, 8)
	h, ok5 := parse2Digits(s, 11)
	m, ok6 := parse2Digits(s, 14)
	sc, ok7 := parse2Digits(s, 17)
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7) {
		return
	}
	y := y1*100 + y2
	if mo < 1 || mo > 12 || d < 1 || d > daysInMonth(y, mo) || h > 23 || m > 59 || sc > 59 {
		return
	}
	i := 19
	ns := 0
	if i < len(s) && s[i] == '.' {
		i++
		fracStart := i
		scale := 100_000_000
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			if i-fracStart >= 9 {
				return
			}
			ns += int(s[i]-'0') * scale
			scale /= 10
			i++
		}
		if i == fracStart {
			return
		}
	}
	if i == len(s)-1 && s[i] == 'Z' {
		return y, mo, d, h, m, sc, ns, 0, true, true
	}
	if i+6 == len(s) && (s[i] == '+' || s[i] == '-') && s[i+3] == ':' {
		tzH, okH := parse2Digits(s, i+1)
		tzM, okM := parse2Digits(s, i+4)
		if !okH || !okM || tzH > 23 || tzM > 59 {
			return
		}
		off := (tzH*60 + tzM) * 60
		if s[i] == '-' {
			off = -off
		}
		return y, mo, d, h, m, sc, ns, off, false, true
	}
	return
}

func parse2Digits(s string, i int) (int, bool) {
	c0, c1 := s[i]-'0', s[i+1]-'0'
	if c0 > 9 || c1 > 9 {
		return 0, false
	}
	return int(c0)*10 + int(c1), true
}

func daysInMonth(year, month int) int {
	switch month {
	case 4, 6, 9, 11:
		return 30
	case 2:
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			return 29
		}
		return 28
	default:
		return 31
	}
}

func validateRFC3339(field, value string, required bool) error {
	if isValidRFC3339(value) {
		return nil
	}
	if isBlank(value) {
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

func invalidTokenField(t *TokenUsage) (string, int64, bool) {
	if t == nil {
		return "", 0, false
	}
	if t.Input != nil && *t.Input < 0 {
		return ".input", *t.Input, true
	}
	if t.Output != nil && *t.Output < 0 {
		return ".output", *t.Output, true
	}
	if t.CacheRead != nil && *t.CacheRead < 0 {
		return ".cache_read", *t.CacheRead, true
	}
	if t.CacheWrite != nil && *t.CacheWrite < 0 {
		return ".cache_write", *t.CacheWrite, true
	}
	if t.Reasoning != nil && *t.Reasoning < 0 {
		return ".reasoning", *t.Reasoning, true
	}
	if t.Total != nil && *t.Total < 0 {
		return ".total", *t.Total, true
	}
	return "", 0, false
}
