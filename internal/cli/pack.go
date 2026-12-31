package cli

import (
	"context"
	"encoding/json"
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

// parsePackArgs splits NAME and flags after a pack verb. Only the flags
// named in allowed are accepted; anything else is a usage error, not a
// silent preview.
func parsePackArgs(rest []string, allowed ...string) (name string, flags map[string]bool, ok bool) {
	flags = map[string]bool{}
	for _, a := range rest {
		if len(a) > 0 && a[0] == '-' {
			found := false
			for _, f := range allowed {
				if a == "--"+f {
					flags[f] = true
					found = true
				}
			}
			if !found {
				return "", flags, false
			}
			continue
		}
		if name != "" {
			return "", flags, false
		}
		name = a
	}
	return name, flags, true
}

func packJSON(d Deps, v any) {
	enc := json.NewEncoder(d.Out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func runPack(rest []string, d Deps) int {
	if len(rest) == 1 && (rest[0] == "--help" || rest[0] == "-h") {
		fmt.Fprint(d.Out, packUsage)
		return core.ExitOK
	}
	if len(rest) == 0 {
		fmt.Fprintln(d.Err, packUsage)
		return core.ExitUsage
	}
	switch rest[0] {
	case "list":
		name, flags, ok := parsePackArgs(rest[1:], "json")
		if !ok || name != "" {
			fmt.Fprintln(d.Err, packUsage)
			return core.ExitUsage
		}
		names, err := packs.List(packRoot())
		if err != nil {
			fmt.Fprintf(d.Err, "pack list: %s\n", core.Sanitize(err.Error()))
			return core.ExitFail
		}
		if flags["json"] {
			if names == nil {
				names = []string{}
			}
			packJSON(d, names)
			return core.ExitOK
		}
		for _, n := range names {
			fmt.Fprintln(d.Out, core.Sanitize(n))
		}
		return core.ExitOK
	case "show":
		name, flags, ok := parsePackArgs(rest[1:], "json")
		if !ok || name == "" {
			fmt.Fprintln(d.Err, packUsage)
			return core.ExitUsage
		}
		m, err := packs.Load(packRoot(), name)
		if err != nil {
			fmt.Fprintf(d.Err, "pack show %s: %s\n", core.Sanitize(name), core.Sanitize(err.Error()))
			return core.ExitFail
		}
		if flags["json"] {
			packJSON(d, m)
			return core.ExitOK
		}
		fmt.Fprintln(d.Out, packs.Preview(m))
		return core.ExitOK
	case "install":
		name, flags, ok := parsePackArgs(rest[1:], "yes", "json")
		if !ok || name == "" {
			fmt.Fprintln(d.Err, packUsage)
			return core.ExitUsage
		}
		m, err := packs.Load(packRoot(), name)
		if err != nil {
			fmt.Fprintf(d.Err, "pack install %s: %s\n", core.Sanitize(name), core.Sanitize(err.Error()))
			return core.ExitFail
		}
		if !flags["yes"] {
			if flags["json"] {
				packJSON(d, map[string]any{"name": core.Sanitize(name), "preview": packs.Preview(m), "installed": false})
			} else {
				fmt.Fprintln(d.Out, packs.Preview(m))
				fmt.Fprintln(d.Out, "preview only: re-run with --yes to install")
			}
			return core.ExitOK
		}
		ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
		defer cancel()
		r, err := packs.Install(ctx, m)
		if err != nil {
			fmt.Fprintf(d.Err, "pack install %s: %s\n", core.Sanitize(name), core.Sanitize(err.Error()))
			return core.ExitFail
		}
		if flags["json"] {
			packJSON(d, r)
			return core.ExitOK
		}
		fmt.Fprintf(d.Out, "pack %s installed (%d add-ons, %d config keys)\n", core.Sanitize(r.Name), len(r.Addons), len(r.Config))
		return core.ExitOK
	case "remove":
		name, flags, ok := parsePackArgs(rest[1:], "json")
		if !ok || name == "" {
			fmt.Fprintln(d.Err, packUsage)
			return core.ExitUsage
		}
		removed, err := packs.Remove(name)
		if err != nil {
			fmt.Fprintf(d.Err, "pack remove %s: %s\n", core.Sanitize(name), core.Sanitize(err.Error()))
			return core.ExitFail
		}
		if flags["json"] {
			packJSON(d, map[string]any{"name": core.Sanitize(name), "removed": removed})
			return core.ExitOK
		}
		if removed {
			fmt.Fprintf(d.Out, "pack %s removed\n", core.Sanitize(name))
		} else {
			fmt.Fprintf(d.Out, "pack %s was not installed\n", core.Sanitize(name))
		}
		return core.ExitOK
	default:
		fmt.Fprintf(d.Err, "pack: unknown verb %q (list, show, install or remove)\n", core.Sanitize(rest[0]))
		return core.ExitUsage
	}
}
