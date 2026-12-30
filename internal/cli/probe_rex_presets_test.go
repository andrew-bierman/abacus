package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

// A Rex tool preset whose binary is not installed fails like every other command probe: the
// error names the missing binary.
func TestRunProbeCommand_RexToolPresetsMissingBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for preset, bin := range map[string]string{
		"rex-fleet":        "fleet",
		"rex-ledger":       "rex",
		"rex-status":       "rex",
		"rex-worktree-ops": "rex",
	} {
		resolved, err := probes.ResolveProbePreset(core.ProbeConfig{Preset: preset})
		if err != nil {
			t.Fatalf("ResolveProbePreset(%s): %v", preset, err)
		}
		_, err = runProbeCommand(context.Background(), resolved.Cmd)
		if err == nil {
			t.Fatalf("%s: expected an error with %s missing", preset, bin)
		}
		want := `command failed: exec: "` + bin + `": executable file not found`
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: error %q does not contain %q", preset, err, want)
		}
	}
}
