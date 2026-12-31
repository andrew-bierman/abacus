package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// A configured factory.v1 adapter replaces the run read: its lanes and
// attention show up in `abacus factory --json` with no lambe module at all.
func TestFactoryUsesConfiguredAdapter(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in
lanes) printf '%s\n' '{"schema_version":1,"lanes":[{"host":"nucbox","active_count":1,"blocked_count":0,"stalled_count":0,"items":[{"key":"run:nucbox:ISS-1","kind":"run","id":"ISS-1","host":"nucbox","state":"running","tone":"ok"}]}]}' ;;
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
