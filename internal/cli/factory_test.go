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

func TestFactoryWatchNDJSONAndOfflineOnly(t *testing.T) {
	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out:    &out,
		Err:    &errBuf,
		Getenv: func(string) string { return "" },
		Build: func(cli.Options) *core.Registry {
			return core.NewRegistry(lambe.NewDemo(), demo.NewTasks(), demo.NewAgents())
		},
	}

	// --watch --count 2 --interval 10ms --ndjson emits 2 valid single-line JSON snapshots.
	code := cli.Run([]string{"factory", "--demo", "--watch", "--count", "2", "--interval", "10ms", "--ndjson"}, d)
	if code != core.ExitOK {
		t.Fatalf("factory --watch --ndjson code=%d err=%q", code, errBuf.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 NDJSON lines, got %d:\n%s", len(lines), out.String())
	}
	for i, ln := range lines {
		var snap core.FactorySnapshot
		if err := json.Unmarshal([]byte(ln), &snap); err != nil {
			t.Fatalf("line %d invalid JSON: %v (%q)", i, err, ln)
		}
		if snap.HostCount == 0 {
			t.Fatalf("line %d expected non-zero HostCount, got %+v", i, snap)
		}
	}

	// --watch text mode separates frames cleanly.
	out.Reset()
	errBuf.Reset()
	code = cli.Run([]string{"factory", "--demo", "--watch", "--count", "2", "--interval", "10ms"}, d)
	if code != core.ExitOK || !strings.Contains(out.String(), "---") {
		t.Fatalf("factory --watch text failed: code=%d err=%q out:\n%s", code, errBuf.String(), out.String())
	}

	// --offline-only on healthy demo hosts yields empty/idle snapshot.
	out.Reset()
	errBuf.Reset()
	code = cli.Run([]string{"factory", "--demo", "--offline-only", "--json"}, d)
	if code != core.ExitOK {
		t.Fatalf("factory --offline-only code=%d err=%q", code, errBuf.String())
	}
	var offSnap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &offSnap); err != nil {
		t.Fatalf("decode offline-only json: %v", err)
	}
	if offSnap.HostCount != 0 {
		t.Fatalf("expected 0 offline lanes in demo, got %+v", offSnap.Lanes)
	}

	// Invalid --interval / --count return ExitUsage.
	out.Reset()
	errBuf.Reset()
	if got := cli.Run([]string{"factory", "--watch", "--interval", "1ms"}, d); got != core.ExitUsage {
		t.Fatalf("expected ExitUsage for --interval 1ms, got %d", got)
	}
	out.Reset()
	errBuf.Reset()
	if got := cli.Run([]string{"factory", "--watch", "--count", "-1"}, d); got != core.ExitUsage {
		t.Fatalf("expected ExitUsage for --count -1, got %d", got)
	}
}
