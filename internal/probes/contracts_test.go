package probes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const schemaDir = "../../docs/schema/v1"

func loadSchemaDoc(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(schemaDir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return doc
}

func TestCheckedInProbeSchemasAreDraft202012AndOpen(t *testing.T) {
	cases := []struct {
		file       string
		wantSchema string
	}{
		{"probe-quota.schema.json", SchemaQuotaV1},
		{"probe-spend.schema.json", SchemaSpendV1},
		{"probe-card.schema.json", SchemaCardV1},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			doc := loadSchemaDoc(t, tc.file)
			if got := doc["$schema"]; got != "https://json-schema.org/draft/2020-12/schema" {
				t.Errorf("$schema = %v, want draft 2020-12", got)
			}
			if got := doc["title"]; got != tc.wantSchema {
				t.Errorf("title = %v, want %s", got, tc.wantSchema)
			}
			props, _ := doc["properties"].(map[string]any)
			schemaProp, _ := props["schema"].(map[string]any)
			if got := schemaProp["const"]; got != tc.wantSchema {
				t.Errorf("properties.schema.const = %v, want %s", got, tc.wantSchema)
			}
			assertNoAdditionalPropertiesFalse(t, doc, "$")
		})
	}
}

func assertNoAdditionalPropertiesFalse(t *testing.T, node any, path string) {
	t.Helper()
	switch v := node.(type) {
	case map[string]any:
		if ap, ok := v["additionalProperties"]; ok {
			if b, isBool := ap.(bool); isBool && !b {
				t.Errorf("%s sets additionalProperties: false; probe schemas must remain open", path)
			}
		}
		for k, child := range v {
			assertNoAdditionalPropertiesFalse(t, child, path+"."+k)
		}
	case []any:
		for i, child := range v {
			assertNoAdditionalPropertiesFalse(t, child, fmt.Sprintf("%s[%d]", path, i))
		}
	}
}

func TestRealisticQuotaPayloadsMatchSchemaAndDecode(t *testing.T) {
	schema := loadSchemaDoc(t, "probe-quota.schema.json")
	now := time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)

	cswapJSON := `{
		"schema": "abacus.quota.v1",
		"probe": "cswap",
		"source": "cswap status --json",
		"host": "macmini-andrew",
		"collected_at": "2026-12-28T21:58:00Z",
		"ttl_seconds": 60,
		"future_field": "ignored-safely",
		"meta": {"cswap_version": "0.9.1"},
		"entries": [
			{
				"provider": "claude",
				"account": "work",
				"plan": "max",
				"active": true,
				"status": "ok",
				"updated_at": "2026-12-28T21:57:30Z",
				"windows": [
					{
						"name": "5h",
						"window_minutes": 300,
						"used_pct": 42.5,
						"unit": "percent",
						"resets_at": "2026-12-29T01:00:00Z",
						"pace": {
							"expected_pct": 35.0,
							"ahead_of_pace": true,
							"will_last_to_reset": true,
							"projected_exhaustion_at": "2026-12-29T02:15:00Z",
							"burn_rate_per_hour": 14.2
						}
					},
					{
						"name": "7d",
						"window_minutes": 10080,
						"used_pct": 61.0,
						"resets_at": "2027-01-02T00:00:00Z",
						"pace": {
							"expected_pct": 55.0,
							"ahead_of_pace": true,
							"will_last_to_reset": false
						}
					}
				],
				"meta": {"email": "work@example.com"}
			}
		]
	}`

	codexbarJSON := `{
		"schema": "abacus.quota.v1",
		"probe": "codexbar",
		"host": "nucbox",
		"collected_at": "2026-12-28T21:59:00Z",
		"entries": [
			{
				"provider": "codex",
				"account": "personal",
				"windows": [
					{"name": "5h", "remaining_pct": 72.5, "resets_at": "2026-12-29T00:30:00Z"},
					{"name": "monthly", "used": 250, "limit": 1000, "unit": "requests"}
				]
			}
		]
	}`

	for name, raw := range map[string]string{"cswap": cswapJSON, "codexbar": codexbarJSON} {
		t.Run(name, func(t *testing.T) {
			var doc any
			if err := json.Unmarshal([]byte(raw), &doc); err != nil {
				t.Fatal(err)
			}
			if errs := validateAgainstSchema(schema, schema, doc, "$"); len(errs) > 0 {
				t.Fatalf("schema errors:\n%s", strings.Join(errs, "\n"))
			}
			env, err := DecodeEnvelope([]byte(raw))
			if err != nil {
				t.Fatalf("DecodeEnvelope: %v", err)
			}
			q, ok := env.(QuotaPayload)
			if !ok {
				t.Fatalf("DecodeEnvelope returned %T, want QuotaPayload", env)
			}
			limits := QuotaToRateLimits(q, "fallback", now)
			if len(limits) != 1 {
				t.Fatalf("got %d rate limits, want 1", len(limits))
			}
			rl := limits[0]
			if rl.Stale {
				t.Errorf("expected fresh reading, got stale")
			}
			if name == "cswap" {
				if rl.FiveHourPct == nil || *rl.FiveHourPct != 42.5 {
					t.Errorf("5h pct = %v, want 42.5", rl.FiveHourPct)
				}
				if rl.SevenDayPct == nil || *rl.SevenDayPct != 61.0 {
					t.Errorf("7d pct = %v, want 61.0", rl.SevenDayPct)
				}
				if rl.FiveHourAheadOfPace == nil || !*rl.FiveHourAheadOfPace {
					t.Errorf("5h ahead_of_pace = %v, want true", rl.FiveHourAheadOfPace)
				}
				if rl.SourceHost != "macmini-andrew" {
					t.Errorf("source_host = %q, want macmini-andrew", rl.SourceHost)
				}
				if q.Meta["cswap_version"] != "0.9.1" {
					t.Errorf("top-level meta lost: %#v", q.Meta)
				}
			}
			if name == "codexbar" {
				if rl.FiveHourPct == nil || *rl.FiveHourPct != 27.5 {
					t.Errorf("derived 5h pct = %v, want 27.5 (from remaining_pct 72.5)", rl.FiveHourPct)
				}
				if rl.SevenDayPct == nil || *rl.SevenDayPct != 25.0 {
					t.Errorf("derived monthly pct = %v, want 25.0 (from 250/1000)", rl.SevenDayPct)
				}
				if rl.LongWindowMinutes != 30*24*60 {
					t.Errorf("long_window_minutes = %d, want %d", rl.LongWindowMinutes, 30*24*60)
				}
			}
		})
	}
}

func TestRealisticSpendPayloadsMatchSchemaAndDecode(t *testing.T) {
	schema := loadSchemaDoc(t, "probe-spend.schema.json")

	ccusageJSON := `{
		"schema": "abacus.spend.v1",
		"probe": "ccusage",
		"source": "ccusage daily --json",
		"host": "nucbox",
		"currency": "USD",
		"collected_at": "2026-12-28T21:55:00Z",
		"ttl_seconds": 120,
		"entries": [
			{
				"provider": "claude",
				"model": "claude-opus-4-6",
				"project": "abacus",
				"period": "2026-12-28",
				"cost_usd": 12.45,
				"budget_usd": 50.0,
				"burn_rate_usd_per_hour": 2.1,
				"tokens": {
					"input": 120000,
					"output": 45000,
					"cache_read": 900000,
					"cache_write": 80000,
					"total": 1145000
				},
				"sessions": 4,
				"requests": 87,
				"meta": {"billing_mode": "api"}
			}
		],
		"totals": {
			"period": "today",
			"cost_usd": 12.45,
			"tokens": {"total": 1145000}
		},
		"ext_unknown_ok": [1, 2, 3]
	}`

	customScriptJSON := `{
		"schema": "abacus.spend.v1",
		"probe": "custom-token-probe",
		"collected_at": "2026-12-28T21:55:00Z",
		"entries": [
			{
				"provider": "openrouter",
				"period": "session",
				"amount": 3.25,
				"currency": "EUR",
				"tokens": {"total": 50000}
			}
		]
	}`

	for name, raw := range map[string]string{"ccusage": ccusageJSON, "custom": customScriptJSON} {
		t.Run(name, func(t *testing.T) {
			var doc any
			if err := json.Unmarshal([]byte(raw), &doc); err != nil {
				t.Fatal(err)
			}
			if errs := validateAgainstSchema(schema, schema, doc, "$"); len(errs) > 0 {
				t.Fatalf("schema errors:\n%s", strings.Join(errs, "\n"))
			}
			env, err := DecodeEnvelope([]byte(raw))
			if err != nil {
				t.Fatalf("DecodeEnvelope: %v", err)
			}
			sp, ok := env.(SpendPayload)
			if !ok {
				t.Fatalf("DecodeEnvelope returned %T, want SpendPayload", env)
			}
			if len(sp.Entries) != 1 {
				t.Fatalf("got %d entries, want 1", len(sp.Entries))
			}
		})
	}
}

func TestQuotaToRateLimitsSanitizesAndMarksStale(t *testing.T) {
	now := time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)
	pct := 96.0
	p := QuotaPayload{
		Schema:      SchemaQuotaV1,
		Host:        "mac\x1b[31mmini\n",
		CollectedAt: "2026-12-28T21:00:00Z", // 1 hour old -> stale
		Entries: []QuotaEntry{
			{
				Provider: "claude\x07",
				Account:  "work\x1b[0m",
				Windows:  []QuotaWindow{{Name: "7d", UsedPct: &pct}},
			},
			{
				Provider: "empty",
				Windows:  []QuotaWindow{{Name: "5h"}}, // no measurement -> skipped
			},
		},
	}
	limits := QuotaToRateLimits(p, "", now)
	if len(limits) != 1 {
		t.Fatalf("got %d limits, want 1", len(limits))
	}
	rl := limits[0]
	if !rl.Stale {
		t.Error("expected 1h-old reading to be marked stale")
	}
	if strings.ContainsAny(rl.SourceHost+rl.Harness+rl.Account, "\x1b\x07\n") {
		t.Errorf("control characters leaked into sanitized RateLimit: %+v", rl)
	}
	if rl.FiveHourPct != nil || rl.SevenDayPct == nil || *rl.SevenDayPct != 96.0 {
		t.Errorf("single 7d window should populate SevenDayPct only, got 5h=%v 7d=%v", rl.FiveHourPct, rl.SevenDayPct)
	}
}

func TestDecodeRejectsInvalidPayloads(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"empty", nil, "empty"},
		{"oversized", bytes.Repeat([]byte(" "), MaxPayloadBytes+1), "exceeds"},
		{"missing schema", []byte(`{"collected_at":"2026-12-28T22:00:00Z","entries":[]}`), "missing required schema"},
		{"unsupported schema", []byte(`{"schema":"abacus.quota.v99","collected_at":"2026-12-28T22:00:00Z","entries":[]}`), "unsupported probe schema"},
		{"bad timestamp", []byte(`{"schema":"abacus.quota.v1","collected_at":"not-a-date","entries":[]}`), "RFC 3339"},
		{"missing entries", []byte(`{"schema":"abacus.quota.v1","collected_at":"2026-12-28T22:00:00Z"}`), "entries"},
		{"negative used_pct", []byte(`{"schema":"abacus.quota.v1","collected_at":"2026-12-28T22:00:00Z","entries":[{"provider":"claude","windows":[{"name":"5h","used_pct":-1}]}]}`), "used_pct"},
		{"negative cost", []byte(`{"schema":"abacus.spend.v1","collected_at":"2026-12-28T22:00:00Z","entries":[{"provider":"claude","period":"today","cost_usd":-5}]}`), "cost_usd"},
		{"missing period", []byte(`{"schema":"abacus.spend.v1","collected_at":"2026-12-28T22:00:00Z","entries":[{"provider":"claude"}]}`), "period"},
		{"negative tokens", []byte(`{"schema":"abacus.spend.v1","collected_at":"2026-12-28T22:00:00Z","entries":[{"provider":"claude","period":"today","tokens":{"total":-10}}]}`), "tokens.total"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeEnvelope(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("DecodeEnvelope error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

// validateAgainstSchema is a lightweight Draft 2020-12 subset validator covering
// the keywords used in docs/schema/v1/probe-*.schema.json ($ref, type, const,
// required, properties, items, minimum, minLength, format: date-time).
func validateAgainstSchema(root, s map[string]any, val any, path string) []string {
	if ref, ok := s["$ref"].(string); ok {
		const prefix = "#/$defs/"
		if !strings.HasPrefix(ref, prefix) {
			return []string{fmt.Sprintf("%s: unsupported $ref %s", path, ref)}
		}
		defs, _ := root["$defs"].(map[string]any)
		target, ok := defs[strings.TrimPrefix(ref, prefix)].(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: missing $ref %s", path, ref)}
		}
		s = target
	}
	var errs []string
	if wantConst, ok := s["const"]; ok && val != wantConst {
		errs = append(errs, fmt.Sprintf("%s: got %v, want const %v", path, val, wantConst))
	}
	if enumVals, ok := s["enum"].([]any); ok {
		matched := false
		for _, allowed := range enumVals {
			if val == allowed {
				matched = true
				break
			}
		}
		if !matched {
			errs = append(errs, fmt.Sprintf("%s: value %v not in enum %v", path, val, enumVals))
		}
	}
	if typ, ok := s["type"].(string); ok {
		if !matchesType(typ, val) {
			return append(errs, fmt.Sprintf("%s: got %T, want %s", path, val, typ))
		}
	}
	switch v := val.(type) {
	case string:
		if minLen, ok := s["minLength"].(float64); ok && len(v) < int(minLen) {
			errs = append(errs, fmt.Sprintf("%s: length %d < minLength %d", path, len(v), int(minLen)))
		}
		if s["format"] == "date-time" {
			if _, err := time.Parse(time.RFC3339Nano, v); err != nil {
				errs = append(errs, fmt.Sprintf("%s: invalid date-time %q", path, v))
			}
		}
	case float64:
		if minVal, ok := s["minimum"].(float64); ok && v < minVal {
			errs = append(errs, fmt.Sprintf("%s: %v < minimum %v", path, v, minVal))
		}
	case map[string]any:
		if req, ok := s["required"].([]any); ok {
			for _, rk := range req {
				k := rk.(string)
				if _, present := v[k]; !present {
					errs = append(errs, fmt.Sprintf("%s: missing required property %q", path, k))
				}
			}
		}
		if props, ok := s["properties"].(map[string]any); ok {
			for k, childVal := range v {
				if propSchema, defined := props[k].(map[string]any); defined {
					errs = append(errs, validateAgainstSchema(root, propSchema, childVal, path+"."+k)...)
				}
			}
		}
	case []any:
		if itemSchema, ok := s["items"].(map[string]any); ok {
			for i, item := range v {
				errs = append(errs, validateAgainstSchema(root, itemSchema, item, fmt.Sprintf("%s[%d]", path, i))...)
			}
		}
	}
	return errs
}

func matchesType(want string, val any) bool {
	switch want {
	case "object":
		_, ok := val.(map[string]any)
		return ok
	case "array":
		_, ok := val.([]any)
		return ok
	case "string":
		_, ok := val.(string)
		return ok
	case "boolean":
		_, ok := val.(bool)
		return ok
	case "number":
		f, ok := val.(float64)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0)
	case "integer":
		f, ok := val.(float64)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
	default:
		return false
	}
}
