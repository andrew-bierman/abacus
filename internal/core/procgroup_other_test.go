//go:build !unix

package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const guardedLaunchMarkerEnv = "ABACUS_TEST_GUARDED_LAUNCH_MARKER"

func init() {
	// Reuse the test executable as the marker program. The login PATH probe
	// supplies shell flags, so the child writes its marker before parsing flags.
	if marker := os.Getenv(guardedLaunchMarkerEnv); marker != "" {
		if err := os.WriteFile(marker, []byte("started"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

func guardedLaunchProgram(t *testing.T) string {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv(guardedLaunchMarkerEnv, marker)
	if out, err := exec.CommandContext(t.Context(), program).CombinedOutput(); err != nil {
		t.Fatalf("direct marker launch: %v, output %q", err, out)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "started" {
		t.Fatalf("direct launch marker = %q, %v", data, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("guarded launch must leave no marker, stat error = %v", err)
		}
	})
	return program
}

func assertProcessGroupRefusal(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "process-group containment and cancellation") {
		t.Errorf("launch error = %v, want a process-group capability refusal", err)
	}
}

func TestPlatformSafeguardRunSplit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		maxOut int
	}{
		{name: "output"},
		{name: "capped_run", maxOut: 1024},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program := guardedLaunchProgram(t)
			out, stderr, exit, err := (ExecRunner{MaxOut: tc.maxOut}).RunSplit(t.Context(), program)
			assertProcessGroupRefusal(t, err)
			if exit != -1 || out != nil || stderr != nil {
				t.Errorf("RunSplit = %q, %q, %d, want nil output and exit -1", out, stderr, exit)
			}
		})
	}
}

func TestPlatformSafeguardExecStream(t *testing.T) {
	program := guardedLaunchProgram(t)
	exit, err := ExecStream(nil)(t.Context(), program, nil, func(line []byte) {
		t.Errorf("refused stream delivered %q", line)
	})
	assertProcessGroupRefusal(t, err)
	if exit != -1 {
		t.Errorf("ExecStream exit = %d, want -1", exit)
	}
}

func TestPlatformSafeguardLoginShellPATH(t *testing.T) {
	program := guardedLaunchProgram(t)
	if path, ok := loginShellPATH(t.Context(), program); path != "" || ok {
		t.Errorf("loginShellPATH = %q, %t, want unavailable", path, ok)
	}
}

type reloadMarkerBridge struct {
	Module
	bin string
}

func (reloadMarkerBridge) ID() string { return "lambe" }

func (b reloadMarkerBridge) Bridge(context.Context, BridgeScope) (BridgeSpec, error) {
	return BridgeSpec{Bin: b.bin}, nil
}

func TestPlatformSafeguardReloadQueuesService(t *testing.T) {
	program := guardedLaunchProgram(t)
	entry := Entry{
		Module:    reloadMarkerBridge{bin: program},
		Detection: Detection{State: Ready},
	}
	out, err := ReloadQueuesService(t.Context(), []Entry{entry})
	assertProcessGroupRefusal(t, err)
	if out != "" {
		t.Errorf("ReloadQueuesService output = %q, want empty", out)
	}
}
