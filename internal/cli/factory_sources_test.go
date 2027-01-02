package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

func scriptAdapter(t *testing.T, name, body string) []string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\ncase \"$1\" in\n"+body+"\n*) echo \"unknown verb: $1\" >&2; exit 2 ;;\nesac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return []string{p}
}

// queueAdapter answers every read verb, as lambe's does.
const queueAdapter = `runs) echo '{"schema_version":1,"runs":[{"id":"ISS-1","state":"running","machine":"bot-builder-01"}]}' ;;
queue) echo '{"schema_version":1,"queue":[]}' ;;
history) echo '{"schema_version":1,"history":[]}' ;;
attention) echo '{"schema_version":1,"attention":[{"kind":"needs-input","id":"ISS-1","host":"bot-builder-01","reason":"needs input","tone":"fail"}]}' ;;`

// sessionAdapter claims no queue or history, as omnigent's does not.
const sessionAdapter = `version) echo '{"version":"1","api_version":1,"capabilities":{"lanes":true,"attention":true,"runs":true}}' ;;
lanes) echo '{"schema_version":1,"lanes":[{"host":"bot-builder-01","active_count":0,"blocked_count":1,"stalled_count":0,"items":[{"key":"session:bot-builder-01:c1","kind":"session","id":"c1","title":"Build the search page","host":"bot-builder-01","state":"failed","actor":"codex","tone":"fail","url":"https://sessions.example/c/c1"},{"key":"session:bot-builder-01:c2","kind":"session","id":"c2","title":"Old import","host":"bot-builder-01","state":"failed","tone":"muted"}]}]}' ;;
attention) echo '{"schema_version":1,"attention":[{"kind":"failed","id":"c1","title":"Build the search page","host":"bot-builder-01","reason":"failed 2h ago","detail":"codex","tone":"fail","url":"https://sessions.example/c/c1"}]}' ;;
runs) echo '{"schema_version":1,"runs":[]}' ;;`

const refusedAdapter = `lanes|attention) echo '{"schema_version":1,"error":{"code":"failed","message":"Omnigent at http://127.0.0.1:1 answered 401 to /v1/sessions"}}'; exit 1 ;;
doctor) echo '[{"name":"sessions","status":"fail","detail":"answered 401"}]'; exit 1 ;;`

func factoryDeps(primary []string, extra ...core.FactorySource) (cli.Deps, *bytes.Buffer) {
	var out bytes.Buffer
	return cli.Deps{
		Out: &out, Err: &bytes.Buffer{},
		FactoryAdapter: func(cli.Options) []string { return primary },
		FactorySources: func(cli.Options) []core.FactorySource { return extra },
		Build:          func(cli.Options) *core.Registry { return core.NewRegistry() },
	}, &out
}

func readFactory(t *testing.T, d cli.Deps, out *bytes.Buffer) core.FactorySnapshot {
	t.Helper()
	if code := cli.Run([]string{"factory", "--json"}, d); code != core.ExitOK {
		t.Fatalf("factory = %d", code)
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	return snap
}

func attentionLabels(s core.FactorySnapshot) string {
	var l []string
	for _, a := range s.Attention {
		l = append(l, a.Kind+":"+a.Label())
	}
	return strings.Join(l, ", ")
}

func TestFactoryShowsTheQueueAdapterAndASourceTogether(t *testing.T) {
	d, out := factoryDeps(scriptAdapter(t, "lambe", queueAdapter), core.FactorySource{Name: "omnigent", Command: scriptAdapter(t, "omnigent", sessionAdapter)})
	snap := readFactory(t, d, out)
	if got := attentionLabels(snap); got != "needs-input:ISS-1, failed:Build the search page" {
		t.Errorf("attention = %s", got)
	}
	// One machine, one lane, both kinds of work; the old failure is listed and not counted.
	if len(snap.Lanes) != 1 || len(snap.Lanes[0].Items) != 3 || snap.Lanes[0].ActiveCount != 1 || snap.Lanes[0].BlockedCount != 1 || snap.TotalRuns != 3 {
		t.Errorf("lanes = %+v, total %d", snap.Lanes, snap.TotalRuns)
	}
	if u := snap.Attention[len(snap.Attention)-1].URL; u != "https://sessions.example/c/c1" {
		t.Errorf("url = %q", u)
	}
}

// An adapter that claims no queue or history was dropped whole, without a word.
func TestFactoryShowsAConfiguredAdapterWithoutAQueue(t *testing.T) {
	d, out := factoryDeps(scriptAdapter(t, "sessions.sh", sessionAdapter))
	snap := readFactory(t, d, out)
	if len(snap.Lanes) != 1 || len(snap.Lanes[0].Items) != 2 || attentionLabels(snap) != "failed:Build the search page" {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestFactoryAndDoctorSayWhenASourceCannotBeRead(t *testing.T) {
	src := core.FactorySource{Name: "omnigent", Command: scriptAdapter(t, "omnigent", refusedAdapter)}
	d, out := factoryDeps(scriptAdapter(t, "lambe", queueAdapter), src)
	snap := readFactory(t, d, out)
	if len(snap.Attention) != 2 || snap.Attention[0].Kind != core.FactorySourceError || snap.Attention[0].ID != "omnigent" || !strings.Contains(snap.Attention[0].Detail, "401") {
		t.Errorf("attention = %+v, want the failed read first and lambe's item kept", snap.Attention)
	}
	d, out = factoryDeps(nil, src)
	if code := cli.Run([]string{"doctor", "--json"}, d); code == core.ExitOK || !strings.Contains(out.String(), "answered 401") {
		t.Errorf("doctor = %d, want a failure naming the 401:\n%s", code, out.String())
	}
}

// The built-in lambe adapter answers for one daemon. Reading it for the factory view dropped
// the others' runs, so lambe goes through the Queues provider, which merges them.
func TestFactoryReadsEveryLambeDaemon(t *testing.T) {
	// This program stands in for `abacus adapter lambe`: one daemon's run and nothing else.
	one := scriptAdapter(t, "abacus", `adapter) case "$3" in
	runs) echo '{"schema_version":1,"runs":[{"id":"ISS-1","state":"running","machine":"bot-a"}]}' ;;
	queue) echo '{"schema_version":1,"queue":[]}' ;;
	history) echo '{"schema_version":1,"history":[]}' ;;
	attention) echo '{"schema_version":1,"attention":[]}' ;;
	esac ;;`)
	d, out := factoryDeps(append(one, "adapter", "lambe"))
	d.Build = func(cli.Options) *core.Registry {
		return core.NewRegistry(queuesMod{Fake: &modtest.Fake{IDStr: "q", Det: core.Detection{State: core.Ready}}, r: core.QueuesReport{Runs: []core.QueueRun{
			{Issue: "ISS-1", State: core.RunRunning, Machine: "bot-a"}, {Issue: "ISS-2", State: core.RunRunning, Machine: "bot-a"}}}})
	}
	if snap := readFactory(t, d, out); snap.TotalRuns != 2 {
		t.Fatalf("runs = %d, want both daemons' runs: %+v", snap.TotalRuns, snap.Lanes)
	}
}
