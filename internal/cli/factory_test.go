package cli_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrew-bierman/abacus/adapters/lambe/module"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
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

func TestFactoryRemoteFleetMergeAndErrors(t *testing.T) {
	nucboxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/factory" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fleet-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(core.FactorySnapshot{
			CollectedAt: "2026-12-30T12:00:00Z",
			Attention: []core.FactoryAttentionItem{
				{Kind: "needs-input", ID: "ab-900", Host: "local", Reason: "approve deploy", Tone: core.ToneFail},
			},
			Lanes: []core.FactoryHostLane{
				{
					Host:         "local",
					QuotaSummary: "5h 42%",
					ActiveCount:  1,
					Items: []core.FactoryLaneItem{
						{Key: "agent:local:ag-1", Kind: "agent", ID: "abacus", Title: "ship factory", Host: "local", State: "running", Tone: core.ToneOK},
					},
				},
			},
			Events: []core.FactoryEvent{
				{ID: "ab-900", Title: "Remote event", FromStage: "In progress", ToStage: "Needs input", Host: "local", At: "2026-12-30T12:00:00Z", Tone: core.ToneFail},
			},
		})
	}))
	defer nucboxSrv.Close()

	// Legacy host pre-#543 returns 404 on /v1/factory and is skipped gracefully.
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer legacySrv.Close()

	// Unhealthy host returns 503 and surfaces as offline lane + unreachable Needs You alert.
	downSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer downSrv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := `version = 1

[hub]
mode = "hub"

[[hub.hosts]]
name = "nucbox"
url = "` + nucboxSrv.URL + `"
bearer_token_env = "FLEET_TOKEN"

[[hub.hosts]]
name = "legacy-box"
url = "` + legacySrv.URL + `"

[[hub.hosts]]
name = "hetzner-5"
url = "` + downSrv.URL + `"
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out: &out,
		Err: &errBuf,
		Getenv: func(k string) string {
			if k == "FLEET_TOKEN" {
				return "fleet-secret"
			}
			return ""
		},
		Build: func(cli.Options) *core.Registry { return core.NewRegistry() },
	}

	// 1. --fleet loads [[hub.hosts]] from --config, rewrites remote "local" -> "nucbox", skips 404, marks 503 offline.
	code := cli.Run([]string{"factory", "--fleet", "--config", cfgPath, "--json"}, d)
	if code != core.ExitOK {
		t.Fatalf("factory --config failed: code=%d err=%q", code, errBuf.String())
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("decode merged factory json: %v\n%s", err, out.String())
	}
	if snap.HostCount != 2 || snap.TotalAgents != 1 || snap.NeedsYouCount != 2 {
		t.Fatalf("unexpected merged counts: host=%d agents=%d needs_you=%d snap=%+v", snap.HostCount, snap.TotalAgents, snap.NeedsYouCount, snap)
	}
	if len(snap.OfflineHosts) != 1 || snap.OfflineHosts[0] != "hetzner-5" {
		t.Fatalf("expected hetzner-5 offline (and legacy-box skipped on 404), got %+v", snap.OfflineHosts)
	}
	var foundNucbox bool
	for _, l := range snap.Lanes {
		if l.Host == "nucbox" {
			foundNucbox = true
			if l.QuotaSummary != "5h 42%" || len(l.Items) != 1 || l.Items[0].Host != "nucbox" || l.Items[0].Key != "agent:nucbox:ag-1" {
				t.Fatalf("expected remote local lane rewritten to nucbox, got %+v", l)
			}
		}
	}
	if !foundNucbox {
		t.Fatalf("expected nucbox lane in merged snapshot, got %+v", snap.Lanes)
	}

	// 2. --offline-only filters merged fleet to hetzner-5 only.
	out.Reset()
	errBuf.Reset()
	code = cli.Run([]string{"factory", "--fleet", "--config", cfgPath, "--offline-only", "--json"}, d)
	if code != core.ExitOK {
		t.Fatalf("factory --offline-only failed: code=%d err=%q", code, errBuf.String())
	}
	var offSnap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &offSnap); err != nil {
		t.Fatalf("decode offline-only json: %v", err)
	}
	if offSnap.HostCount != 1 || offSnap.Lanes[0].Host != "hetzner-5" || !offSnap.Lanes[0].Offline {
		t.Fatalf("expected only hetzner-5 offline lane, got %+v", offSnap)
	}

	// 3. Ad-hoc --remote with --bearer-env works with zero config file.
	out.Reset()
	errBuf.Reset()
	code = cli.Run([]string{"factory", "--remote", nucboxSrv.URL, "--bearer-env", "FLEET_TOKEN", "--json"}, d)
	if code != core.ExitOK {
		t.Fatalf("factory --remote failed: code=%d err=%q", code, errBuf.String())
	}
	var adhoc core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &adhoc); err != nil {
		t.Fatalf("decode adhoc json: %v", err)
	}
	if adhoc.HostCount != 1 || adhoc.TotalAgents != 1 || adhoc.NeedsYouCount != 1 {
		t.Fatalf("unexpected adhoc remote snapshot: %+v", adhoc)
	}

	// 4. Usage guards: --demo + --fleet / --remote, and invalid/credentialed --remote URLs fail with ExitUsage.
	for _, bad := range [][]string{
		{"factory", "--demo", "--fleet"},
		{"factory", "--demo", "--remote", nucboxSrv.URL},
		{"factory", "--remote", "ftp://nucbox:8420"},
		{"factory", "--remote", "http://:8420"},
		{"factory", "--remote", "http://user:pass@nucbox:8420"},
	} {
		out.Reset()
		errBuf.Reset()
		if got := cli.Run(bad, d); got != core.ExitUsage {
			t.Fatalf("expected ExitUsage for %v, got %d (err=%q)", bad, got, errBuf.String())
		}
	}
}

func TestFactoryRemoteUsesHubTokenEnvFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/factory" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer hub-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(core.FactorySnapshot{
			Lanes: []core.FactoryHostLane{
				{Host: "local", Items: []core.FactoryLaneItem{
					{Key: "agent:local:ag-1", Kind: "agent", ID: "abacus", Host: "local", State: "running", Tone: core.ToneOK},
				}},
			},
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := `version = 1

[hub]
mode = "hub"
token_env = "HUB_TOKEN"

[[hub.hosts]]
name = "peer"
url = "` + srv.URL + `"
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out: &out,
		Err: &errBuf,
		Getenv: func(k string) string {
			if k == "HUB_TOKEN" {
				return "  hub-secret\n"
			}
			return ""
		},
		Build: func(cli.Options) *core.Registry { return core.NewRegistry() },
	}
	if code := cli.Run([]string{"factory", "--fleet", "--config", cfgPath, "--json"}, d); code != core.ExitOK {
		t.Fatalf("factory --config failed: code=%d err=%q", code, errBuf.String())
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("decode merged factory json: %v\n%s", err, out.String())
	}
	if snap.HostCount != 1 || len(snap.OfflineHosts) != 0 || snap.TotalAgents != 1 {
		t.Fatalf("expected authorized peer lane using hub.token_env fallback, got %+v", snap)
	}
	if snap.Lanes[0].Host != "peer" || snap.Lanes[0].Items[0].Host != "peer" {
		t.Fatalf("expected local host rewritten to peer, got %+v", snap.Lanes[0])
	}
}

func TestFactoryRemoteSanitizesHostileSnapshotAndOfflineLanes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/factory" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(core.FactorySnapshot{
			Attention: []core.FactoryAttentionItem{
				{
					Kind: "needs-input", ID: "ab-\x1b[31m9", Host: "local\x07",
					Reason: "approve\nnow", Detail: "ok\x1b[2J", Since: "today\t",
					Tone: core.ToneFail, Origin: core.Origin{Instance: "i\x07", SSHHost: "s\x07", ReadOnly: "r\x07"},
				},
			},
			Lanes: []core.FactoryHostLane{
				{
					Host: "local\x07", QuotaSummary: "q\x07", SpendSummary: "s\x07", Offline: true,
					Items: []core.FactoryLaneItem{
						{
							Key: "agent:local:ag-1", Kind: "agent", ID: "ag\x1b[1m", Title: "ship\x07",
							Host: "local", Step: "build\n", State: "running", Workflow: "wf\x07",
							Actor: "me\x07", Duration: "1m\x07", Tone: core.ToneOK, Detail: "d\x07",
							Origin: core.Origin{Instance: "i\x07", SSHHost: "s\x07", ReadOnly: "r\x07"},
						},
					},
				},
			},
			Events: []core.FactoryEvent{
				{
					ID: "ev\x1b", Title: "t\x07", FromStage: "a\n", ToStage: "b\x07",
					Host: "local\x07", Detail: "d\x07", At: "now\t", Tone: core.ToneFail,
					Origin: core.Origin{Instance: "i\x07", SSHHost: "s\x07", ReadOnly: "r\x07"},
				},
			},
			OfflineHosts: []string{"other\x07"},
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := `version = 1

[[hub.hosts]]
name = "peer"
url = "` + srv.URL + `"
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out:    &out,
		Err:    &errBuf,
		Getenv: func(string) string { return "" },
		Build:  func(cli.Options) *core.Registry { return core.NewRegistry() },
	}
	if code := cli.Run([]string{"factory", "--fleet", "--config", cfgPath, "--json"}, d); code != core.ExitOK {
		t.Fatalf("factory --config failed: code=%d err=%q", code, errBuf.String())
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("decode merged factory json: %v\n%s", err, out.String())
	}
	checkClean := func(label, s string) {
		if strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			t.Errorf("%s leaked control characters: %q", label, s)
		}
	}
	if len(snap.Attention) != 1 || len(snap.Lanes) != 2 || len(snap.Events) != 1 {
		t.Fatalf("unexpected merged shape: %+v", snap)
	}
	a := snap.Attention[0]
	for label, s := range map[string]string{
		"attention.kind": a.Kind, "attention.id": a.ID, "attention.host": a.Host,
		"attention.reason": a.Reason, "attention.detail": a.Detail, "attention.since": a.Since,
		"attention.instance": a.Instance, "attention.ssh_host": a.SSHHost, "attention.read_only": a.ReadOnly,
	} {
		checkClean(label, s)
	}
	if a.Host != "peer" {
		t.Fatalf("expected rewritten attention host peer, got %q", a.Host)
	}
	var l core.FactoryHostLane
	for _, lane := range snap.Lanes {
		if lane.Host == "peer" {
			l = lane
			break
		}
	}
	checkClean("lane.host", l.Host)
	checkClean("lane.quota", l.QuotaSummary)
	checkClean("lane.spend", l.SpendSummary)
	if l.Host != "peer" || !l.Offline || len(l.Items) != 1 {
		t.Fatalf("expected offline peer lane with one item, got %+v", l)
	}
	it := l.Items[0]
	for label, s := range map[string]string{
		"item.id": it.ID, "item.title": it.Title, "item.host": it.Host, "item.step": it.Step,
		"item.state": it.State, "item.workflow": it.Workflow, "item.actor": it.Actor,
		"item.duration": it.Duration, "item.detail": it.Detail,
		"item.instance": it.Instance, "item.ssh_host": it.SSHHost, "item.read_only": it.ReadOnly,
	} {
		checkClean(label, s)
	}
	if it.Host != "peer" {
		t.Fatalf("expected rewritten item host peer, got %q", it.Host)
	}
	ev := snap.Events[0]
	for label, s := range map[string]string{
		"event.id": ev.ID, "event.title": ev.Title, "event.from": ev.FromStage, "event.to": ev.ToStage,
		"event.host": ev.Host, "event.detail": ev.Detail, "event.at": ev.At,
		"event.instance": ev.Instance, "event.ssh_host": ev.SSHHost, "event.read_only": ev.ReadOnly,
	} {
		checkClean(label, s)
	}
	if ev.Host != "peer" {
		t.Fatalf("expected rewritten event host peer, got %q", ev.Host)
	}
	if len(snap.OfflineHosts) != 2 || snap.OfflineHosts[0] != "other" || snap.OfflineHosts[1] != "peer" {
		t.Fatalf("expected sorted offline hosts [other peer], got %+v", snap.OfflineHosts)
	}
}

func TestFactoryConfigAloneDoesNotFetchRemotePeers(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(core.FactorySnapshot{
			Lanes: []core.FactoryHostLane{
				{Host: "local", Items: []core.FactoryLaneItem{
					{Key: "agent:local:ag-1", Kind: "agent", ID: "abacus", Host: "local", State: "running", Tone: core.ToneOK},
				}},
			},
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := `version = 1

[[hub.hosts]]
name = "peer"
url = "` + srv.URL + `"
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out:    &out,
		Err:    &errBuf,
		Getenv: func(string) string { return "" },
		Build:  func(cli.Options) *core.Registry { return core.NewRegistry() },
	}
	if code := cli.Run([]string{"factory", "--config", cfgPath, "--json"}, d); code != core.ExitOK {
		t.Fatalf("factory --config failed: code=%d err=%q", code, errBuf.String())
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("factory --config contacted remote peers %d times, want 0", got)
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("decode factory json: %v\n%s", err, out.String())
	}
	if snap.HostCount != 0 || snap.TotalAgents != 0 || snap.TotalRuns != 0 || snap.NeedsYouCount != 0 {
		t.Fatalf("factory --config without --fleet should stay local, got %+v", snap)
	}
}

func TestFactoryFleetUsesAbacusConfigAndHomeExpansion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/factory" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(core.FactorySnapshot{
			Lanes: []core.FactoryHostLane{
				{Host: "local", Items: []core.FactoryLaneItem{
					{Key: "agent:local:ag-1", Kind: "agent", ID: "abacus", Host: "local", State: "running", Tone: core.ToneOK},
				}},
			},
		})
	}))
	defer srv.Close()

	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, "custom")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.toml")
	toml := `version = 1

[[hub.hosts]]
name = "peer"
url = "` + srv.URL + `"
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}

	checkPeer := func(label string, d cli.Deps, args []string) {
		t.Helper()
		var out, errBuf bytes.Buffer
		d.Out = &out
		d.Err = &errBuf
		if code := cli.Run(args, d); code != core.ExitOK {
			t.Fatalf("%s failed: code=%d err=%q", label, code, errBuf.String())
		}
		var snap core.FactorySnapshot
		if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
			t.Fatalf("%s decode: %v\n%s", label, err, out.String())
		}
		if snap.HostCount != 1 || snap.TotalAgents != 1 || snap.Lanes[0].Host != "peer" || snap.Lanes[0].Items[0].Host != "peer" {
			t.Fatalf("%s expected merged peer lane, got %+v", label, snap)
		}
	}

	newDeps := func(env map[string]string) cli.Deps {
		return cli.Deps{
			Getenv: func(k string) string { return env[k] },
			Build:  func(cli.Options) *core.Registry { return core.NewRegistry() },
		}
	}

	// --fleet reads ABACUS_CONFIG and expands ~ in it.
	checkPeer("ABACUS_CONFIG with ~", newDeps(map[string]string{"ABACUS_CONFIG": "~/custom/config.toml"}), []string{"factory", "--fleet", "--json"})
	// --fleet with explicit --config expands ~ too.
	checkPeer("--config with ~", newDeps(nil), []string{"factory", "--fleet", "--config", "~/custom/config.toml", "--json"})
}

func TestFactoryRemotePeersOnDifferentPortsStayDistinct(t *testing.T) {
	newServer := func(id string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/factory" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(core.FactorySnapshot{
				Lanes: []core.FactoryHostLane{
					{Host: "local", Items: []core.FactoryLaneItem{
						{Key: "agent:local:" + id, Kind: "agent", ID: id, Host: "local", State: "running", Tone: core.ToneOK},
					}},
				},
			})
		}))
	}
	srvA := newServer("a")
	defer srvA.Close()
	srvB := newServer("b")
	defer srvB.Close()

	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out:    &out,
		Err:    &errBuf,
		Getenv: func(string) string { return "" },
		Build:  func(cli.Options) *core.Registry { return core.NewRegistry() },
	}
	if code := cli.Run([]string{"factory", "--remote", srvA.URL, "--remote", srvB.URL, "--json"}, d); code != core.ExitOK {
		t.Fatalf("factory --remote failed: code=%d err=%q", code, errBuf.String())
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("decode merged factory json: %v\n%s", err, out.String())
	}
	if snap.HostCount != 2 || snap.TotalAgents != 2 || len(snap.Lanes) != 2 {
		t.Fatalf("expected two distinct peer lanes, got %+v", snap)
	}
	seenHosts := map[string]bool{}
	seenIDs := map[string]bool{}
	for _, lane := range snap.Lanes {
		if seenHosts[strings.ToLower(lane.Host)] {
			t.Fatalf("duplicate lane host %q in %+v", lane.Host, snap.Lanes)
		}
		seenHosts[strings.ToLower(lane.Host)] = true
		for _, it := range lane.Items {
			seenIDs[it.ID] = true
		}
	}
	if !seenIDs["a"] || !seenIDs["b"] {
		t.Fatalf("expected both peers' items, got ids=%v", seenIDs)
	}
}

func TestFactoryRemoteFilteredTotalsIncludeTaskItems(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/factory" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(core.FactorySnapshot{
			Lanes: []core.FactoryHostLane{
				{Host: "local", Items: []core.FactoryLaneItem{
					{Key: "task:local:t-1", Kind: "task", ID: "t-1", Title: "ship it", Host: "local", State: "in_progress", Tone: core.ToneInfo},
				}},
			},
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	toml := `version = 1

[[hub.hosts]]
name = "peer"
url = "` + srv.URL + `"
`
	if err := os.WriteFile(cfgPath, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	deps := func() (cli.Deps, *bytes.Buffer, *bytes.Buffer) {
		var out, errBuf bytes.Buffer
		return cli.Deps{
			Out:    &out,
			Err:    &errBuf,
			Getenv: func(string) string { return "" },
			Build:  func(cli.Options) *core.Registry { return core.NewRegistry() },
		}, &out, &errBuf
	}

	d, out, errBuf := deps()
	if code := cli.Run([]string{"factory", "--fleet", "--config", cfgPath, "--json"}, d); code != core.ExitOK {
		t.Fatalf("unfiltered factory failed: code=%d err=%q", code, errBuf.String())
	}
	var unfiltered core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &unfiltered); err != nil {
		t.Fatalf("decode unfiltered: %v\n%s", err, out.String())
	}
	if unfiltered.TotalRuns != 1 {
		t.Fatalf("unfiltered TotalRuns = %d, want 1", unfiltered.TotalRuns)
	}

	d, out, errBuf = deps()
	if code := cli.Run([]string{"factory", "--fleet", "--config", cfgPath, "--host", "peer", "--json"}, d); code != core.ExitOK {
		t.Fatalf("filtered factory failed: code=%d err=%q", code, errBuf.String())
	}
	var filtered core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &filtered); err != nil {
		t.Fatalf("decode filtered: %v\n%s", err, out.String())
	}
	if filtered.HostCount != 1 || filtered.TotalRuns != 1 {
		t.Fatalf("filtered snapshot should keep task total: host=%d total_runs=%d snap=%+v", filtered.HostCount, filtered.TotalRuns, filtered)
	}
}
