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
)

// A configured factory.v1 adapter replaces the run read: its runs and
// attention show up in `abacus factory --json` with no lambe module at all.
func TestFactoryUsesConfiguredAdapter(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in
runs) printf '%s\n' '{"schema_version":1,"runs":[{"id":"ISS-1","state":"running","machine":"nucbox"}]}' ;;
queue) printf '%s\n' '{"schema_version":1,"queue":[]}' ;;
history) printf '%s\n' '{"schema_version":1,"history":[]}' ;;
attention) printf '%s\n' '{"schema_version":1,"attention":[{"kind":"needs-input","id":"ISS-1","host":"nucbox","reason":"needs input","tone":"fail"}]}' ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "adapter.sh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out: &out, Err: &errBuf,
		Getenv: func(k string) string {
			if k == "ABACUS_FACTORY_ADAPTER" {
				return `["` + filepath.Join(dir, "adapter.sh") + `"]`
			}
			return ""
		},
		Build: func(cli.Options) *core.Registry { return core.NewRegistry() },
	}
	if code := cli.Run([]string{"factory", "--json"}, d); code != core.ExitOK {
		t.Fatalf("factory = %d: %s", code, errBuf.String())
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if len(snap.Lanes) != 1 || snap.Lanes[0].Host != "nucbox" || len(snap.Lanes[0].Items) != 1 {
		t.Fatalf("lanes = %+v", snap.Lanes)
	}
	if len(snap.Attention) != 1 || snap.Attention[0].ID != "ISS-1" {
		t.Fatalf("attention = %+v", snap.Attention)
	}
}

// A FactoryAdapter supplied by the wiring replaces the registry read and
// the in-process actor: factory reads and queues writes both go through it.
func TestFactoryAdapterReadAndWriteUseInjectedAdapter(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "adapter.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$ADAPTER_LOG"
case "$1" in
version) printf '%s\n' '{"version":"fake-1","api_version":1,"capabilities":{"actions":true}}' ;;
runs) printf '%s\n' '{"schema_version":1,"runs":[{"id":"ISS-1","state":"running","machine":"nucbox"}]}' ;;
queue) printf '%s\n' '{"schema_version":1,"queue":[]}' ;;
history) printf '%s\n' '{"schema_version":1,"history":[]}' ;;
attention) printf '%s\n' '{"schema_version":1,"attention":[]}' ;;
act)
  apply=0; key=""
  while [ $# -gt 0 ]; do case "$1" in --apply) apply=1;; --idempotency-key) shift; key="$1";; esac; shift; done
  if [ "$apply" = 1 ]; then printf '%s\n' "{\"schema\":\"abacus.action.v1\",\"action\":\"stop\",\"issue\":\"ISS-1\",\"dry_run\":false,\"applied\":true,\"state_before\":\"running\",\"state_after\":\"needs-human\",\"receipt_id\":\"receipt-$key\",\"at\":\"2026-12-31T00:00:00Z\"}"
  else printf '%s\n' '{"schema":"abacus.action.v1","action":"stop","issue":"ISS-1","dry_run":true,"applied":false,"state_before":"running","state_after":"needs-human"}'
  fi ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "adapter.sh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADAPTER_LOG", log)
	d := cli.Deps{
		Out: &bytes.Buffer{}, Err: &bytes.Buffer{},
		FactoryAdapter: func(cli.Options) []string { return []string{filepath.Join(dir, "adapter.sh")} },
		Build:          func(cli.Options) *core.Registry { return core.NewRegistry() },
	}
	if code := cli.Run([]string{"factory", "--json"}, d); code != core.ExitOK {
		t.Fatalf("factory = %d", code)
	}
	if code := cli.Run([]string{"queues", "stop", "ISS-1", "--reason", "done", "--yes"}, d); code != core.ExitOK {
		t.Fatalf("queues stop = %d", code)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"runs --json", "queue --json", "history --json", "attention --json", "act stop ISS-1 --json", "--apply --idempotency-key"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("adapter log missing %q:\n%s", want, raw)
		}
	}
}

// With no adapter and no Queues provider, a write says how to install lambe
// instead of failing obscurely.
func TestQueuesWriteNoAdapterSaysHowToInstall(t *testing.T) {
	var out, errBuf bytes.Buffer
	d := cli.Deps{
		Out: &out, Err: &errBuf,
		FactoryAdapter: func(cli.Options) []string { return nil },
		Build:          func(cli.Options) *core.Registry { return core.NewRegistry() },
	}
	if code := cli.Run([]string{"queues", "stop", "ISS-1", "--reason", "done", "--yes"}, d); code == core.ExitOK {
		t.Fatalf("queues stop = ok, want a not-connected failure")
	}
	if !strings.Contains(errBuf.String(), "queues: not connected") || !strings.Contains(errBuf.String(), "abacus addon install lambe") {
		t.Fatalf("err = %q, want the install message", errBuf.String())
	}
}
