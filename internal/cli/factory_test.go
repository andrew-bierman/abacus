package cli_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

func TestFactoryDemoJSONAndText(t *testing.T) {
	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out:    &out,
		Err:    &errBuf,
		Getenv: func(string) string { return "" },
		Build: func(cli.Options) *core.Registry {
			return core.NewRegistry(lambe.NewDemo(), demo.NewTasks(), demo.NewAgents())
		},
	}

	code := cli.Run([]string{"factory", "--demo", "--json"}, d)
	if code != core.ExitOK {
		t.Fatalf("factory --demo --json failed with %d: %s", code, errBuf.String())
	}

	var envelope struct {
		SchemaVersion int  `json:"schema_version"`
		Demo          bool `json:"demo"`
		core.FactorySnapshot
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if envelope.SchemaVersion != 1 || !envelope.Demo {
		t.Fatalf("unexpected envelope metadata: %+v", envelope)
	}
	if envelope.TotalRuns == 0 && envelope.TotalAgents == 0 && len(envelope.Events) == 0 {
		t.Fatalf("expected demo factory snapshot to contain runs/agents/events, got %+v", envelope.FactorySnapshot)
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run([]string{"factory", "--demo"}, d)
	if code != core.ExitOK {
		t.Fatalf("factory --demo failed with %d: %s", code, errBuf.String())
	}
	text := out.String()
	if !strings.Contains(text, "Factory  demo") {
		t.Fatalf("expected demo header in output, got:\n%s", text)
	}
}

func TestFactoryHelpAndUsageErrors(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := cli.Run([]string{"factory", "--help"}, cli.Deps{Out: &out, Err: &errBuf})
	if code != core.ExitOK {
		t.Fatalf("factory --help = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "Live host lanes") {
		t.Fatalf("expected factory help purpose, got:\n%s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run([]string{"factory", "unexpected"}, cli.Deps{Out: &out, Err: &errBuf})
	if code != core.ExitUsage {
		t.Fatalf("factory unexpected = %d, want ExitUsage (%d)", code, core.ExitUsage)
	}
	if !strings.Contains(errBuf.String(), "unexpected argument") {
		t.Fatalf("expected unexpected argument message, got:\n%s", errBuf.String())
	}
}

func TestFactoryIdleAndPopulatedRegistry(t *testing.T) {
	var out, errBuf bytes.Buffer
	idle := cli.Deps{
		Out:    &out,
		Err:    &errBuf,
		Getenv: func(string) string { return "" },
		Build:  func(cli.Options) *core.Registry { return core.NewRegistry() },
	}
	if code := cli.Run([]string{"factory"}, idle); code != core.ExitOK {
		t.Fatalf("idle factory = %d: %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Factory is idle") {
		t.Fatalf("expected idle message, got:\n%s", out.String())
	}
}

func TestFactoryHostAndAttentionFilters(t *testing.T) {
	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out:    &out,
		Err:    &errBuf,
		Getenv: func(string) string { return "" },
		Build: func(cli.Options) *core.Registry {
			return core.NewRegistry(lambe.NewDemo(), demo.NewTasks(), demo.NewAgents())
		},
	}

	// Unfiltered demo baseline
	if code := cli.Run([]string{"factory", "--demo", "--json"}, d); code != core.ExitOK {
		t.Fatalf("baseline failed: %d %s", code, errBuf.String())
	}
	var base core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &base); err != nil {
		t.Fatalf("unmarshal baseline: %v", err)
	}
	if len(base.Lanes) == 0 {
		t.Fatal("expected at least 1 lane in demo baseline")
	}
	targetHost := base.Lanes[0].Host

	// --host filter matching first lane's host
	out.Reset()
	errBuf.Reset()
	if code := cli.Run([]string{"factory", "--demo", "--host", strings.ToUpper(targetHost), "--json"}, d); code != core.ExitOK {
		t.Fatalf("host filter failed: %d %s", code, errBuf.String())
	}
	var byHost core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &byHost); err != nil {
		t.Fatalf("unmarshal host filter: %v", err)
	}
	if byHost.HostCount != 1 || len(byHost.Lanes) != 1 || !strings.EqualFold(byHost.Lanes[0].Host, targetHost) {
		t.Fatalf("expected only host %q, got %+v", targetHost, byHost.Lanes)
	}

	// --host filter matching nonexistent host returns idle
	out.Reset()
	errBuf.Reset()
	if code := cli.Run([]string{"factory", "--demo", "--host", "nonexistent-host"}, d); code != core.ExitOK {
		t.Fatalf("missing host filter failed: %d %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Factory is idle") {
		t.Fatalf("expected idle output for unmatched host, got:\n%s", out.String())
	}

	// --attention filter keeps only attention/warn/fail items
	out.Reset()
	errBuf.Reset()
	if code := cli.Run([]string{"factory", "--demo", "--attention", "--json"}, d); code != core.ExitOK {
		t.Fatalf("attention filter failed: %d %s", code, errBuf.String())
	}
	var attn core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &attn); err != nil {
		t.Fatalf("unmarshal attention filter: %v", err)
	}
	if attn.NeedsYouCount != len(base.Attention) {
		t.Fatalf("expected NeedsYouCount %d, got %d", len(base.Attention), attn.NeedsYouCount)
	}
	for _, ev := range attn.Events {
		if ev.Tone != core.ToneFail && ev.Tone != core.ToneWarn {
			t.Fatalf("expected only warn/fail events under --attention, got %+v", ev)
		}
	}
}
