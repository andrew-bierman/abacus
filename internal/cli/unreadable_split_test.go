package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// `workspaces --unreadable` keeps the projects that are only not set up under their own heading, apart from the ones
// that really failed.
func TestRenderUnreadableSeparatesNotSetUp(t *testing.T) {
	var b bytes.Buffer
	renderUnreadable(&b, core.WorkspacesReport{Workspaces: []core.ProjectInfo{
		{Name: "eps", Dir: "/x/eps", State: "error", Error: "bd export exited 1"},
		{Name: "clone", Dir: "/x/clone", State: "error", Problem: core.ProblemNoDatabase, Error: "its database was never created", Suggest: "abacus tool bd bootstrap"},
	}})
	out := b.String()
	i, j := strings.Index(out, "could not be read  1"), strings.Index(out, "not set up on this machine")
	if i < 0 || j < i || strings.Index(out, "eps") > j || strings.Index(out, "clone") < j {
		t.Errorf("headings wrong:\n%s", out)
	}
}
