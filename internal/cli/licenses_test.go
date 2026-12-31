package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func TestLicensesListsAddonPins(t *testing.T) {
	var o, e bytes.Buffer
	code := cli.Run([]string{"licenses"}, cli.Deps{Out: &o, Err: &e, Version: "t"})
	if code != core.ExitOK || !strings.Contains(o.String(), "bd") || !strings.Contains(o.String(), "abacus addon install") {
		t.Fatalf("%d %q %q", code, o.String(), e.String())
	}
}

func TestLicensesTakesNoArguments(t *testing.T) {
	var o, e bytes.Buffer
	if code := cli.Run([]string{"licenses", "x"}, cli.Deps{Out: &o, Err: &e}); code != core.ExitUsage || !strings.Contains(e.String(), "unexpected argument") {
		t.Fatalf("%d %q", code, e.String())
	}
}
