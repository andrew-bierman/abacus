package lambe

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The adapter answers all four factory.v1 reads; Queues must come from it
// (not the in-process state API), with the queue machine and the history
// outcome fallback the in-process read used to supply.
func TestQueuesUsesAdapterForTheOneLiveDaemon(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in
runs) printf '%s\n' '{"schema_version":1,"runs":[{"id":"ISS-1","state":"running","phase":"implement","workflow":"default","machine":"nucbox","stalled":false}]}' ;;
queue) printf '%s\n' '{"schema_version":1,"queue":[{"id":"ISS-2","title":"blocked task","blocked":true,"machine":"nucbox","blockers":[{"id":"ISS-1"}]}]}' ;;
history) printf '%s\n' '{"schema_version":1,"history":[{"id":"ISS-9","title":"done","phase":"settled","attempt":1,"updated_at":"2026-12-31T00:00:00Z"}]}' ;;
attention) printf '%s\n' '{"schema_version":1,"attention":[{"kind":"needs-input","id":"ISS-1","host":"nucbox","reason":"needs input","detail":"pick a branch","tone":"fail"}]}' ;;
esac
`
	adapter := filepath.Join(dir, "adapter.sh")
	if err := os.WriteFile(adapter, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	f := &fakeRunner{resp: map[string]result{
		"version --json":                         {out: versionOK},
		"global --json --all-hosts --timeout 8s": {out: `[]`},
	}}
	stateDir := t.TempDir()
	writeDescriptor(t, stateDir, "stateapi-live.json", baseDesc("lambe-live", ""))
	m := newModule(f, Options{
		StateDir: stateDir, AdapterArgv: []string{adapter},
		PidAlive: func(int) bool { return true },
		Identity: func(int) (string, error) { return "id-ok", nil },
	})
	if d := m.Detect(context.Background()); d.State != core.Ready {
		t.Fatal(d)
	}
	r, err := m.Queues(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Runs) != 1 || r.Runs[0].Issue != "ISS-1" || r.Runs[0].Machine != "nucbox" || r.Runs[0].Phase != "implement" || r.Runs[0].Origin.Instance != "lambe-live" {
		t.Fatalf("runs = %+v", r.Runs)
	}
	if len(r.Queue) != 1 || r.Queue[0].ID != "ISS-2" || !r.Queue[0].Blocked || r.Queue[0].Machine != "nucbox" || r.Queue[0].Origin.Instance != "lambe-live" {
		t.Fatalf("queue = %+v", r.Queue)
	}
	if len(r.History) != 1 || r.History[0].Outcome != "settled" {
		t.Fatalf("history = %+v", r.History)
	}
	if len(r.Attention) != 1 || r.Attention[0].Issue != "ISS-1" || r.Attention[0].Machine != "nucbox" || r.Attention[0].Origin.Instance != "lambe-live" {
		t.Fatalf("attention = %+v", r.Attention)
	}
	if r.Source != core.SourceLive {
		t.Fatalf("source = %q, want live", r.Source)
	}
}

// An all-empty adapter answer is not a daemon: Queues falls back to the
// in-process tracker subset, labelled as such.
func TestQueuesFallsBackWhenAdapterIsEmpty(t *testing.T) {
	dir := t.TempDir()
	adapter := filepath.Join(dir, "adapter.sh")
	if err := os.WriteFile(adapter, []byte("#!/bin/sh\ncase \"$1\" in\nruns) printf '%s\\n' '{\"schema_version\":1,\"runs\":[]}' ;;\nqueue) printf '%s\\n' '{\"schema_version\":1,\"queue\":[]}' ;;\nhistory) printf '%s\\n' '{\"schema_version\":1,\"history\":[]}' ;;\nattention) printf '%s\\n' '{\"schema_version\":1,\"attention\":[]}' ;;\nesac\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := &fakeRunner{resp: map[string]result{
		"version --json":                         {out: versionOK},
		"global --json --all-hosts --timeout 8s": {out: `[]`},
		"status -json":                           {out: string(trackerFixture(t))},
	}}
	m := newModule(f, Options{StateDir: t.TempDir(), AdapterArgv: []string{adapter}})
	if d := m.Detect(context.Background()); d.State != core.Ready {
		t.Fatal(d)
	}
	r, err := m.Queues(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != core.SourceTracker || len(r.Runs) == 0 {
		t.Fatalf("want tracker subset with runs, got %+v", r)
	}
}
