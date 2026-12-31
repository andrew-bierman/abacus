package lambe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildLanesGroupsByMachine(t *testing.T) {
	snap := lambeSnapshot{Runs: []lambeRunDoc{
		{Issue: "ISS-1", State: "running", Phase: "implement", Workflow: "default", Machine: "nucbox", Actor: "pi", LastEventAge: "2m"},
		{Issue: "ISS-2", State: "failed", Machine: "nucbox"},
		{Issue: "ISS-3", State: "running", Stalled: true},
	}}
	lanes := buildLanes(snap)
	if len(lanes) != 2 {
		t.Fatalf("lanes = %+v", lanes)
	}
	var nucbox *lane
	for i := range lanes {
		if lanes[i].Host == "nucbox" {
			nucbox = &lanes[i]
		}
	}
	if nucbox == nil || nucbox.ActiveCount != 1 || nucbox.BlockedCount != 1 {
		t.Fatalf("nucbox counts = %+v", nucbox)
	}
	if nucbox.Items[0].Key != "run:nucbox:ISS-1" || nucbox.Items[0].Step != "implement" {
		t.Fatalf("first item = %+v", nucbox.Items[0])
	}
}

func TestBuildAttentionDerivesFromRunsAndQueue(t *testing.T) {
	snap := lambeSnapshot{
		NeedsHuman: []lambeNeedsHuman{{Issue: "ISS-2", Reason: "needs input", Detail: "pick a branch"}},
		Runs:       []lambeRunDoc{{Issue: "ISS-1", State: "running", Stalled: true, Machine: "nucbox"}},
	}
	q := lambeQueue{Rows: []lambeQueueRow{{ID: "ISS-3", Title: "blocked task", Blocked: true, Blockers: []lambeBlocker{{ID: "ISS-1"}}}}}
	got := buildAttention(snap, q)
	if len(got) != 3 {
		t.Fatalf("attention = %+v", got)
	}
	if got[0].Kind != "needs-input" || got[1].Kind != "stalled" || got[2].Kind != "blocked" {
		t.Fatalf("order = %+v", got)
	}
	if got[2].Detail != "blocked by ISS-1" {
		t.Fatalf("blocked detail = %q", got[2].Detail)
	}
}

func TestRunLanesFallsBackToCLI(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\nstatus) printf '%s\\n' '{\"schema_version\":1,\"runs\":[{\"issue\":\"ISS-1\",\"state\":\"running\",\"machine\":\"nucbox\"}],\"needs_human\":[]}' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "lambe"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAMBE_BIN", filepath.Join(dir, "lambe"))
	t.Setenv("LAMBE_STATE_DIR", filepath.Join(dir, "state"))
	out := captureStdout(t, func() { Run([]string{"lanes", "--json"}) })
	if !strings.Contains(out, `"host":"nucbox"`) || !strings.Contains(out, `"schema_version":1`) {
		t.Fatalf("lanes = %s", out)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	buf := make([]byte, 1<<16)
	n, _ := r.Read(buf)
	return string(buf[:n])
}
