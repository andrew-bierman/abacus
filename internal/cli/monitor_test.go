package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/demo"
)

func monitorDeps(o, e *bytes.Buffer) Deps {
	return Deps{Out: o, Err: e, Version: "t", Now: func() time.Time { return time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC) },
		Build: func(Options) *core.Registry { return core.NewRegistry(demo.NewAgents()) },
		MonitorSnapshot: func(r core.AgentsReport, w, h int, _ time.Time) string {
			return strings.Repeat("x", 3) + " " + r.Summarize() + " " + string(rune('0'+w/100)) + "\n"
		}}
}

func TestMonitorOnceReadsTheAgentsReport(t *testing.T) {
	var o, e bytes.Buffer
	t.Setenv("COLUMNS", "120")
	if code := Run([]string{"monitor", "--once", "--demo"}, monitorDeps(&o, &e)); code != 0 || !strings.Contains(o.String(), "6 agents") || !strings.HasSuffix(o.String(), "1\n") {
		t.Fatalf("%d %q %q", code, o.String(), e.String())
	}
}

// The real frame has no newline after its last row: --once adds exactly one, so the prompt starts a line.
func TestMonitorOnceEndsWithOneNewline(t *testing.T) {
	for _, frame := range []string{"row", "row\n"} {
		var o, e bytes.Buffer
		d := monitorDeps(&o, &e)
		d.MonitorSnapshot = func(core.AgentsReport, int, int, time.Time) string { return frame }
		if code := Run([]string{"monitor", "--once", "--demo"}, d); code != 0 || o.String() != "row\n" {
			t.Errorf("%q -> %d %q", frame, code, o.String())
		}
	}
}

func TestMonitorRunsTheProgramAndPassesItsFlags(t *testing.T) {
	var o, e bytes.Buffer
	d := monitorDeps(&o, &e)
	var gotI time.Duration
	var gotT string
	d.RunMonitor = func(en []core.Entry, i time.Duration, th string) error { gotI, gotT = i, th; return nil }
	if code := Run([]string{"monitor", "--demo", "--interval", "5s", "--theme", "basic"}, d); code != 0 || gotI != 5*time.Second || gotT != "basic" {
		t.Fatalf("%d %v %q %s", code, gotI, gotT, e.String())
	}
	d.RunMonitor = func([]core.Entry, time.Duration, string) error { return errors.New("no terminal") }
	if code := Run([]string{"monitor", "--demo"}, d); code != core.ExitFail || !strings.Contains(e.String(), "no terminal") {
		t.Fatalf("%d %s", code, e.String())
	}
}

func TestMonitorValidatesTheThemeUpFront(t *testing.T) {
	for _, args := range [][]string{{"monitor", "--theme", "neon"}, {"monitor", "--once", "--theme", "neon"}} {
		var o, e bytes.Buffer
		if code := Run(args, monitorDeps(&o, &e)); code != core.ExitUsage || !strings.Contains(e.String(), "unknown theme") {
			t.Errorf("%v -> %d %s", args, code, e.String())
		}
	}
}

func TestMonitorRefusesBadFlags(t *testing.T) {
	for _, args := range [][]string{{"monitor", "--interval", "1ms"}, {"monitor", "extra"}, {"monitor", "--bogus"}} {
		var o, e bytes.Buffer
		if code := Run(args, monitorDeps(&o, &e)); code != core.ExitUsage {
			t.Errorf("%v -> %d", args, code)
		}
	}
}

// monitor is a read: demo mode must not refuse it (effects table), and help names it.
func TestMonitorIsAReadAndDocumented(t *testing.T) {
	if _, mutates := mutation([]string{"monitor"}); mutates {
		t.Fatal("monitor classified as mutating")
	}
	var o, e bytes.Buffer
	if code := Run([]string{"monitor", "--help"}, monitorDeps(&o, &e)); code != 0 || !strings.Contains(o.String(), "--once") {
		t.Fatalf("%d %q", code, o.String())
	}
}
