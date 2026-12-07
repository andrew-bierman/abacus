package cli

import (
	"fmt"

	"github.com/andrew-bierman/abacus/internal/core"
)

// runWhere is `abacus where [--json]`: every file abacus reads or writes and where, nothing else.
func runWhere(rest []string, d Deps) int {
	fs := newFlagSet("where")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "where: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	var cfg core.Config
	if st, err := configStore(d); err == nil {
		eff, _ := core.LoadEffective(st, "")
		cfg = eff.Config
	}
	rep, err := core.Where(cfg)
	if err != nil {
		return failf(d, core.CodeRefused, "where: %s\n", err)
	}
	if *asJSON {
		jsonOut(d.Out, rep)
		return core.ExitOK
	}
	fmt.Fprintf(d.Out, "abacus home: %s (%s)\n", rep.Home.Dir, homeWhy(rep.Home.Mode))
	for _, u := range rep.Home.Unused {
		fmt.Fprintf(d.Out, "  not used any more, left as it was: %s\n", u)
	}
	fmt.Fprintln(d.Out, "\nreads and writes:")
	for _, e := range rep.Entries {
		mark := " "
		if e.Exists {
			mark = "*"
		}
		fmt.Fprintf(d.Out, " %s %-10s %s\n     %s; %s\n", mark, e.Access, e.Path, e.What, e.When)
	}
	fmt.Fprintln(d.Out, "\n(* = exists now) never touched:")
	for _, n := range rep.Never {
		fmt.Fprintf(d.Out, "  - %s\n", n)
	}
	fmt.Fprintln(d.Out, "\nmore: docs/where-abacus-writes.md")
	return core.ExitOK
}

func homeWhy(mode string) string {
	switch mode {
	case core.HomeFromEnv:
		return "set by " + core.HomeEnv
	case core.HomeFromSetting:
		return "set by the home setting"
	case core.HomeLegacyXDG:
		return "folders from an earlier version, kept as they are"
	}
	return "the default; move it with " + core.HomeEnv
}
