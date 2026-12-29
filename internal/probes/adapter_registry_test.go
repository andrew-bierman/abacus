package probes

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestNewAdapterRegistry_ContainsBuiltinsAndTemplates(t *testing.T) {
	t.Parallel()
	reg := NewAdapterRegistry()

	wantBuiltins := map[string]struct {
		source   AdapterSource
		contract string
	}{
		"ccswap":        {AdapterSourceBuiltinPreset, SchemaQuotaV1},
		"cswap":         {AdapterSourceBuiltinPreset, SchemaQuotaV1},
		"ccusage":       {AdapterSourceBuiltinPreset, SchemaSpendV1},
		"codexbar":      {AdapterSourceBuiltinPreset, SchemaQuotaV1},
		"claude-code":   {AdapterSourceBuiltinTemplate, SchemaSpendV1},
		"gemini-cli":    {AdapterSourceBuiltinTemplate, SchemaSpendV1},
		"opencode":      {AdapterSourceBuiltinTemplate, SchemaSpendV1},
		"beads-summary": {AdapterSourceBuiltinTemplate, SchemaCardV1},
	}

	for name, want := range wantBuiltins {
		spec, ok := reg.Lookup(name)
		if !ok {
			t.Fatalf("missing built-in adapter %q", name)
		}
		if spec.Source != want.source {
			t.Errorf("adapter %q source = %q, want %q", name, spec.Source, want.source)
		}
		if spec.Contract != want.contract {
			t.Errorf("adapter %q contract = %q, want %q", name, spec.Contract, want.contract)
		}
		if err := spec.Validate(); err != nil {
			t.Errorf("adapter %q Validate() failed: %v", name, err)
		}
	}

	// List must be sorted deterministically.
	list := reg.List()
	for i := 1; i < len(list); i++ {
		if list[i-1].Name >= list[i].Name {
			t.Fatalf("List() not strictly sorted: %q >= %q", list[i-1].Name, list[i].Name)
		}
	}

	// Filter helpers.
	spendAdapters := reg.ListByContract(SchemaSpendV1)
	if len(spendAdapters) < 4 {
		t.Fatalf("expected at least 4 spend adapters, got %d", len(spendAdapters))
	}
	templates := reg.ListBySource(AdapterSourceBuiltinTemplate)
	if len(templates) != 4 {
		t.Fatalf("expected 4 built-in templates, got %d", len(templates))
	}
}

func TestAdapterRegistry_RegisterValidationAndDefensiveCopy(t *testing.T) {
	t.Parallel()
	reg := NewEmptyAdapterRegistry()

	spec := AdapterSpec{
		Name:        "My-Custom",
		Description: "Custom spend probe",
		Contract:    SchemaSpendV1,
		Cmd:         []string{"my-cli", "--json"},
		EnvVars:     []string{"MY_CLI_KEY"},
		TTLSeconds:  90,
	}
	if err := reg.Register(spec); err != nil {
		t.Fatalf("Register valid spec: %v", err)
	}
	// Mutating original slice must not affect stored adapter.
	spec.Cmd[0] = "tampered"

	got, ok := reg.Lookup("MY-CUSTOM")
	if !ok {
		t.Fatal("expected case-insensitive Lookup to succeed")
	}
	if got.Name != "my-custom" || got.Cmd[0] != "my-cli" || got.Source != AdapterSourceCustom {
		t.Fatalf("unexpected stored spec: %+v", got)
	}

	badCases := []struct {
		name string
		spec AdapterSpec
		want string
	}{
		{
			name: "empty name",
			spec: AdapterSpec{Contract: SchemaQuotaV1, Cmd: []string{"x"}},
			want: "name is required",
		},
		{
			name: "invalid name chars",
			spec: AdapterSpec{Name: "../escape", Contract: SchemaQuotaV1, Cmd: []string{"x"}},
			want: "invalid adapter name",
		},
		{
			name: "unsupported contract",
			spec: AdapterSpec{Name: "bad-contract", Contract: "abacus.nope.v1", Cmd: []string{"x"}},
			want: "unsupported contract",
		},
		{
			name: "negative ttl",
			spec: AdapterSpec{Name: "neg-ttl", Contract: SchemaQuotaV1, Cmd: []string{"x"}, TTLSeconds: -5},
			want: "ttl_seconds",
		},
		{
			name: "missing execution target",
			spec: AdapterSpec{Name: "no-cmd", Contract: SchemaQuotaV1},
			want: "at least one of",
		},
		{
			name: "invalid gojq map",
			spec: AdapterSpec{Name: "bad-map", Contract: SchemaQuotaV1, Cmd: []string{"x"}, Map: ".broken["},
			want: "invalid gojq map",
		},
		{
			name: "invalid env var name",
			spec: AdapterSpec{Name: "bad-env", Contract: SchemaQuotaV1, Cmd: []string{"x"}, EnvVars: []string{"NOT VALID"}},
			want: "environment variable name",
		},
		{
			name: "control char in cmd",
			spec: AdapterSpec{Name: "ctrl-cmd", Contract: SchemaQuotaV1, Cmd: []string{"foo\x00bar"}},
			want: "control characters",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			err := reg.Register(tc.spec)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Register(%s): err = %v, want substring %q", tc.name, err, tc.want)
			}
		})
	}

	if !reg.Unregister("my-custom") {
		t.Fatal("expected Unregister to return true for existing adapter")
	}
	if reg.Unregister("my-custom") {
		t.Fatal("expected second Unregister to return false")
	}
}

func TestAdapterRegistry_DiscoverDropinsAndPathPlugins(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable permission bits required")
	}
	root := t.TempDir()
	pluginDir1 := filepath.Join(root, "bin1")
	pluginDir2 := filepath.Join(root, "bin2")
	dropinDir := filepath.Join(root, "probes.d")
	for _, d := range []string{pluginDir1, pluginDir2, dropinDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	stub := "#!/bin/sh\necho '{}'\n"
	writeExec := func(path string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(stub), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}

	// Plugin in bin1 takes precedence over same-named plugin in bin2.
	p1 := filepath.Join(pluginDir1, "rex-probe-linear-tasks")
	p2 := filepath.Join(pluginDir2, "rex-probe-linear-tasks")
	writeExec(p1, 0o700)
	writeExec(p2, 0o700)

	// rex-*-<contract> plugin in bin2.
	p3 := filepath.Join(pluginDir2, "rex-corp-spend.5m.sh")
	writeExec(p3, 0o700)

	// Unrelated executable in PATH must be ignored.
	writeExec(filepath.Join(pluginDir1, "rex-unrelated"), 0o700)

	// Drop-in overriding built-in "claude-code" (inherits SchemaSpendV1).
	dOverride := filepath.Join(dropinDir, "claude-code.3m.sh")
	writeExec(dOverride, 0o700)

	// Drop-in with contract suffix.
	dCustom := filepath.Join(dropinDir, "gpu-cluster-card.30s.sh")
	writeExec(dCustom, 0o700)

	// Unsafe (world-writable) and non-executable files must be skipped and reported.
	unsafePath := filepath.Join(dropinDir, "unsafe-quota.sh")
	writeExec(unsafePath, 0o777)
	nonExecPath := filepath.Join(dropinDir, "README.md")
	writeExec(nonExecPath, 0o600)

	reg := NewAdapterRegistry()
	report, err := reg.Discover(DiscoverOptions{
		PluginDirs: []string{pluginDir1, pluginDir2, filepath.Join(root, "missing-bin")},
		DropinDirs: []string{dropinDir, filepath.Join(root, "missing-dropins")},
	})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}

	// linear-tasks resolved from pluginDir1, not pluginDir2.
	linear, ok := reg.Lookup("linear-tasks")
	if !ok {
		t.Fatal("missing discovered plugin linear-tasks")
	}
	if linear.Source != AdapterSourcePathPlugin || linear.Contract != SchemaTasksV1 || linear.ScriptPath != p1 {
		t.Fatalf("unexpected linear-tasks adapter: %+v", linear)
	}

	// corp-spend discovered with 5m TTL.
	corp, ok := reg.Lookup("corp-spend")
	if !ok {
		t.Fatal("missing discovered plugin corp-spend")
	}
	if corp.Contract != SchemaSpendV1 || corp.TTLSeconds != 300 {
		t.Fatalf("unexpected corp-spend adapter: %+v", corp)
	}

	// claude-code drop-in overrode built-in template and inherited SchemaSpendV1 + provider.
	cc, ok := reg.Lookup("claude-code")
	if !ok {
		t.Fatal("missing claude-code after override")
	}
	if cc.Source != AdapterSourceDropin || cc.Contract != SchemaSpendV1 || cc.Provider != "claude" || cc.TTLSeconds != 180 {
		t.Fatalf("unexpected overridden claude-code: %+v", cc)
	}

	// gpu-cluster-card discovered with inferred SchemaCardV1 and 30s TTL.
	gpu, ok := reg.Lookup("gpu-cluster-card")
	if !ok {
		t.Fatal("missing gpu-cluster-card drop-in")
	}
	if gpu.Contract != SchemaCardV1 || gpu.TTLSeconds != 30 {
		t.Fatalf("unexpected gpu-cluster-card: %+v", gpu)
	}

	// Unrelated PATH binary was not added.
	if _, ok := reg.Lookup("unrelated"); ok {
		t.Fatal("unrelated rex binary without contract suffix should not be discovered")
	}

	// Skipped unsafe & non-executable entries recorded.
	if len(report.Skipped) != 2 {
		t.Fatalf("expected 2 skipped entries, got %d: %+v", len(report.Skipped), report.Skipped)
	}
	if len(report.Replaced) != 1 || report.Replaced[0] != "claude-code" {
		t.Fatalf("expected claude-code in Replaced, got %+v", report.Replaced)
	}
}

func TestAdapterRegistry_BuiltinTemplateMappingsValidateAgainstContracts(t *testing.T) {
	t.Parallel()
	reg := NewAdapterRegistry()
	fixedNow := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	t.Run("claude-code daily format", func(t *testing.T) {
		t.Parallel()
		raw := []byte(`{
  "daily": [
    {
      "date": "2026-12-29",
      "model": "claude-sonnet-4",
      "inputTokens": 12000,
      "outputTokens": 3400,
      "cacheReadTokens": 80000,
      "cacheCreationTokens": 2000,
      "totalTokens": 97400,
      "totalCost": 1.42,
      "sessions": 3
    }
  ],
  "totals": {"totalCost": 1.42, "totalTokens": 97400}
}`)
		_, res, err := reg.TransformAndValidate(context.Background(), "claude-code", raw, fixedNow, "macmini")
		if err != nil {
			t.Fatalf("TransformAndValidate(claude-code): %v", err)
		}
		if res.Schema != SchemaSpendV1 {
			t.Fatalf("schema = %q, want %q", res.Schema, SchemaSpendV1)
		}
		sp := res.Payload.(SpendPayload)
		if len(sp.Entries) != 1 || sp.Entries[0].Provider != "claude" || *sp.Entries[0].CostUSD != 1.42 {
			t.Fatalf("unexpected spend payload: %+v", sp)
		}
	})

	t.Run("claude-code stats-cache format", func(t *testing.T) {
		t.Parallel()
		raw := []byte(`{
  "modelUsage": {
    "claude-opus-4": {
      "inputTokens": 5000,
      "outputTokens": 1500,
      "cacheReadInputTokens": 20000,
      "cacheCreationInputTokens": 1000
    }
  }
}`)
		_, res, err := reg.TransformAndValidate(context.Background(), "claude-code", raw, fixedNow, "macmini")
		if err != nil {
			t.Fatalf("TransformAndValidate(claude-code stats-cache): %v", err)
		}
		sp := res.Payload.(SpendPayload)
		if len(sp.Entries) != 1 || sp.Entries[0].Model != "claude-opus-4" || sp.Entries[0].CostUSD != nil {
			t.Fatalf("unexpected stats-cache spend payload: %+v", sp)
		}
	})

	t.Run("gemini-cli session format", func(t *testing.T) {
		t.Parallel()
		raw := []byte(`{
  "sessions": [
    {
      "sessionId": "sess-1",
      "startTime": "2026-12-29T09:15:00Z",
      "messages": [
        {"type": "user", "content": "hello"},
        {"type": "gemini", "model": "gemini-2.5-pro", "tokens": {"input": 1000, "output": 400, "cached": 500, "thoughts": 250, "total": 2150}},
        {"type": "gemini", "model": "gemini-2.5-pro", "tokens": {"input": 500, "output": 200, "cached": 100, "thoughts": 50, "total": 850}}
      ]
    }
  ]
}`)
		_, res, err := reg.TransformAndValidate(context.Background(), "gemini-cli", raw, fixedNow, "nucbox")
		if err != nil {
			t.Fatalf("TransformAndValidate(gemini-cli): %v", err)
		}
		sp := res.Payload.(SpendPayload)
		if len(sp.Entries) != 1 || sp.Entries[0].Provider != "gemini" || *sp.Entries[0].Requests != 2 || *sp.Entries[0].Tokens.Total != 3000 {
			t.Fatalf("unexpected gemini-cli spend payload: %+v", sp)
		}
	})

	t.Run("opencode storage messages", func(t *testing.T) {
		t.Parallel()
		raw := []byte(`[
  {
    "role": "assistant",
    "providerID": "anthropic",
    "modelID": "claude-sonnet-4",
    "sessionID": "oc-1",
    "cost": 0.35,
    "time": {"created": 1767009600000},
    "tokens": {"input": 2000, "output": 600, "reasoning": 100, "cache": {"read": 4000, "write": 300}}
  },
  {
    "role": "assistant",
    "providerID": "anthropic",
    "modelID": "claude-sonnet-4",
    "sessionID": "oc-2",
    "cost": 0.15,
    "time": {"created": 1767013200000},
    "tokens": {"input": 1000, "output": 400, "reasoning": 0, "cache": {"read": 1000, "write": 0}}
  }
]`)
		_, res, err := reg.TransformAndValidate(context.Background(), "opencode", raw, fixedNow, "macmini")
		if err != nil {
			t.Fatalf("TransformAndValidate(opencode): %v", err)
		}
		sp := res.Payload.(SpendPayload)
		if len(sp.Entries) != 1 || sp.Entries[0].Provider != "anthropic" || *sp.Entries[0].Sessions != 2 || *sp.Entries[0].Tokens.Total != 9400 {
			t.Fatalf("unexpected opencode spend payload: %+v", sp)
		}
	})

	t.Run("beads-summary card and empty queue", func(t *testing.T) {
		t.Parallel()
		raw := []byte(`[
  {"id": "ab-1", "title": "Expand rex adapter layer", "status": "in_progress", "priority": 1},
  {"id": "ab-2", "title": "Blocked on upstream schema", "status": "blocked", "priority": 0, "blocked_by": ["ab-9"]},
  {"id": "ab-3", "title": "Ship release notes", "status": "open", "priority": 2},
  {"id": "ab-4", "title": "Completed task", "status": "closed", "priority": 3}
]`)
		_, res, err := reg.TransformAndValidate(context.Background(), "beads-summary", raw, fixedNow, "macmini")
		if err != nil {
			t.Fatalf("TransformAndValidate(beads-summary): %v", err)
		}
		card := res.Payload.(CardPayload)
		if card.ID != "beads-summary" || card.Tone != "warn" || len(card.Blocks) != 3 {
			t.Fatalf("unexpected beads-summary card: %+v", card)
		}
		if len(card.Blocks[2].Rows) != 3 || card.Blocks[2].Rows[0][0] != "ab-2" {
			t.Fatalf("expected priority-sorted table rows starting with ab-2, got %+v", card.Blocks[2].Rows)
		}

		// Empty array must also produce a valid abacus.card.v1 (max >= 1, empty rows []).
		_, emptyRes, err := reg.TransformAndValidate(context.Background(), "beads-summary", []byte(`[]`), fixedNow, "macmini")
		if err != nil {
			t.Fatalf("TransformAndValidate(beads-summary empty): %v", err)
		}
		emptyCard := emptyRes.Payload.(CardPayload)
		if emptyCard.Tone != "ok" || len(emptyCard.Blocks[2].Rows) != 0 {
			t.Fatalf("unexpected empty beads-summary card: %+v", emptyCard)
		}
	})
}

func TestAdapterRegistry_ValidatePayloadDetectsContractMismatchAndWarnings(t *testing.T) {
	t.Parallel()
	reg := NewAdapterRegistry()

	// Spend payload fed to a quota adapter must fail with contract mismatch.
	spendJSON := []byte(`{"schema":"abacus.spend.v1","collected_at":"2026-12-29T12:00:00Z","entries":[]}`)
	if _, err := reg.ValidatePayload("ccswap", spendJSON); err == nil || !strings.Contains(err.Error(), "contract mismatch") {
		t.Fatalf("expected contract mismatch error, got %v", err)
	}

	// Stale empty payload is valid but surfaces warnings.
	staleQuota := []byte(`{"schema":"abacus.quota.v1","collected_at":"2026-12-29T12:00:00Z","stale":true,"error":"upstream 503","entries":[]}`)
	res, err := reg.ValidatePayload("ccswap", staleQuota)
	if err != nil {
		t.Fatalf("ValidatePayload(stale quota): %v", err)
	}
	if res.Schema != SchemaQuotaV1 || len(res.Warnings) < 3 {
		t.Fatalf("expected warnings for stale/error/empty payload, got %+v", res)
	}

	// Invalid payload fails decoding.
	if _, err := ValidateContractPayload(SchemaTasksV1, []byte(`{"schema":"abacus.tasks.v1"}`)); err == nil {
		t.Fatal("expected missing collected_at validation error")
	}
}

func TestAdapterRegistry_GenerateAndWriteDropinScriptRoundTrips(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable permission bits required")
	}
	reg := NewAdapterRegistry()
	dir := t.TempDir()

	path, err := reg.WriteDropinScript(dir, "beads-summary", DropinScriptOptions{TTL: 5 * time.Minute})
	if err != nil {
		t.Fatalf("WriteDropinScript: %v", err)
	}
	if filepath.Base(path) != "beads-summary.5m.sh" {
		t.Fatalf("dropin filename = %q, want beads-summary.5m.sh", filepath.Base(path))
	}

	// Written script must be immediately accepted by DiscoverDropins with matching Name and TTL.
	dropins, err := DiscoverDropins(dir)
	if err != nil {
		t.Fatalf("DiscoverDropins: %v", err)
	}
	if len(dropins) != 1 || dropins[0].Name != "beads-summary" || dropins[0].TTL != 5*time.Minute {
		t.Fatalf("unexpected discovered dropins: %+v", dropins)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, want := range []string{"#!/usr/bin/env bash", "set -euo pipefail", "'bd' 'list' '--json'", "jq --arg now"} {
		if !strings.Contains(script, want) {
			t.Errorf("generated script missing %q:\n%s", want, script)
		}
	}

	// Custom ScriptTemplate substitutes {{TTL_SECONDS}}.
	if err := reg.Register(AdapterSpec{
		Name:           "templated",
		Contract:       SchemaQuotaV1,
		TTLSeconds:     90,
		ScriptTemplate: "#!/usr/bin/env bash\necho '{\"ttl_seconds\":{{TTL_SECONDS}}}'\n",
	}); err != nil {
		t.Fatal(err)
	}
	fname, body, err := reg.GenerateDropinScript("templated", DropinScriptOptions{TTL: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if fname != "templated.2m.sh" || !strings.Contains(body, `"ttl_seconds":120`) {
		t.Fatalf("unexpected templated script: fname=%q body=%q", fname, body)
	}
}

func TestAdapterRegistry_GenerateConfigStanzaAndDocumentRoundTripTOML(t *testing.T) {
	t.Parallel()
	reg := NewAdapterRegistry()

	// Preset stanza defaults to concise preset = "ccswap".
	stanza, err := reg.GenerateConfigStanza("ccswap", ConfigStanzaOptions{IncludeComments: true})
	if err != nil {
		t.Fatalf("GenerateConfigStanza(ccswap): %v", err)
	}
	if !strings.Contains(stanza, `preset = "ccswap"`) {
		t.Fatalf("expected concise preset stanza, got:\n%s", stanza)
	}

	// Expanded preset stanza emits explicit contract, cmd, and map and still parses cleanly.
	expanded, err := reg.GenerateConfigStanza("ccswap", ConfigStanzaOptions{ExpandPreset: true})
	if err != nil {
		t.Fatalf("GenerateConfigStanza(ccswap expanded): %v", err)
	}
	if !strings.Contains(expanded, `contract = "abacus.quota.v1"`) || !strings.Contains(expanded, `map = `) {
		t.Fatalf("expected expanded stanza, got:\n%s", expanded)
	}
	parsedExpanded, err := core.ParseDeclarativeTOML([]byte("version = 1\n\n" + expanded))
	if err != nil {
		t.Fatalf("ParseDeclarativeTOML(expanded): %v\n%s", err, expanded)
	}
	if err := parsedExpanded.Validate(); err != nil {
		t.Fatalf("Validate(expanded): %v", err)
	}

	// Full document with all built-in presets + templates parses and validates cleanly.
	doc, err := reg.GenerateConfigDocument(nil, ConfigStanzaOptions{IncludeComments: true})
	if err != nil {
		t.Fatalf("GenerateConfigDocument: %v", err)
	}
	cfg, err := core.ParseDeclarativeTOML([]byte(doc))
	if err != nil {
		t.Fatalf("ParseDeclarativeTOML(doc): %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate(doc): %v", err)
	}
	if len(cfg.Probes) != 8 {
		t.Fatalf("expected 8 probes in generated config, got %d", len(cfg.Probes))
	}

	// Drop-in stanza with bearer_token_env validates cleanly.
	dropinStanza, err := reg.GenerateConfigStanza("beads-summary", ConfigStanzaOptions{
		DropinPath:     "~/.config/abacus/probes.d/beads-summary.60s.sh",
		BearerTokenEnv: "ABACUS_BEADS_TOKEN",
	})
	if err != nil {
		t.Fatalf("GenerateConfigStanza(dropin): %v", err)
	}
	dropinCfg, err := core.ParseDeclarativeTOML([]byte("version = 1\n\n" + dropinStanza))
	if err != nil {
		t.Fatalf("ParseDeclarativeTOML(dropin): %v", err)
	}
	if err := dropinCfg.Validate(); err != nil {
		t.Fatalf("Validate(dropin): %v", err)
	}
	if dropinCfg.Probes[0].BearerTokenEnv != "ABACUS_BEADS_TOKEN" {
		t.Fatalf("unexpected bearer_token_env: %+v", dropinCfg.Probes[0])
	}

	// Reject raw secret in BearerTokenEnv.
	if _, err := reg.GenerateConfigStanza("beads-summary", ConfigStanzaOptions{BearerTokenEnv: "Bearer secret"}); err == nil {
		t.Fatal("expected error for invalid bearer_token_env")
	}
}

func TestAdapterRegistry_ConcurrentAccess(t *testing.T) {
	t.Parallel()
	reg := NewAdapterRegistry()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			name := "concurrent-" + string(rune('a'+id))
			_ = reg.Register(AdapterSpec{
				Name:       name,
				Contract:   SchemaQuotaV1,
				Cmd:        []string{"echo", "{}"},
				TTLSeconds: 60,
			})
			_, _ = reg.Lookup(name)
			_ = reg.List()
			_, _ = reg.GenerateConfigStanza(name, ConfigStanzaOptions{})
			_ = reg.Unregister(name)
		}(i)
	}
	wg.Wait()
}

func TestShippedRexProbeTemplates_ValidateAgainstContracts(t *testing.T) {
	t.Parallel()
	templatesDir := filepath.Join("..", "..", "integrations", "rex-probes", "templates")
	reg := NewAdapterRegistry()

	cases := []struct {
		adapter  string
		file     string
		wantTTL  time.Duration
		contract string
		envVar   string
		fixture  string
		ext      string
	}{
		{
			adapter:  "claude-code",
			file:     "claude-code.2m.sh",
			wantTTL:  2 * time.Minute,
			contract: SchemaSpendV1,
			envVar:   "CLAUDE_CODE_INPUT_FILE",
			ext:      ".jsonl",
			fixture:  "{\"timestamp\":\"2026-12-29T10:00:00Z\",\"sessionId\":\"s1\",\"costUSD\":0.45,\"message\":{\"model\":\"claude-sonnet-4\",\"usage\":{\"input_tokens\":1000,\"output_tokens\":200,\"cache_read_input_tokens\":3000,\"cache_creation_input_tokens\":500}}}\n",
		},
		{
			adapter:  "gemini-cli",
			file:     "gemini-cli.2m.sh",
			wantTTL:  2 * time.Minute,
			contract: SchemaSpendV1,
			envVar:   "GEMINI_CLI_INPUT_FILE",
			ext:      ".json",
			fixture:  `{"sessions":[{"sessionId":"g1","startTime":"2026-12-29T09:00:00Z","messages":[{"model":"gemini-2.5-pro","tokens":{"input":800,"output":250,"cached":100,"thoughts":150,"total":1300}}]}]}`,
		},
		{
			adapter:  "opencode",
			file:     "opencode.2m.sh",
			wantTTL:  2 * time.Minute,
			contract: SchemaSpendV1,
			envVar:   "OPENCODE_INPUT_FILE",
			ext:      ".json",
			fixture:  `[{"role":"assistant","providerID":"anthropic","modelID":"claude-sonnet-4","sessionID":"o1","cost":0.25,"time":{"created":1767009600000},"tokens":{"input":500,"output":150,"reasoning":50,"cache":{"read":1000,"write":100}}}]`,
		},
		{
			adapter:  "beads-summary",
			file:     "beads-summary.60s.sh",
			wantTTL:  60 * time.Second,
			contract: SchemaCardV1,
			envVar:   "BEADS_INPUT_FILE",
			ext:      ".json",
			fixture:  `[{"id":"ab-1","title":"Adapter layer","status":"in_progress","priority":1},{"id":"ab-2","title":"Done","status":"closed","priority":2}]`,
		},
	}

	// Verify all 4 template files exist, parse with SwiftBar TTL filenames, and match registry built-ins.
	for _, tc := range cases {
		fullPath := filepath.Join(templatesDir, tc.file)
		info, err := os.Stat(fullPath)
		if err != nil {
			t.Fatalf("template %s missing: %v", tc.file, err)
		}
		if info.IsDir() {
			t.Fatalf("template %s is a directory", tc.file)
		}
		parsedName, parsedTTL := parseDropinFilename(tc.file)
		if parsedName != tc.adapter || parsedTTL != tc.wantTTL {
			t.Fatalf("parseDropinFilename(%q) = (%q, %v), want (%q, %v)", tc.file, parsedName, parsedTTL, tc.adapter, tc.wantTTL)
		}
		spec, ok := reg.Lookup(tc.adapter)
		if !ok || spec.Contract != tc.contract {
			t.Fatalf("registry lookup(%q) = (%+v, %v), want contract %q", tc.adapter, spec, ok, tc.contract)
		}
	}

	if runtime.GOOS == "windows" {
		t.Skip("shell templates require POSIX bash")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available on PATH")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available on PATH")
	}

	tmpDir := t.TempDir()
	for _, tc := range cases {
		tc := tc
		t.Run(tc.adapter, func(t *testing.T) {
			t.Parallel()
			fixturePath := filepath.Join(tmpDir, tc.adapter+tc.ext)
			if err := os.WriteFile(fixturePath, []byte(tc.fixture), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			scriptPath := filepath.Join(templatesDir, tc.file)
			cmd := exec.CommandContext(ctx, "bash", scriptPath)
			cmd.Env = append(os.Environ(),
				"ABACUS_NOW=2026-12-29T12:00:00Z",
				"ABACUS_HOST=test-host",
				tc.envVar+"="+fixturePath,
			)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("run %s failed: %v", tc.file, err)
			}
			res, err := reg.ValidatePayload(tc.adapter, out)
			if err != nil {
				t.Fatalf("ValidatePayload(%s) failed: %v\noutput: %s", tc.adapter, err, string(out))
			}
			if res.Schema != tc.contract {
				t.Fatalf("schema = %q, want %q", res.Schema, tc.contract)
			}
		})
	}
}
