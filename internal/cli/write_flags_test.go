package cli_test

import (
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// An empty --project (an unset shell variable) is refused: dropped, the write would go to the default tracker.
func TestAnEmptyProjectIsNotTheDefaultTracker(t *testing.T) {
	for _, args := range [][]string{
		{"create", "--title", "x"}, {"update", "t-1", "--title", "x"}, {"close", "t-1"}, {"label", "add", "t-1", "bug"},
		{"bulk", "--ids", "t-1", "--op", "close"},
	} {
		m := newEditMod()
		code, _, e, au := runIn(t, "", []core.Module{m}, append(append([]string{"tasks"}, args...), "--project", "", "--yes")...)
		if code != core.ExitUsage || !strings.Contains(e, "--project needs a value") || len(m.ran) != 0 || au.n != 0 {
			t.Errorf("%v: code=%d ran=%v err=%q", args, code, m.ran, e)
		}
	}
}

// close and reopen take a reason only: a flag they would ignore is refused, so its text is not lost.
func TestCloseAndReopenRefuseTheFlagsTheyDoNotUse(t *testing.T) {
	for _, verb := range []string{"close", "reopen"} {
		for _, f := range [][]string{{"--description", "fixed by X"}, {"--title", "x"}, {"--priority", "1"}} {
			m := newEditMod()
			code, _, _, _ := runIn(t, "", []core.Module{m}, append([]string{"tasks", verb, "t-1", "--yes"}, f...)...)
			if code != core.ExitUsage || len(m.ran) != 0 {
				t.Errorf("%s %v: code=%d ran=%v", verb, f, code, m.ran)
			}
		}
	}
}
