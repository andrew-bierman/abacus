package probes

import (
	"strings"
	"testing"
	"time"
)

// Seeds are the payloads the unit tests decode, plus the shapes they reject.
const (
	fuzzQuotaSeed = `{"schema":"abacus.quota.v1","probe":"cswap","host":"macmini-andrew","collected_at":"2026-12-28T21:58:00Z","ttl_seconds":60,"future_field":"ignored-safely","meta":{"cswap_version":"0.9.1"},"entries":[` +
		`{"provider":"claude","account":"work","plan":"max","active":true,"updated_at":"2026-12-28T21:57:30Z","windows":[` +
		`{"name":"5h","window_minutes":300,"used_pct":42.5,"unit":"percent","resets_at":"2026-12-29T01:00:00Z","pace":{"expected_pct":35.0,"ahead_of_pace":true,"will_last_to_reset":true,"projected_exhaustion_at":"2026-12-29T02:15:00Z","burn_rate_per_hour":14.2}},` +
		`{"name":"7d","window_minutes":10080,"used_pct":61.0,"resets_at":"2027-01-02T00:00:00Z"}]}]}`
	fuzzQuotaDerivedSeed = `{"schema":"abacus.quota.v1","probe":"codexbar","collected_at":"2026-12-28T21:59:00Z","entries":[{"provider":"codex","windows":[` +
		`{"name":"5h","remaining_pct":72.5,"resets_at":"2026-12-29T00:30:00Z"},{"name":"monthly","used":250,"limit":1000,"unit":"requests"}]}]}`
	fuzzSpendSeed = `{"schema":"abacus.spend.v1","probe":"ccusage","host":"nucbox","currency":"USD","collected_at":"2026-12-28T23:00:00Z","ttl_seconds":120,"entries":[` +
		`{"provider":"codex","period":"day","cost_usd":12.34,"budget_usd":50,"burn_rate_usd_per_hour":1.5,"tokens":{"input":1000,"output":200,"total":1200},"sessions":3},` +
		`{"provider":"claude","model":"opus","period":"day","amount":3.5}],"totals":{"cost_usd":15.84,"budget_usd":50,"tokens":{"total":1200}}}`
	fuzzTasksSeed = `{"schema":"abacus.tasks.v1","probe":"remote-tk","host":"macmini","tracker":"cirque","collected_at":"2026-12-29T00:15:00Z","ttl_seconds":60,"entries":[` +
		`{"id":"tk-1","title":"Fix widget\u001b[31m","status":"in_progress","priority":1,"type":"bug","assignee":"alice","labels":["mac","ui"],"depends_on":["tk-0"],"created_at":"2026-12-28T00:00:00Z"}]}`
	fuzzCardSeed = `{"schema":"abacus.card.v1","id":"docker-containers","title":"Docker Fleet","host":"nucbox","collected_at":"2026-12-28T23:55:00Z","ttl_seconds":30,"blocks":[` +
		`{"type":"stat","label":"Running","value":"6"},{"type":"progress","label":"Memory","progress":62.5,"max":100},{"type":"badge","label":"Health"},` +
		`{"type":"kv_list","items":[{"key":"Driver","value":"overlay2"}]},{"type":"table","columns":[{"label":"Container","align":"left"}],"rows":[["postgres"]]},` +
		`{"type":"sparkline","label":"CPU","values":[12.1,14.5],"min":0,"max":100},` +
		`{"type":"section","title":"Actions","blocks":[{"type":"action","action":{"kind":"pigeon_call","label":"Restart","machine":"nucbox","action":"docker.restart","confirm":true}}]}],` +
		`"actions":[{"kind":"open_url","label":"Docs","url":"https://docs.docker.com/engine/"},{"kind":"copy","label":"Copy","value":"nucbox"},{"kind":"rex_focus","label":"Open","target":"session:01a28a6e-0001"}]}`
)

var fuzzNow = time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)

// addPayloadSeeds adds the malformed shapes every decoder must refuse, then the given valid payloads.
func addPayloadSeeds(f *testing.F, valid ...string) {
	f.Helper()
	for _, s := range []string{
		"", " ", "null", "[]", "{}", "{", `{"schema":`, `{"schema":7}`, `[null]`, `[[[[[[[[`,
		`{"collected_at":"2026-12-28T22:00:00Z","entries":[]}`,
		`{"schema":"abacus.quota.v99","collected_at":"2026-12-28T22:00:00Z","entries":[]}`,
	} {
		f.Add([]byte(s))
	}
	for _, s := range valid {
		f.Add([]byte(s))
	}
}

// useDecoded sends a decoded payload down the path the app sends it: it must still be valid, and the
// converters must cope with anything a decoder accepts.
func useDecoded(t *testing.T, decoded any) {
	t.Helper()
	var err error
	switch v := decoded.(type) {
	case QuotaPayload:
		err = v.Validate()
		if got := QuotaToRateLimits(v, "fallback", fuzzNow); len(got) > len(v.Entries) {
			t.Errorf("%d rate limits from %d entries", len(got), len(v.Entries))
		}
	case SpendPayload:
		err = v.Validate()
		if c := SpendToCard(v, "fallback"); c.Schema != SchemaCardV1 || c.ID == "" || len(c.Blocks) == 0 {
			t.Errorf("SpendToCard gave an unusable card: %+v", c)
		}
	case TasksPayload:
		err = v.Validate()
		snap := TasksToSnapshot(v, "fallback", fuzzNow)
		if len(snap.Issues) != len(v.Entries) {
			t.Errorf("%d issues from %d entries", len(snap.Issues), len(v.Entries))
		}
		for _, is := range snap.Issues {
			if strings.ContainsRune(is.ID+is.Title+is.Description+is.Notes, '\x1b') {
				t.Errorf("a terminal escape survived in %+v", is)
			}
		}
	case CardPayload:
		err = v.Validate()
	case []CardPayload:
		for _, c := range v {
			if cerr := c.Validate(); cerr != nil {
				err = cerr
			}
		}
	default:
		t.Errorf("unexpected payload type %T", decoded)
	}
	if err != nil {
		t.Errorf("decoded %T does not validate: %v", decoded, err)
	}
}

func FuzzDecodeQuota(f *testing.F) {
	addPayloadSeeds(f, fuzzQuotaSeed, fuzzQuotaDerivedSeed,
		`{"schema":"abacus.quota.v1","collected_at":"not-a-date","entries":[]}`,
		`{"schema":"abacus.quota.v1","collected_at":"2026-12-28T22:00:00Z","entries":[{"provider":"claude","windows":[{"name":"5h","used_pct":-1}]}]}`,
		`{"schema":"abacus.quota.v1","collected_at":"2026-12-28T22:00:00Z","entries":[{"provider":"claude","windows":[{"name":"x","window_minutes":9223372036854775807,"used_pct":1e308,"resets_at":"2026-12-28T22:00:01Z"}]}]}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		if p, err := DecodeQuota(data); err == nil {
			useDecoded(t, p)
		}
	})
}

func FuzzDecodeSpend(f *testing.F) {
	addPayloadSeeds(f, fuzzSpendSeed,
		`{"schema":"abacus.spend.v1","collected_at":"2026-12-28T22:00:00Z","entries":[]}`,
		`{"schema":"abacus.spend.v1","collected_at":"2026-12-28T22:00:00Z","entries":[{"provider":"claude","period":"today","cost_usd":-5}]}`,
		`{"schema":"abacus.spend.v1","collected_at":"2026-12-28T22:00:00Z","entries":[{"provider":"claude","period":"today","tokens":{"total":-10}}]}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		if p, err := DecodeSpend(data); err == nil {
			useDecoded(t, p)
		}
	})
}

func FuzzDecodeTasks(f *testing.F) {
	addPayloadSeeds(f, fuzzTasksSeed,
		`{"schema":"abacus.tasks.v1","collected_at":"2026-12-29T00:15:00Z","entries":[{"id":"t-1","title":"Ship it","priority":9}]}`,
		`{"schema":"abacus.tasks.v1","collected_at":"2026-12-29T00:15:00Z","entries":[{"id":"t-1","title":" "}]}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		if p, err := DecodeTasks(data); err == nil {
			useDecoded(t, p)
		}
	})
}

func FuzzDecodeCard(f *testing.F) {
	addPayloadSeeds(f, fuzzCardSeed,
		`{"schema":"abacus.card.v1","id":"bad\nid","title":"Card","collected_at":"2026-12-28T23:55:00Z","blocks":[]}`,
		`{"schema":"abacus.card.v1","id":"c1","title":"Card","collected_at":"2026-12-28T23:55:00Z","blocks":[{"type":"action"}]}`,
		`{"schema":"abacus.card.v1","id":"c1","title":"Card","collected_at":"2026-12-28T23:55:00Z","blocks":[{"type":"action","action":{"kind":"open_url","label":"x","url":"javascript:alert(1)"}}]}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		if c, err := DecodeCard(data); err == nil {
			useDecoded(t, c)
		}
	})
}

func FuzzDecodeCards(f *testing.F) {
	addPayloadSeeds(f, "["+fuzzCardSeed+"]", "["+fuzzCardSeed+","+fuzzCardSeed+"]", "["+fuzzQuotaSeed+"]")
	f.Fuzz(func(t *testing.T, data []byte) {
		if cs, err := DecodeCards(data); err == nil {
			useDecoded(t, cs)
		}
	})
}

func FuzzDecodeEnvelope(f *testing.F) {
	addPayloadSeeds(f, fuzzQuotaSeed, fuzzQuotaDerivedSeed, fuzzSpendSeed, fuzzTasksSeed, fuzzCardSeed, " \n["+fuzzCardSeed+"]")
	f.Fuzz(func(t *testing.T, data []byte) {
		if p, err := DecodeEnvelope(data); err == nil {
			useDecoded(t, p)
		}
	})
}

func FuzzParseCacheControlTTL(f *testing.F) {
	for _, s := range []string{
		"", " ", ",", "no-store", "no-cache", "max-age=0", "max-age=30", "Max-Age=60", `max-age="60"`, "public, max-age=31536000",
		"max-age=", "max-age=-1", "max-age=soon", "max-age=9223372036854775807", "max-age=18446744074", "max-age=99999999999999999999999",
		"max-age=-99999999999999999999999", "max-age=soon, max-age=30", "s-maxage=10",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, header string) {
		d, ok := parseCacheControlTTL(header)
		if d < 0 || d > maxRemoteTTL {
			t.Errorf("parseCacheControlTTL(%q) = %s, outside 0 to %s", header, d, maxRemoteTTL)
		}
		if !ok && d != 0 {
			t.Errorf("parseCacheControlTTL(%q) = %s for a header that says nothing", header, d)
		}
	})
}

func FuzzParseDropinFilename(f *testing.F) {
	for _, s := range []string{
		"", ".", "..", "custom-quota.5m.sh", "custom-quota.60s.sh", "spend.5m.py", "quota", "quota.sh", ".hidden.sh", ".5m.sh",
		"quota.-5m.sh", "quota.0s.sh", "quota.1.5h.sh", "quota.9999999999h.sh", "a.b.c.10s",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, filename string) {
		name, ttl := parseDropinFilename(filename)
		if ttl <= 0 {
			t.Errorf("parseDropinFilename(%q) ttl = %s, want more than 0", filename, ttl)
		}
		if !strings.HasPrefix(filename, name) {
			t.Errorf("parseDropinFilename(%q) name = %q, not the start of the file name", filename, name)
		}
	})
}
