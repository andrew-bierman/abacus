package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func configStore(d Deps) (core.ConfigStore, error) {
	if d.Config.Path != "" {
		return d.Config, nil
	}
	p, err := core.DefaultConfigPath()
	return core.ConfigStore{Path: p}, err
}

// runConfig is `abacus config show|get KEY|set KEY VALUE|path`: the user's own settings file,
// edited by an explicit command.
func runConfig(rest []string, d Deps) int {
	fs := newFlagSet("config")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON (show)")
	global := fs.Bool("global", false, "use the global (user) settings file only: the default for set")
	project := fs.Bool("project", false, "use this project's settings file ("+core.ProjectConfigDir+"/config.json beside the tracker) only")
	var o Options
	o.bind(fs, false, true)
	if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
		fmt.Fprintln(d.Err, "usage: config show [--json] [--global|--project] | get [--global|--project] KEY | set [--global|--project] KEY VALUE | path [--project]\nkeys: "+strings.Join(core.ConfigKeys, ", ")+"\nproject keys: "+strings.Join(core.ProjectConfigKeys, ", "))
		return core.ExitUsage
	}
	verb, args := rest[0], rest[1:]
	if fs.Parse(args) != nil {
		return core.ExitUsage
	}
	args = fs.Args()
	if code, ok := o.resolve(d); !ok {
		return code
	}
	if *global && *project {
		fmt.Fprintln(d.Err, "config: --global and --project are two different files: give one")
		return core.ExitUsage
	}
	if demoRun(d) { // the real settings file is never read in demo mode
		return runConfigDemo(verb, args, *asJSON, d)
	}
	st, err := configStore(d)
	if err != nil {
		fmt.Fprintf(d.Err, "config: %v\n", err)
		return core.ExitFail
	}
	cwd, _ := os.Getwd()
	projPath := core.ProjectConfigPath(cwd)
	if *project && projPath == "" && (verb == "set" || verb == "path") {
		fmt.Fprintln(d.Err, "config: --project needs a project: run it inside a folder with a tracker (.beads), not the home directory")
		return core.ExitUsage
	}
	// view is the settings a read verb shows: the effective ones, or one level only.
	view := func() (core.ConfigShow, error) {
		switch {
		case *global:
			c, err := st.Load()
			return core.ConfigShow{Path: st.Path, Config: c, Level: core.LevelGlobal}, err
		case *project:
			eff, err := core.LoadEffective(core.ConfigStore{}, cwd)
			return core.ConfigShow{Path: projPath, Config: eff.Config, Level: core.LevelProject, Notes: eff.Notes}, err
		}
		eff, err := core.LoadEffective(st, cwd)
		return core.ConfigShow{Path: st.Path, Config: eff.Config, Sources: eff.Sources, ProjectPath: eff.ProjectPath, Notes: eff.Notes}, err
	}
	switch {
	case verb == "path" && len(args) == 0:
		if *project {
			fmt.Fprintln(d.Out, projPath)
		} else {
			fmt.Fprintln(d.Out, st.Path)
		}
	case verb == "show" && len(args) == 0:
		cs, err := view()
		if err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitFail
		}
		if *asJSON {
			jsonOut(d.Out, cs)
			return core.ExitOK
		}
		c := cs.Config
		fmt.Fprintf(d.Out, "%s\n", cs.Path)
		for _, k := range core.ConfigKeys {
			v, _ := c.Get(k)
			if v == "" {
				v = "(not set)"
			}
			from := ""
			if src := cs.Sources[k]; src != "" {
				from = "  [" + src + "]"
			}
			fmt.Fprintf(d.Out, "  %-13s %s%s\n", k, core.Sanitize(v), from)
		}
		for _, n := range cs.Notes {
			fmt.Fprintln(d.Err, "config: "+n)
		}
	case verb == "get" && len(args) == 1:
		cs, err := view()
		if err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitFail
		}
		c := cs.Config
		v, err := c.Get(args[0])
		if err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitUsage
		}
		fmt.Fprintln(d.Out, core.Sanitize(v))
	case verb == "set" && len(args) == 2:
		// A bad key or value is a usage error; checked on a scratch copy so it never depends on the file.
		var scratch core.Config
		if err := scratch.Set(args[0], args[1]); err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitUsage
		}
		target := st
		if *project {
			if err := core.ProjectSetAllowed(args[0]); err != nil {
				fmt.Fprintf(d.Err, "config: %v\n", err)
				return core.ExitUsage
			}
			target = core.ConfigStore{Path: projPath}
		}
		// The agent command is what "work on this" later runs, so changing it is recorded like any
		// other write, before it happens (a failed record stops it), and shown back as the argv.
		var au core.Audit
		if args[0] == "agent_command" {
			if au = d.Audit; au == nil {
				au = core.DefaultAudit()
			}
			au = core.WithVia(au, core.ViaCLI)
			if err := au.Record(core.AuditEntry{Time: time.Now().UTC(), Domain: "config", Verb: "set agent_command", Phase: "attempt", Argv: scratch.AgentCommand}); err != nil {
				return failf(d, core.CodeAuditFailed, "config: not set: %v\n", err)
			}
		}
		note, err := target.UpdateNote(func(c *core.Config) error { return c.Set(args[0], args[1]) })
		if au != nil {
			e := core.AuditEntry{Time: time.Now().UTC(), Domain: "config", Verb: "set agent_command", Phase: "ok", Argv: scratch.AgentCommand}
			if err != nil {
				e.Phase, e.Error = "error", core.Sanitize(err.Error())
			}
			_ = au.Record(e)
		}
		if err != nil { // the file, the lock or the disk: not the user's typing
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitFail
		}
		if *project {
			fmt.Fprintf(d.Out, "%s set for this project\n", args[0])
		} else {
			fmt.Fprintf(d.Out, "%s set\n", args[0])
		}
		if au != nil {
			fmt.Fprintf(d.Out, "work on this will run: %s\n", core.DisplayArgv(scratch.AgentCommand))
		}
		if note != "" {
			fmt.Fprintln(d.Err, "config: "+note)
		}
	default:
		fmt.Fprintln(d.Err, "usage: config show [--json] | get KEY | set KEY VALUE | path")
		return core.ExitUsage
	}
	return core.ExitOK
}

// runConfigDemo answers the read verbs from the demo settings (none set, a demo path marker). `set` never gets
// here (the demo gate refuses it); anything else is the usage error it is outside demo mode.
func runConfigDemo(verb string, args []string, asJSON bool, d Deps) int {
	c := core.DemoConfigShow()
	switch {
	case verb == "path" && len(args) == 0:
		fmt.Fprintln(d.Out, c.Path)
	case verb == "show" && len(args) == 0:
		if asJSON {
			jsonOut(d.Out, c)
			return core.ExitOK
		}
		fmt.Fprintf(d.Out, "%s\n", c.Path)
		for _, k := range core.ConfigKeys {
			v, _ := c.Get(k)
			if v == "" {
				v = "(not set)"
			}
			fmt.Fprintf(d.Out, "  %-13s %s\n", k, core.Sanitize(v))
		}
	case verb == "get" && len(args) == 1:
		v, err := c.Get(args[0])
		if err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitUsage
		}
		fmt.Fprintln(d.Out, core.Sanitize(v))
	default:
		fmt.Fprintln(d.Err, "usage: config show [--json] | get KEY | set KEY VALUE | path")
		return core.ExitUsage
	}
	return core.ExitOK
}
