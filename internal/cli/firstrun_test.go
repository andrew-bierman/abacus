package cli_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// startingMod answers "preparing" for its first n detections, then ready.
type startingMod struct {
	*modtest.Fake
	n     int32
	calls atomic.Int32
}

func (s *startingMod) Detect(context.Context) core.Detection {
	if s.calls.Add(1) <= s.n {
		return core.Detection{State: core.Preparing, Detail: "Starting for the first time; this can take a moment."}
	}
	return core.Detection{State: core.Ready, Version: "1"}
}

func TestDoctorWaitsForAToolStillStartingAndNeverCallsItBroken(t *testing.T) {
	m := &startingMod{Fake: &modtest.Fake{IDStr: "lambe"}, n: 2}
	code, out, _ := run(t, []core.Module{m}, "doctor")
	if code != 0 || m.calls.Load() != 3 || strings.Contains(out, "broken") || strings.Contains(out, "preparing") {
		t.Fatalf("code=%d calls=%d out=%s", code, m.calls.Load(), out)
	}
}

// --json and pipes are for programs: they get the honest state at once and exit 0, never a wait.
func TestJSONDoctorReportsPreparingAtOnceWithoutWaiting(t *testing.T) {
	m := &startingMod{Fake: &modtest.Fake{IDStr: "lambe"}, n: 100}
	code, out, _ := run(t, []core.Module{m}, "doctor", "--json")
	if code != 0 || m.calls.Load() != 1 || !strings.Contains(out, `"preparing"`) || strings.Contains(out, `"broken"`) {
		t.Fatalf("code=%d calls=%d out=%s", code, m.calls.Load(), out)
	}
}

func TestVersionSaysPreparingWhenTheToolNeverSettles(t *testing.T) {
	old := core.PreparingWait
	core.PreparingWait = 0 // do not wait: what is shown for a tool that is still starting
	t.Cleanup(func() { core.PreparingWait = old })
	m := &startingMod{Fake: &modtest.Fake{IDStr: "lambe"}, n: 100}
	code, out, _ := run(t, []core.Module{m}, "version")
	if code != 0 || !strings.Contains(out, "preparing") || strings.Contains(out, "broken") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}
