package probes

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRealisticCardPayloadMatchesSchemaAndDecodesAll8Primitives(t *testing.T) {
	schema := loadSchemaDoc(t, "probe-card.schema.json")

	raw := `{
		"schema": "abacus.card.v1",
		"id": "docker-containers",
		"title": "Docker Fleet",
		"subtitle": "nucbox runtime overview",
		"icon": "shippingbox",
		"tone": "ok",
		"probe": "docker-ps",
		"source": "docker ps --format json",
		"host": "nucbox",
		"collected_at": "2026-12-28T23:55:00Z",
		"ttl_seconds": 30,
		"stale": false,
		"future_top_level_field": "ignored-safely",
		"meta": {
			"docker_version": "27.4.0",
			"custom_nested": {"region": "home"}
		},
		"blocks": [
			{
				"type": "stat",
				"id": "running-count",
				"label": "Running",
				"value": "6",
				"unit": "containers",
				"delta": "+1",
				"tone": "ok",
				"hint": "Up since boot"
			},
			{
				"type": "progress",
				"label": "Memory Budget",
				"progress": 62.5,
				"max": 100,
				"display": "5.0 / 8.0 GiB",
				"tone": "info"
			},
			{
				"type": "badge",
				"label": "Health",
				"text": "All healthy",
				"tone": "ok",
				"icon": "checkmark.circle"
			},
			{
				"type": "kv_list",
				"items": [
					{"key": "Socket", "value": "/var/run/docker.sock", "copyable": true},
					{"key": "Driver", "value": "overlay2", "tone": "neutral"}
				]
			},
			{
				"type": "table",
				"columns": [
					{"key": "name", "label": "Container", "align": "left"},
					{"key": "status", "label": "Status", "align": "center"},
					{"key": "mem", "label": "Mem", "align": "right"}
				],
				"rows": [
					["postgres", "healthy", "412 MiB"],
					["redis", "healthy", "48 MiB"]
				]
			},
			{
				"type": "sparkline",
				"label": "CPU % (15m)",
				"values": [12.1, 14.5, 18.0, 15.2, 11.8],
				"min": 0,
				"max": 100,
				"unit": "%",
				"tone": "info"
			},
			{
				"type": "section",
				"title": "Quick Actions",
				"subtitle": "Safe host triggers",
				"collapsible": true,
				"collapsed": false,
				"blocks": [
					{
						"type": "action",
						"action": {
							"kind": "rex_focus",
							"label": "Open Logs Session",
							"target": "session:01a28a6e-0001",
							"icon": "terminal"
						}
					},
					{
						"type": "action",
						"action": {
							"kind": "pigeon_call",
							"label": "Restart Redis",
							"machine": "nucbox",
							"action": "docker.restart",
							"args": {"container": "redis"},
							"confirm": true,
							"tone": "warn"
						}
					}
				]
			}
		],
		"actions": [
			{
				"kind": "refresh",
				"label": "Refresh",
				"target": "docker-ps"
			},
			{
				"kind": "open_url",
				"label": "Docs",
				"url": "https://docs.docker.com/engine/"
			},
			{
				"kind": "copy",
				"label": "Copy Host",
				"value": "nucbox"
			}
		]
	}`

	var doc any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	if errs := validateAgainstSchema(schema, schema, doc, "$"); len(errs) > 0 {
		t.Fatalf("schema errors:\n%s", strings.Join(errs, "\n"))
	}

	card, err := DecodeCard([]byte(raw))
	if err != nil {
		t.Fatalf("DecodeCard: %v", err)
	}
	if card.ID != "docker-containers" || card.Title != "Docker Fleet" {
		t.Fatalf("unexpected card header: %+v", card)
	}
	if len(card.Blocks) != 7 {
		t.Fatalf("got %d top-level blocks, want 7", len(card.Blocks))
	}
	if len(card.Actions) != 3 {
		t.Fatalf("got %d card actions, want 3", len(card.Actions))
	}
	if card.Meta["docker_version"] != "27.4.0" {
		t.Errorf("top-level meta not preserved: %#v", card.Meta)
	}

	env, err := DecodeEnvelope([]byte(raw))
	if err != nil {
		t.Fatalf("DecodeEnvelope: %v", err)
	}
	if _, ok := env.(CardPayload); !ok {
		t.Fatalf("DecodeEnvelope returned %T, want CardPayload", env)
	}
}

func TestDecodeCardRejectsInvalidPayloadsAndPrimitives(t *testing.T) {
	base := func(blocks string) []byte {
		return []byte(`{"schema":"abacus.card.v1","id":"c1","title":"Card","collected_at":"2026-12-28T23:55:00Z","blocks":` + blocks + `}`)
	}

	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"empty", nil, "empty"},
		{"oversized", bytes.Repeat([]byte(" "), MaxPayloadBytes+1), "exceeds"},
		{"wrong schema", []byte(`{"schema":"abacus.card.v2","id":"c1","title":"Card","collected_at":"2026-12-28T23:55:00Z","blocks":[]}`), "must be"},
		{"missing id", []byte(`{"schema":"abacus.card.v1","title":"Card","collected_at":"2026-12-28T23:55:00Z","blocks":[]}`), "missing required id"},
		{"control char id", []byte(`{"schema":"abacus.card.v1","id":"bad\nid","title":"Card","collected_at":"2026-12-28T23:55:00Z","blocks":[]}`), "control characters"},
		{"missing title", []byte(`{"schema":"abacus.card.v1","id":"c1","collected_at":"2026-12-28T23:55:00Z","blocks":[]}`), "missing required title"},
		{"bad timestamp", []byte(`{"schema":"abacus.card.v1","id":"c1","title":"Card","collected_at":"yesterday","blocks":[]}`), "RFC 3339"},
		{"negative ttl", []byte(`{"schema":"abacus.card.v1","id":"c1","title":"Card","collected_at":"2026-12-28T23:55:00Z","ttl_seconds":-1,"blocks":[]}`), "ttl_seconds"},
		{"missing blocks", []byte(`{"schema":"abacus.card.v1","id":"c1","title":"Card","collected_at":"2026-12-28T23:55:00Z"}`), "missing required blocks"},
		{"unknown block type", base(`[{"type":"webview"}]`), "unsupported block type"},
		{"section missing title", base(`[{"type":"section","blocks":[]}]`), "missing required title"},
		{"section missing blocks", base(`[{"type":"section","title":"S"}]`), "missing required blocks"},
		{"section depth exceeded", base(`[{"type":"section","title":"1","blocks":[{"type":"section","title":"2","blocks":[{"type":"section","title":"3","blocks":[{"type":"section","title":"4","blocks":[{"type":"badge","label":"too deep"}]}]}]}]}]`), "max nesting depth"},
		{"stat missing value", base(`[{"type":"stat","label":"CPU"}]`), "missing required value"},
		{"progress missing value", base(`[{"type":"progress","label":"Disk"}]`), "missing required progress"},
		{"progress negative", base(`[{"type":"progress","label":"Disk","progress":-5}]`), "progress"},
		{"progress zero max", base(`[{"type":"progress","label":"Disk","progress":10,"max":0}]`), ".max"},
		{"badge missing label", base(`[{"type":"badge","text":"ok"}]`), "missing required label"},
		{"kv_list missing items", base(`[{"type":"kv_list"}]`), "missing required items"},
		{"kv_list blank key", base(`[{"type":"kv_list","items":[{"key":" ","value":"x"}]}]`), "missing required key"},
		{"table empty columns", base(`[{"type":"table","columns":[],"rows":[]}]`), "missing required columns"},
		{"table bad align", base(`[{"type":"table","columns":[{"label":"A","align":"justify"}],"rows":[]}]`), "align invalid"},
		{"table row width mismatch", base(`[{"type":"table","columns":[{"label":"A"},{"label":"B"}],"rows":[["only-one"]]}]`), "has 1 cells, want 2"},
		{"sparkline empty", base(`[{"type":"sparkline","values":[]}]`), "missing required values"},
		{"sparkline min gt max", base(`[{"type":"sparkline","values":[1,2],"min":10,"max":5}]`), "min (10) must be <= max (5)"},
		{"action block missing action", base(`[{"type":"action"}]`), "missing required action"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeCard(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("DecodeCard error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestDecodeCardEnforcesActionSafetyAndCountCaps(t *testing.T) {
	wrapAction := func(act string) []byte {
		return []byte(`{"schema":"abacus.card.v1","id":"c1","title":"Card","collected_at":"2026-12-28T23:55:00Z","blocks":[{"type":"action","action":` + act + `}]}`)
	}

	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"unknown action kind", wrapAction(`{"kind":"exec","label":"Run"}`), "unsupported action kind"},
		{"control char label", wrapAction(`{"kind":"refresh","label":"Hi\u001b[31m"}`), "control characters"},
		{"javascript url", wrapAction(`{"kind":"open_url","label":"XSS","url":"javascript:alert(1)"}`), "not allowed"},
		{"file url", wrapAction(`{"kind":"open_url","label":"Local","url":"file:///etc/passwd"}`), "not allowed"},
		{"url with creds", wrapAction(`{"kind":"open_url","label":"Auth","url":"https://user:pass@example.com"}`), "credentials"},
		{"url missing host", wrapAction(`{"kind":"open_url","label":"Bad","url":"https:///no-host"}`), "missing host"},
		{"copy missing value", wrapAction(`{"kind":"copy","label":"Copy"}`), "missing required value"},
		{"copy too large", wrapAction(`{"kind":"copy","label":"Copy","value":"` + strings.Repeat("a", MaxActionCopyLen+1) + `"}`), "exceeds max length"},
		{"pigeon_call shell forbidden", wrapAction(`{"kind":"pigeon_call","label":"Danger","machine":"nucbox","action":"shell"}`), "shell actions are forbidden"},
		{"pigeon_call bad machine", wrapAction(`{"kind":"pigeon_call","label":"Bad","machine":"-flag","action":"git_pull"}`), "invalid machine"},
		{"pigeon_call bad action", wrapAction(`{"kind":"pigeon_call","label":"Bad","machine":"nucbox","action":"../evil"}`), "invalid action"},
		{"rex_focus flag target", wrapAction(`{"kind":"rex_focus","label":"Focus","target":"--server=evil"}`), "must not start with '-'"},
		{"rex_focus space target", wrapAction(`{"kind":"rex_focus","label":"Focus","target":"a b"}`), "whitespace"},
		{"refresh bad target", wrapAction(`{"kind":"refresh","label":"Refresh","target":"-bad"}`), "must not start with '-'"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeCard(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("DecodeCard error = %v, want substring %q", err, tc.want)
			}
		})
	}

	t.Run("max total blocks cap", func(t *testing.T) {
		blocks := make([]CardBlock, MaxCardBlocks+1)
		for i := range blocks {
			blocks[i] = CardBlock{Type: BlockBadge, Label: "ok"}
		}
		card := CardPayload{
			Schema:      SchemaCardV1,
			ID:          "many",
			Title:       "Many",
			CollectedAt: "2026-12-28T23:55:00Z",
			Blocks:      blocks,
		}
		if err := card.Validate(); err == nil || !strings.Contains(err.Error(), "max 128 total blocks") {
			t.Errorf("Validate() = %v, want max total blocks error", err)
		}
	})

	t.Run("max total actions cap", func(t *testing.T) {
		actions := make([]CardAction, MaxCardActions+1)
		for i := range actions {
			actions[i] = CardAction{Kind: ActionRefresh, Label: "Refresh"}
		}
		card := CardPayload{
			Schema:      SchemaCardV1,
			ID:          "many-actions",
			Title:       "Many Actions",
			CollectedAt: "2026-12-28T23:55:00Z",
			Blocks:      []CardBlock{},
			Actions:     actions,
		}
		if err := card.Validate(); err == nil || !strings.Contains(err.Error(), "max 16 actions") {
			t.Errorf("Validate() = %v, want max actions error", err)
		}
	})
}
