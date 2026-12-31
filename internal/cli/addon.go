package cli

import (
	"fmt"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

const addonUsage = `usage: abacus addon list [--json]
       abacus addon install NAME [--json]
       abacus addon remove NAME [--json]

Add-ons are opt-in tools abacus can use but does not bundle: bd, lambe, beads-lease,
board and abtop. list shows each one and where it was found. install downloads the
pinned release for NAME, checks its sha256 against the pin compiled into abacus,
and keeps it in the private tools folder; remove takes an installed one out again.
A tool on PATH, or set with ABACUS_<NAME>_BIN or a *_path config key, is used as-is
and needs no install. board has no upstream release binary: put it on PATH, or run
` + "`npm install -g @vercel/board@0.54.0`" + ` (the pinned version).`

// runAddon is `abacus addon`: list, install or remove an add-on.
func runAddon(rest []string, d Deps) int {
	if len(rest) == 0 {
		fmt.Fprintln(d.Err, addonUsage)
		return core.ExitUsage
	}
	switch rest[0] {
	case "list":
		return runAddonList(rest[1:], d)
	case "install":
		return runAddonInstall(rest[1:], d)
	case "remove":
		return runAddonRemove(rest[1:], d)
	default:
		fmt.Fprintf(d.Err, "addon: unknown verb %q (list, install or remove)\n", core.Sanitize(rest[0]))
		return core.ExitUsage
	}
}

func addonList(d Deps) []core.AddonStatus {
	if d.AddonList != nil {
		return d.AddonList()
	}
	return core.AddonList()
}

func runAddonList(rest []string, d Deps) int {
	fs := newFlagSet("addon list")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "addon list: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	list := addonList(d)
	if *asJSON {
		jsonOut(d.Out, struct {
			SchemaVersion int                `json:"schema_version"`
			Addons        []core.AddonStatus `json:"addons"`
		}{SchemaVersion: core.SchemaVersion, Addons: list})
		return core.ExitOK
	}
	for _, a := range list {
		state := "not installed"
		if a.Installed {
			state = "installed"
		}
		fmt.Fprintf(d.Out, "%-12s %-9s %s\n", a.Name, state, strings.TrimSpace(a.Version))
		if a.Source != "" {
			fmt.Fprintf(d.Out, "    source: %s\n", a.Source)
		}
		if a.Path != "" {
			fmt.Fprintf(d.Out, "    path: %s\n", a.Path)
		}
		if a.Note != "" {
			fmt.Fprintf(d.Out, "    %s\n", a.Note)
		}
	}
	return core.ExitOK
}

func runAddonInstall(rest []string, d Deps) int {
	fs := newFlagSet("addon install")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(d.Err, addonUsage)
		return core.ExitUsage
	}
	name := fs.Arg(0)
	if pin, ok := core.LookupAddonPin(name); ok && pin.Kind == "npm" {
		// No upstream release binary and no hash to verify: say the exact command, do not pretend to download.
		msg := fmt.Sprintf("%s has no upstream release binary: put it on PATH, or run `npm install -g %s@%s` (pinned %s)", name, pin.Package, pin.Version, pin.Version)
		if *asJSON {
			jsonOut(d.Out, struct {
				SchemaVersion int    `json:"schema_version"`
				Name          string `json:"name"`
				Note          string `json:"note"`
			}{SchemaVersion: core.SchemaVersion, Name: name, Note: msg})
			return core.ExitOK
		}
		fmt.Fprintln(d.Out, msg)
		return core.ExitOK
	}
	ctx, cancel := d.withTimeout(cliTimeout)
	defer cancel()
	install := d.InstallAddon
	if install == nil {
		install = core.InstallAddon
	}
	p, err := install(ctx, name)
	if err != nil {
		fmt.Fprintf(d.Err, "addon install %s: %s\n", name, core.Sanitize(err.Error()))
		return core.ExitFail
	}
	if *asJSON {
		jsonOut(d.Out, struct {
			SchemaVersion int    `json:"schema_version"`
			Name          string `json:"name"`
			Path          string `json:"path"`
		}{SchemaVersion: core.SchemaVersion, Name: name, Path: p})
		return core.ExitOK
	}
	fmt.Fprintf(d.Out, "%s installed: %s\n", name, p)
	return core.ExitOK
}

func runAddonRemove(rest []string, d Deps) int {
	fs := newFlagSet("addon remove")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(d.Err, addonUsage)
		return core.ExitUsage
	}
	name := fs.Arg(0)
	remove := d.RemoveAddon
	if remove == nil {
		remove = core.RemoveAddon
	}
	removed, err := remove(name)
	if err != nil {
		fmt.Fprintf(d.Err, "addon remove %s: %s\n", name, core.Sanitize(err.Error()))
		return core.ExitFail
	}
	if *asJSON {
		jsonOut(d.Out, struct {
			SchemaVersion int    `json:"schema_version"`
			Name          string `json:"name"`
			Removed       bool   `json:"removed"`
		}{SchemaVersion: core.SchemaVersion, Name: name, Removed: removed})
		return core.ExitOK
	}
	if removed {
		fmt.Fprintf(d.Out, "%s removed\n", name)
	} else {
		fmt.Fprintf(d.Out, "%s was not installed\n", name)
	}
	return core.ExitOK
}
