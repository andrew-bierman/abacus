package lambe

import (
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

const missing = `cannot find agent executable "opencode": exec: "opencode": executable file not found in $PATH; install the harness or configure acp.command`

func TestHumanRunnerCheckNotInstalled(t *testing.T) {
	c := humanRunnerCheck(core.Check{Name: "agent runner", Status: core.StatusFail, Detail: missing}, func(string) string { return "" })
	if !strings.Contains(c.Detail, `"opencode" was not found`) || strings.Contains(c.Detail, "exec:") || !strings.Contains(c.Fix, "acp.agent") {
		t.Fatalf("%+v", c)
	}
}

func TestHumanRunnerCheckInstalledButNotOnPATH(t *testing.T) {
	c := humanRunnerCheck(core.Check{Status: core.StatusFail, Detail: missing}, func(string) string { return "/home/u/.local/bin/opencode" })
	if !strings.Contains(c.Detail, "installed, but it is not on the PATH") || strings.Contains(c.Detail, "/home/u") {
		t.Fatalf("%+v", c)
	}
}

func TestHumanChecksLeaveOthersAlone(t *testing.T) {
	in := core.Check{Name: "gates", Status: core.StatusFail, Detail: "something else", Fix: "x"}
	if got := humanRunnerCheck(in, func(string) string { return "/x" }); got != in {
		t.Fatalf("%+v", got)
	}
	w := humanServiceCheck(core.Check{Status: core.StatusWarn, Detail: "loaded and running in launchd, but its unit points at a different config than /Users/u/cfg.yaml", Fix: "f"})
	if strings.Contains(w.Detail, "/Users") || !strings.Contains(w.Detail, "loaded and running") || w.Fix != "f" {
		t.Fatalf("%+v", w)
	}
}

func TestHumanServiceCheckNewWording(t *testing.T) {
	w := humanServiceCheck(core.Check{Status: core.StatusWarn, Detail: "loaded, but the unit runs /h/lambe.yaml and this check used /Users/u/cfg.yaml", Fix: "f"})
	if strings.Contains(w.Detail, "/h/") || strings.Contains(w.Detail, "/Users") || !strings.Contains(w.Detail, "different Queues config") {
		t.Fatalf("%+v", w)
	}
}
