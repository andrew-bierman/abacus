package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/packs"
)

const packUsage = `usage: abacus pack list [--json]
       abacus pack show NAME [--json]
       abacus pack install NAME [--yes] [--json]
       abacus pack remove NAME [--json]

Packs are declarative manifests (packs/<name>/pack.json): pinned,
checksum-verified add-ons plus config. install previews first and changes
nothing without --yes; it never overwrites user config or installed tools.
remove takes out only what the pack added.`

func packRoot() string {
	if v := os.Getenv("ABACUS_PACKS_DIR"); v != "" {
		return v
	}
	// Repo packs when run from a checkout; installed packs live under ToolsDir.
	if _, err := os.Stat("packs"); err == nil {
		return "packs"
	}
	return filepath.Join(mustToolsDir(), "packs")
}

func mustToolsDir() string {
	d, err := core.ToolsDir()
	if err != nil {
		return ""
	}
	return d
}

func runPack(rest []string, d Deps) int {
	if len(rest) == 1 && (rest[0] == "--help" || rest[0] == "-h") {
		fmt.Fprint(d.Out, packUsage)
		return core.ExitOK
	}
	if len(rest) == 0 {
		fmt.Fprintln(d.Err, packUsage)
		return core.ExitFail
	}
	switch rest[0] {
	case "list":
		names, err := packs.List(packRoot())
		if err != nil {
			fmt.Fprintf(d.Err, "pack list: %s\n", core.Sanitize(err.Error()))
			return core.ExitFail
		}
		for _, n := range names {
			fmt.Fprintln(d.Out, n)
		}
		return core.ExitOK
	case "show":
		if len(rest) != 2 {
			fmt.Fprintln(d.Err, packUsage)
			return core.ExitFail
		}
		m, err := packs.Load(packRoot(), rest[1])
		if err != nil {
			fmt.Fprintf(d.Err, "pack show %s: %s\n", rest[1], core.Sanitize(err.Error()))
			return core.ExitFail
		}
		fmt.Fprintln(d.Out, packs.Preview(m))
		return core.ExitOK
	case "install":
		if len(rest) < 2 || len(rest) > 3 {
			fmt.Fprintln(d.Err, packUsage)
			return core.ExitFail
		}
		yes := len(rest) == 3 && rest[2] == "--yes"
		m, err := packs.Load(packRoot(), rest[1])
		if err != nil {
			fmt.Fprintf(d.Err, "pack install %s: %s\n", rest[1], core.Sanitize(err.Error()))
			return core.ExitFail
		}
		fmt.Fprintln(d.Out, packs.Preview(m))
		if !yes {
			fmt.Fprintln(d.Out, "preview only: re-run with --yes to install")
			return core.ExitOK
		}
		ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
		defer cancel()
		r, err := packs.Install(ctx, m)
		if err != nil {
			fmt.Fprintf(d.Err, "pack install %s: %s\n", rest[1], core.Sanitize(err.Error()))
			return core.ExitFail
		}
		fmt.Fprintf(d.Out, "pack %s installed (%d add-ons, %d config keys)\n", r.Name, len(r.Addons), len(r.Config))
		return core.ExitOK
	case "remove":
		if len(rest) != 2 {
			fmt.Fprintln(d.Err, packUsage)
			return core.ExitFail
		}
		ok, err := packs.Remove(rest[1])
		if err != nil {
			fmt.Fprintf(d.Err, "pack remove %s: %s\n", rest[1], core.Sanitize(err.Error()))
			return core.ExitFail
		}
		if ok {
			fmt.Fprintf(d.Out, "pack %s removed\n", rest[1])
		} else {
			fmt.Fprintf(d.Out, "pack %s was not installed\n", rest[1])
		}
		return core.ExitOK
	default:
		fmt.Fprintf(d.Err, "pack: unknown verb %q (list, show, install or remove)\n", core.Sanitize(rest[0]))
		return core.ExitFail
	}
}
