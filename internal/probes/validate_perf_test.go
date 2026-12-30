package probes

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestPeekTopLevelSchemaDifferentialAndEdgeCases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		raw        string
		wantSchema string
		wantOK     bool
	}{
		{"first key", `{"schema":"abacus.quota.v1","entries":[]}`, SchemaQuotaV1, true},
		{"after nested objects and arrays", `{"meta":{"schema":"abacus.card.v1","arr":[{"schema":"wrong"}]},"entries":[{"nested":"\"quoted}\""}],"schema":"abacus.spend.v1"}`, SchemaSpendV1, true},
		{"case-insensitive key", `{"Schema":"abacus.tasks.v1","entries":[]}`, SchemaTasksV1, true},
		{"duplicate schema falls back", `{"schema":"abacus.quota.v1","schema":"abacus.spend.v1"}`, "", false},
		{"duplicate case-insensitive falls back", `{"Schema":"abacus.quota.v1","schema":"abacus.spend.v1"}`, "", false},
		{"unicode-folded key", `{"ſchema":"abacus.tasks.v1","entries":[]}`, SchemaTasksV1, true},
		{"duplicate unicode-folded falls back", `{"schema":"abacus.quota.v1","ſchema":"abacus.spend.v1"}`, "", false},
		{"escaped key falls back", `{"\u0073chema":"abacus.quota.v1"}`, "", false},
		{"escaped value falls back", `{"schema":"abacus.quota.\u00761"}`, "", false},
		{"non-string schema falls back", `{"schema":7}`, "", false},
		{"trailing bytes fall back", `{"schema":"abacus.quota.v1"} trailing`, "", false},
		{"missing schema", `{"entries":[]}`, "", false},
		{"empty object", `{}`, "", false},
		{"array", `[{"schema":"abacus.card.v1"}]`, "", false},
		{"truncated string", `{"schema":"abacus.quota.v1","x":"abc\`, "", false},
		{"trailing comma falls back", `{"schema":"abacus.quota.v1",}`, "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := peekTopLevelSchema([]byte(tc.raw))
			if ok != tc.wantOK || got != tc.wantSchema {
				t.Fatalf("peekTopLevelSchema(%s) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.wantSchema, tc.wantOK)
			}
		})
	}

	// Duplicate schema key must still decode via fallback using encoding/json's exact precedence.
	dupPayload := []byte(`{"schema":"abacus.spend.v1","schema":"abacus.quota.v1","collected_at":"2026-12-28T22:00:00Z","entries":[]}`)
	got, err := DecodeEnvelope(dupPayload)
	if err != nil {
		t.Fatalf("DecodeEnvelope(duplicate schema): %v", err)
	}
	if _, ok := got.(QuotaPayload); !ok {
		t.Fatalf("DecodeEnvelope(duplicate schema) = %T, want QuotaPayload", got)
	}

	// A Unicode-folded duplicate key uses the same last-key-wins precedence as encoding/json.
	foldDupPayload := []byte(`{"schema":"abacus.quota.v1","ſchema":"abacus.spend.v1","collected_at":"2026-12-28T22:00:00Z","entries":[]}`)
	got, err = DecodeEnvelope(foldDupPayload)
	if err != nil {
		t.Fatalf("DecodeEnvelope(folded duplicate schema): %v", err)
	}
	if _, ok := got.(SpendPayload); !ok {
		t.Fatalf("DecodeEnvelope(folded duplicate schema) = %T, want SpendPayload", got)
	}

	// Escaped schema value must still decode cleanly via fallback.
	escPayload := []byte(`{"schema":"abacus.quota.\u00761","collected_at":"2026-12-28T22:00:00Z","entries":[]}`)
	got, err = DecodeEnvelope(escPayload)
	if err != nil {
		t.Fatalf("DecodeEnvelope(escaped schema): %v", err)
	}
	if _, ok := got.(QuotaPayload); !ok {
		t.Fatalf("DecodeEnvelope(escaped schema) = %T, want QuotaPayload", got)
	}
}

func TestRFC3339FastMatchesTimeParse(t *testing.T) {
	t.Parallel()

	samples := []string{
		"",
		"   ",
		"2026-12-28T21:58:00Z",
		"2026-12-28T21:58:00.1Z",
		"2026-12-28T21:58:00.123456789Z",
		"2026-12-28T21:58:00+00:00",
		"2026-12-28T21:58:00-00:00",
		"2026-12-28T21:58:00+05:30",
		"2026-12-28T21:58:00-07:00",
		"2026-12-28T23:59:59.999999999+23:59",
		"2024-02-29T00:00:00Z", // leap year
		"2000-02-29T00:00:00Z", // divisible by 400
		"1900-02-29T00:00:00Z", // century non-leap
		"2026-02-29T00:00:00Z", // non-leap
		"2026-04-31T00:00:00Z", // 30-day month
		"2026-13-01T00:00:00Z", // bad month
		"2026-00-01T00:00:00Z", // bad month
		"2026-01-00T00:00:00Z", // bad day
		"2026-01-32T00:00:00Z", // bad day
		"2026-01-01T24:00:00Z", // bad hour
		"2026-01-01T00:60:00Z", // bad min
		"2026-01-01T00:00:60Z", // bad sec
		"2026-01-01T00:00:00+24:00",
		"2026-01-01T00:00:00-00:60",
		"2026-01-01T00:00:00.Z",           // empty fraction
		"2026-01-01T00:00:00.1234567890Z", // >9 frac digits
		"2026-01-01t00:00:00Z",            // lowercase t
		"2026-01-01T00:00:00z",            // lowercase z
		"2026-01-01T00:00:00Z ",           // trailing space
		" 2026-01-01T00:00:00Z",           // leading space
		"0000-01-01T00:00:00Z",
		"9999-12-31T23:59:59Z",
		"not-a-date",
	}

	canonicalValid := map[string]bool{
		"2026-12-28T21:58:00Z":                true,
		"2026-12-28T21:58:00.1Z":              true,
		"2026-12-28T21:58:00.123456789Z":      true,
		"2026-12-28T21:58:00+00:00":           true,
		"2026-12-28T21:58:00-00:00":           true,
		"2026-12-28T21:58:00+05:30":           true,
		"2026-12-28T21:58:00-07:00":           true,
		"2026-12-28T23:59:59.999999999+23:59": true,
		"2024-02-29T00:00:00Z":                true,
		"2000-02-29T00:00:00Z":                true,
		"0000-01-01T00:00:00Z":                true,
		"9999-12-31T23:59:59Z":                true,
	}

	for _, s := range samples {
		stdT, stdErr := time.Parse(time.RFC3339Nano, s)
		fastOK := isValidRFC3339(s)
		// Soundness: the fast path must never accept anything time.Parse rejects.
		if fastOK && stdErr != nil {
			t.Errorf("isValidRFC3339(%q) = true, but time.Parse returned err = %v", s, stdErr)
		}
		if canonicalValid[s] && !fastOK {
			t.Errorf("expected canonical RFC3339 %q to take fast path", s)
		}
		// End-to-end equivalence: validateRFC3339 (with fallback) must match time.Parse exactly.
		valErr := validateRFC3339("ts", s, true)
		if (valErr == nil) != (stdErr == nil) {
			t.Errorf("validateRFC3339(%q) err=%v, time.Parse err=%v", s, valErr, stdErr)
		}
		if fastOK {
			fastT, ok := parseRFC3339Fast(s)
			if !ok {
				t.Fatalf("parseRFC3339Fast(%q) returned false after isValidRFC3339=true", s)
			}
			if !fastT.Equal(stdT) {
				t.Errorf("parseRFC3339Fast(%q) = %v, want %v", s, fastT, stdT)
			}
			_, fastOff := fastT.Zone()
			_, stdOff := stdT.Zone()
			if fastOff != stdOff {
				t.Errorf("parseRFC3339Fast(%q) zone offset = %d, want %d", s, fastOff, stdOff)
			}
		}
		if stdErr == nil {
			got := parseOptionalRFC3339(s)
			if !got.Equal(stdT) {
				t.Errorf("parseOptionalRFC3339(%q) = %v, want %v", s, got, stdT)
			}
		}
	}
}

func TestValidateZeroAllocsOnValidPayloads(t *testing.T) {
	pct := 42.5
	maxVal := 100.0
	cost := 12.34
	toks := int64(5000)
	prio := 1

	quota := QuotaPayload{
		Schema:      SchemaQuotaV1,
		CollectedAt: "2026-12-28T21:58:00Z",
		Entries: []QuotaEntry{
			{
				Provider:  "claude",
				UpdatedAt: "2026-12-28T21:57:30Z",
				Windows: []QuotaWindow{
					{
						Name:          "5h",
						WindowMinutes: 300,
						UsedPct:       &pct,
						ResetsAt:      "2026-12-29T01:00:00Z",
						Pace: &QuotaPace{
							ExpectedPct:           &pct,
							BurnRatePerHour:       &pct,
							ProjectedExhaustionAt: "2026-12-29T02:15:00Z",
						},
					},
				},
			},
		},
	}

	spend := SpendPayload{
		Schema:      SchemaSpendV1,
		CollectedAt: "2026-12-28T21:55:00Z",
		Entries: []SpendEntry{
			{
				Provider:           "claude",
				Period:             "2026-12-28",
				PeriodStart:        "2026-12-28T00:00:00Z",
				PeriodEnd:          "2026-12-29T00:00:00Z",
				UpdatedAt:          "2026-12-28T21:54:00Z",
				CostUSD:            &cost,
				BudgetUSD:          &maxVal,
				BurnRateUSDPerHour: &cost,
				Tokens:             &TokenUsage{Input: &toks, Output: &toks, Total: &toks},
				Sessions:           &toks,
				Requests:           &toks,
			},
		},
		Totals: &SpendTotals{
			CostUSD: &cost,
			Tokens:  &TokenUsage{Total: &toks},
		},
	}

	tasks := TasksPayload{
		Schema:      SchemaTasksV1,
		CollectedAt: "2026-12-29T00:15:00Z",
		Entries: []TaskEntry{
			{
				ID:        "tk-1",
				Title:     "Optimize validation",
				Priority:  &prio,
				CreatedAt: "2026-12-28T00:00:00Z",
				UpdatedAt: "2026-12-28T12:00:00Z",
				ClosedAt:  "2026-12-29T00:00:00Z",
			},
		},
	}

	card := CardPayload{
		Schema:      SchemaCardV1,
		ID:          "docker-containers",
		Title:       "Docker Fleet",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks: []CardBlock{
			{Type: BlockStat, Label: "Running", Value: "6"},
			{Type: BlockProgress, Label: "Mem", Progress: &pct, Max: &maxVal},
			{Type: BlockBadge, Label: "Health"},
			{Type: BlockKVList, Items: []KVItem{{Key: "Driver", Value: "overlay2"}}},
			{Type: BlockTable, Columns: []TableColumn{{Label: "Name", Align: AlignLeft}}, Rows: [][]string{{"redis"}}},
			{Type: BlockSparkline, Values: []float64{1, 2, 3}},
			{
				Type:  BlockSection,
				Title: "Nested",
				Blocks: []CardBlock{
					{
						Type: BlockAction,
						Action: &CardAction{
							Kind:    ActionPigeonCall,
							Label:   "Restart",
							Machine: "nucbox",
							Action:  "docker.restart",
						},
					},
				},
			},
		},
		Actions: []CardAction{
			{Kind: ActionRefresh, Label: "Refresh", Target: "docker-ps"},
			{Kind: ActionCopy, Label: "Copy", Value: "nucbox"},
			{Kind: ActionRexFocus, Label: "Focus", Target: "session:123"},
		},
	}

	if err := quota.Validate(); err != nil {
		t.Fatalf("quota.Validate: %v", err)
	}
	if err := spend.Validate(); err != nil {
		t.Fatalf("spend.Validate: %v", err)
	}
	if err := tasks.Validate(); err != nil {
		t.Fatalf("tasks.Validate: %v", err)
	}
	if err := card.Validate(); err != nil {
		t.Fatalf("card.Validate: %v", err)
	}

	if allocs := testing.AllocsPerRun(50, func() { _ = quota.Validate() }); allocs != 0 {
		t.Errorf("QuotaPayload.Validate allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = spend.Validate() }); allocs != 0 {
		t.Errorf("SpendPayload.Validate allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = tasks.Validate() }); allocs != 0 {
		t.Errorf("TasksPayload.Validate allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = card.Validate() }); allocs != 0 {
		t.Errorf("CardPayload.Validate allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { _, _ = parseCacheControlTTL(`public, max-age="300"`) }); allocs != 0 {
		t.Errorf("parseCacheControlTTL allocs = %v, want 0", allocs)
	}
}

func TestValidateNestedCardPathAndReadBoundedProbeBody(t *testing.T) {
	t.Parallel()

	neg := -1.0
	card := CardPayload{
		Schema:      SchemaCardV1,
		ID:          "nested",
		Title:       "Nested",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks: []CardBlock{
			{
				Type:  BlockSection,
				Title: "Outer",
				Blocks: []CardBlock{
					{Type: BlockBadge, Label: "ok"},
					{Type: BlockProgress, Label: "Bad", Progress: &neg},
				},
			},
		},
	}
	err := card.Validate()
	if err == nil || !strings.Contains(err.Error(), "blocks[0].blocks[1].progress") {
		t.Fatalf("nested error = %v, want blocks[0].blocks[1].progress", err)
	}

	nanVal := math.NaN()
	card.Blocks[0].Blocks[1] = CardBlock{Type: BlockSparkline, Values: []float64{1, nanVal}}
	err = card.Validate()
	if err == nil || !strings.Contains(err.Error(), "blocks[0].blocks[1].values[1]") {
		t.Fatalf("sparkline error = %v, want blocks[0].blocks[1].values[1]", err)
	}

	// Exact limit passes; limit+1 returns ErrPayloadTooLarge (with and without Content-Length hint).
	exact := bytes.Repeat([]byte("a"), 1024)
	for _, hint := range []int64{-1, 64, 1024, 4096} {
		got, rerr := readBoundedProbeBody(bytes.NewReader(exact), hint, 1024)
		if rerr != nil || !bytes.Equal(got, exact) {
			t.Fatalf("readBoundedProbeBody(exact, hint=%d) = len %d, err=%v", hint, len(got), rerr)
		}
		_, rerr = readBoundedProbeBody(bytes.NewReader(append(append([]byte{}, exact...), 'x')), hint, 1024)
		if !errors.Is(rerr, ErrPayloadTooLarge) {
			t.Fatalf("readBoundedProbeBody(over, hint=%d) err = %v, want ErrPayloadTooLarge", hint, rerr)
		}
	}

	// Verify validPigeonMachine / validPigeonAction boundary lengths.
	if !validPigeonMachine(strings.Repeat("a", 48)) || validPigeonMachine(strings.Repeat("a", 49)) {
		t.Fatal("validPigeonMachine length boundary mismatch")
	}
	if !validPigeonAction("a"+strings.Repeat("b", 63)) || validPigeonAction("a"+strings.Repeat("b", 64)) {
		t.Fatal("validPigeonAction length boundary mismatch")
	}
	if validPigeonAction("1abc") || validPigeonMachine("-abc") || validPigeonMachine("Abc") {
		t.Fatal("pigeon validators accepted invalid prefix/case")
	}
}

func BenchmarkDecodeEnvelopeAndValidate(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"schema":"abacus.tasks.v1","probe":"tk","host":"nucbox","collected_at":"2026-12-29T00:15:00Z","entries":[`)
	for i := 0; i < 200; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, `{"id":"tk-%d","title":"Task %d","status":"open","priority":1,"created_at":"2026-12-28T00:00:00Z","updated_at":"2026-12-28T12:00:00Z"}`, i, i)
	}
	sb.WriteString(`]}`)
	payload := []byte(sb.String())

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := DecodeEnvelope(payload); err != nil {
			b.Fatal(err)
		}
	}
}
