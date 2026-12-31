package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
)

func TestMCPHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	code := cli.Run([]string{"mcp", "--help"}, cli.Deps{Out: &out, Err: &errOut})
	if code != 0 {
		t.Fatalf("mcp --help exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "tools/list") || !strings.Contains(out.String(), "docs/mcp.md") {
		t.Fatalf("mcp --help does not describe the MCP server:\n%s", out.String())
	}
}
