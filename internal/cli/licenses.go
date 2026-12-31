package cli

import (
	"fmt"

	"github.com/andrew-bierman/abacus/internal/core"
)

// runLicenses prints the license texts of the add-ons abacus can install. Add-ons are
// separate programs, downloaded and verified on demand; abacus itself links only Go
// modules, whose licenses are listed in docs/built-in-tools.md.
func runLicenses(args []string, d Deps) int {
	if len(args) > 0 {
		fmt.Fprintf(d.Err, "licenses: unexpected argument %q\n", args[0])
		return core.ExitUsage
	}
	fmt.Fprintln(d.Out, "abacus ships no tools inside the binary. Add-ons are installed on demand")
	fmt.Fprintln(d.Out, "with `abacus addon install <name>` and verified against the pins compiled into abacus:")
	for _, p := range core.AddonPins {
		fmt.Fprintf(d.Out, "  %-12s %s (%s)\n", p.Name, p.Version, p.Repo)
	}
	fmt.Fprintln(d.Out, "Run `abacus addon list` for install state. Go module licenses are in docs/built-in-tools.md.")
	return core.ExitOK
}
