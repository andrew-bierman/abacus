package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/itchyny/gojq"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

func configStore(d Deps) (core.ConfigStore, error) {
	if d.Config.Path != "" {
		return d.Config, nil
	}
	p, err := core.DefaultConfigPath()
	return core.ConfigStore{Path: p}, err
}

const configUsage = "usage: config [--json]  (where the files are, what is set, what to run next)\n" +
	"       config list [--json] | show [--json] | get KEY | set KEY VALUE | unset KEY | edit | path | schema | example | validate [PATH]\n" +
	"       config add KEY VALUE | remove KEY VALUE   change one entry of a list setting (roots, exclude, include; global file)\n" +
	"       list, show, get take --global or --project to read one file; set, unset, edit and path take them to pick the file\n"

// runConfig is `abacus config [list|show|get|set|unset|edit|path|schema|example]`: the user's own settings
// files, edited by an explicit command.
func runConfig(rest []string, d Deps) int {
	fs := newFlagSet("config")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON (show)")
	global := fs.Bool("global", false, "use the global (user) settings file only: the default for set")
	project := fs.Bool("project", false, "use this project's settings file ("+core.ProjectConfigDir+"/config.json beside the tracker) only")
	var o Options
	o.bind(fs, false, true)
	verb, args := "", rest // no verb: the overview
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		verb, args = rest[0], rest[1:]
	}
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
	switch { // these read no file
	case verb == "schema" && len(args) == 0:
		b, _ := json.MarshalIndent(core.ConfigSchemaDoc(), "", "  ")
		fmt.Fprintf(d.Out, "%s\n", b)
		return core.ExitOK
	case verb == "example" && len(args) == 0:
		fmt.Fprint(d.Out, core.ConfigExample())
		return core.ExitOK
	case verb == "validate" && len(args) <= 1:
		return runConfigValidate(args, *asJSON, d)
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
	if *project && projPath == "" && (verb == "set" || verb == "unset" || verb == "edit" || verb == "path" || verb == "add" || verb == "remove") {
		fmt.Fprintln(d.Err, "config: --project needs a project: run it inside a folder with a tracker (.beads), not the home directory")
		return core.ExitUsage
	}
	// view is the settings a read verb shows: the effective ones, or one level only.
	view := func() (core.ConfigShow, error) {
		switch {
		case *global:
			c, err := st.Load()
			return core.ConfigShow{Path: st.Path, Config: c, Level: core.LevelGlobal, Notes: globalIssues(st.Path)}, err
		case *project:
			eff, err := core.LoadEffective(core.ConfigStore{}, cwd)
			return core.ConfigShow{Path: projPath, Config: eff.Config, Level: core.LevelProject, Notes: eff.Notes}, err
		}
		eff, err := core.LoadEffective(st, cwd)
		return core.ConfigShow{Path: st.Path, Config: eff.Config, Sources: eff.Sources, ProjectPath: eff.ProjectPath, Notes: append(globalIssues(st.Path), eff.Notes...)}, err
	}
	switch {
	case (verb == "" || verb == "list") && len(args) == 0:
		cs, err := view()
		if err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitFail
		}
		list := configList(cs, d.getenv, !*global && !*project)
		if *asJSON {
			jsonOut(d.Out, list)
		} else if verb == "" {
			configOverview(d, st.Path, projPath, list)
		} else {
			configListText(d, list)
		}
		for _, n := range cs.Notes {
			fmt.Fprintln(d.Err, "config: "+n)
		}
	case verb == "unset" && len(args) == 1:
		return configUnset(d, st, projPath, *project, args[0])
	case (verb == "add" || verb == "remove") && len(args) == 2:
		return configListEdit(d, st, *project, verb, args[0], args[1])
	case verb == "edit" && len(args) == 0:
		return configEdit(d, st.Path, projPath, *project)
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
			fmt.Fprintf(d.Out, "  %-22s %s%s\n", k, core.Sanitize(v), from)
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
		if args[0] == "tracker_dir" { // a folder inside a tracker is saved as the tracker's own folder
			if root := core.SavedTrackerDir(args[1]); root != args[1] {
				fmt.Fprintf(d.Err, "config: %s is inside the tracker at %s; saving that folder\n", core.Sanitize(args[1]), core.Sanitize(root))
				args[1] = root
			}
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
		var audited bool
		_, code, err := writeConfig(d, "set", args[0], scratch.AgentCommand, func() (string, error) {
			return target.UpdateNote(func(c *core.Config) error { return c.Set(args[0], args[1]) })
		})
		if err != nil || code != 0 {
			return code
		}
		audited = args[0] == "agent_command"
		if *project {
			fmt.Fprintf(d.Out, "%s set for this project\n", args[0])
		} else {
			fmt.Fprintf(d.Out, "%s set\n", args[0])
		}
		if audited {
			fmt.Fprintf(d.Out, "work on this will run: %s\n", core.DisplayArgv(scratch.AgentCommand))
		}
	default:
		fmt.Fprint(d.Err, configUsage)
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
	case (verb == "" || verb == "list") && len(args) == 0:
		l := configList(c, func(string) string { return "" }, false)
		if asJSON {
			jsonOut(d.Out, l)
		} else {
			configListText(d, l)
		}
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
			fmt.Fprintf(d.Out, "  %-22s %s\n", k, core.Sanitize(v))
		}
	case verb == "get" && len(args) == 1:
		v, err := c.Get(args[0])
		if err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitUsage
		}
		fmt.Fprintln(d.Out, core.Sanitize(v))
	default:
		fmt.Fprint(d.Err, configUsage)
		return core.ExitUsage
	}
	return core.ExitOK
}

// globalIssues is what is wrong in the global file (unknown keys, wrong types, refused values), as notes.
func globalIssues(path string) []string {
	raw, err := core.ReadConfigRaw(path)
	if err != nil { // an unreadable file is the caller's error, not a note
		return nil
	}
	var out []string
	for _, n := range core.ConfigIssues(raw, core.LevelGlobal) {
		out = append(out, "global settings: "+n)
	}
	return out
}

// writeConfig runs one change of a setting. The agent command is what "work on this" later runs, so changing
// it is recorded like any other write, before it happens (a failed record stops it).
func writeConfig(d Deps, verb, key string, argv []string, write func() (string, error)) (note string, code int, err error) {
	var au core.Audit
	if key == "agent_command" {
		if au = d.Audit; au == nil {
			au = core.DefaultAudit()
		}
		au = core.WithVia(au, core.ViaCLI)
		e := core.AuditEntry{Time: time.Now().UTC(), Domain: "config", Verb: verb + " agent_command", Phase: "attempt", Argv: argv}
		if err := au.Record(e); err != nil {
			return "", failf(d, core.CodeAuditFailed, "config: not changed: %v\n", err), err
		}
	}
	note, err = write()
	if au != nil {
		e := core.AuditEntry{Time: time.Now().UTC(), Domain: "config", Verb: verb + " agent_command", Phase: "ok", Argv: argv}
		if err != nil {
			e.Phase, e.Error = "error", core.Sanitize(err.Error())
		}
		_ = au.Record(e)
	}
	if err != nil { // the file, the lock or the disk: not the user's typing
		fmt.Fprintf(d.Err, "config: %v\n", err)
		return note, core.ExitFail, err
	}
	if note != "" {
		fmt.Fprintln(d.Err, "config: "+note)
	}
	return note, 0, nil
}

// configList is every setting with its effective value and where it came from. withEnv lets an environment
// variable stand in for a setting (the effective view only: a single file shows only what is in it).
func configList(cs core.ConfigShow, getenv func(string) string, withEnv bool) core.ConfigList {
	out := core.ConfigList{Path: cs.Path, ProjectPath: cs.ProjectPath, Settings: []core.ConfigListEntry{}, Notes: cs.Notes}
	for _, k := range core.ConfigSchema() {
		e := core.ConfigListEntry{Key: k.Key, Value: core.ConfigValue(cs.Config, k.Key), Source: "default", Default: k.DefaultValue(),
			Type: "string", Levels: k.Levels(), Env: k.Env, Description: k.Description}
		switch {
		case k.Array:
			e.Type = "array"
		case k.Bool:
			e.Type = "boolean"
		}
		if k.Key == "home" && cs.Path != core.DemoConfigPath { // the effective home: the data folder of the resolved app home
			if dir, err := core.DefaultDataDir(); err == nil {
				e.Default = dir
				if cs.Config.Home == "" {
					e.Value = dir
				}
			}
		}
		if src, ok := cs.Sources[k.Key]; ok {
			e.Source = src
		} else if v, _ := cs.Config.Get(k.Key); v != "" && (k.Bool || v != k.Default) && cs.Level != "" {
			e.Source = cs.Level
		}
		if v := ""; withEnv && k.Env != "" {
			if v = getenv(k.Env); v != "" {
				e.Source = "env"
				e.Value = v
				if k.Array {
					e.Value = filepath.SplitList(v)
				}
				if k.Bool {
					e.Value = v == "true"
				}
			}
		}
		out.Settings = append(out.Settings, e)
	}
	return out
}

func settingText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []string:
		return strings.Join(x, ", ")
	}
	return fmt.Sprint(v)
}

func configListText(d Deps, l core.ConfigList) {
	fmt.Fprintln(d.Out, l.Path)
	for _, e := range l.Settings {
		v := core.Sanitize(settingText(e.Value))
		if v == "" {
			v = "(not set)"
		}
		fmt.Fprintf(d.Out, "  %-22s %-28s [%s]\n", e.Key, v, e.Source)
	}
}

func fileState(p string) string {
	if _, err := os.Stat(p); err != nil {
		return "not created yet"
	}
	return "exists"
}

// configOverview is plain `abacus config`: where the files are, what is set, what to run next.
func configOverview(d Deps, global, project string, l core.ConfigList) {
	fmt.Fprintln(d.Out, "abacus settings")
	fmt.Fprintf(d.Out, "\n  global file   %s (%s)\n", global, fileState(global))
	if project == "" {
		fmt.Fprintln(d.Out, "  project file  (not in a project: run it in a folder with a tracker)")
	} else {
		fmt.Fprintf(d.Out, "  project file  %s (%s)\n", project, fileState(project))
	}
	var set, unset []string
	fmt.Fprintln(d.Out, "\nset:")
	for _, e := range l.Settings {
		if e.Source == "default" {
			unset = append(unset, e.Key)
			continue
		}
		set = append(set, e.Key)
		fmt.Fprintf(d.Out, "  %-22s %-28s [%s]\n", e.Key, core.Sanitize(settingText(e.Value)), e.Source)
	}
	if len(set) == 0 {
		fmt.Fprintln(d.Out, "  (nothing: every setting has its default)")
	}
	if len(unset) > 0 {
		fmt.Fprintf(d.Out, "\nnot set: %s\n", strings.Join(unset, ", "))
	}
	fmt.Fprint(d.Out, `
next:
  abacus config list              every setting, its value and where it came from (--json for scripts)
  abacus config set KEY VALUE     change one (--project for this project only)
  abacus config unset KEY         back to the default
  abacus config edit              open the file in $EDITOR
  abacus config schema            every setting's type, default and meaning, as JSON Schema
  abacus config example           a commented example file
`)
}

// configUnset removes one key from the global file or, with --project, the project file.
func configUnset(d Deps, st core.ConfigStore, projPath string, project bool, key string) int {
	var scratch core.Config
	if err := scratch.Unset(key); err != nil {
		fmt.Fprintf(d.Err, "config: %v\n", err)
		return core.ExitUsage
	}
	target := st
	if project {
		if err := core.ProjectSetAllowed(key); err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitUsage
		}
		target = core.ConfigStore{Path: projPath}
	}
	if _, err := os.Stat(target.Path); err != nil { // nothing to remove it from: do not create the file
		fmt.Fprintf(d.Out, "%s is not set (no file at %s)\n", key, target.Path)
		return core.ExitOK
	}
	if _, code, err := writeConfig(d, "unset", key, nil, func() (string, error) {
		return target.UpdateNote(func(c *core.Config) error { return c.Unset(key) })
	}); err != nil || code != 0 {
		return code
	}
	fmt.Fprintf(d.Out, "%s unset\n", key)
	return core.ExitOK
}

// pathListKeys are the list settings of paths that `config add` and `config remove` change one entry of.
var pathListKeys = []string{"roots", "exclude", "include"}

// configListEdit adds or removes one entry of a path-list setting in the global file.
func configListEdit(d Deps, st core.ConfigStore, project bool, verb, key, val string) int {
	if !slices.Contains(pathListKeys, key) {
		fmt.Fprintf(d.Err, "config: %s takes add and remove for: %s\n", verb, strings.Join(pathListKeys, ", "))
		return core.ExitUsage
	}
	if project {
		fmt.Fprintf(d.Err, "config: %s is a global setting; %s works on the global file\n", key, verb)
		return core.ExitUsage
	}
	if key == "roots" && filepath.IsAbs(val) {
		val = filepath.Clean(val) // the list holds cleaned roots: "/a/one/" must find "/a/one", and not be added twice
	}
	edit := func(c *core.Config) error {
		cur, _ := c.Get(key)
		list := filepath.SplitList(cur)
		switch i := slices.Index(list, val); {
		case verb == "add" && i < 0:
			list = append(list, val)
		case verb == "remove" && i >= 0:
			list = slices.Delete(list, i, i+1)
		}
		return c.Set(key, strings.Join(list, string(os.PathListSeparator)))
	}
	var scratch core.Config
	if err := edit(&scratch); err != nil { // a bad entry is a usage error, whatever the file holds
		fmt.Fprintf(d.Err, "config: %v\n", err)
		return core.ExitUsage
	}
	if _, code, err := writeConfig(d, verb, key, nil, func() (string, error) { return st.UpdateNote(edit) }); err != nil || code != 0 {
		return code
	}
	fmt.Fprintf(d.Out, "%s: %s %s\n", key, verb, val)
	return core.ExitOK
}

// configEdit opens the settings file in $VISUAL or $EDITOR, then checks what was saved. It needs a terminal.
// shortcut: the file is edited in place, not on a copy under the file's lock; a concurrent `config set`
// during the edit is lost if the editor saves over it.
func configEdit(d Deps, global, projPath string, project bool) int {
	if d.In == nil || !interactive(d.In) || !interactive(rawWriter(d.Out)) {
		fmt.Fprintln(d.Err, "config: edit needs a terminal; from a script use `config set KEY VALUE`, or edit "+global+" directly")
		return core.ExitUsage
	}
	path := global
	if project {
		path = projPath
	}
	editor := strings.Fields(d.getenv("VISUAL"))
	if len(editor) == 0 {
		editor = strings.Fields(d.getenv("EDITOR"))
	}
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	if _, err := os.Stat(path); err != nil {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitFail
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			fmt.Fprintf(d.Err, "config: %v\n", err)
			return core.ExitFail
		}
	}
	cmd := exec.Command(editor[0], append(editor[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = d.In, rawWriter(d.Out), rawWriter(d.Err) // the editor needs the terminal itself
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(d.Err, "config: the editor %q did not finish cleanly: %v\n", editor[0], err)
		return core.ExitFail
	}
	raw, err := core.ReadConfigRaw(path)
	if err != nil {
		fmt.Fprintf(d.Err, "config: %v\nconfig: fix it with `abacus config edit`; until then the file is not read\n", err)
		return core.ExitFail
	}
	level := core.LevelGlobal
	if project {
		level = core.LevelProject
	}
	for _, n := range core.ConfigIssues(raw, level) {
		fmt.Fprintln(d.Err, "config: "+n)
	}
	fmt.Fprintf(d.Out, "saved %s\n", path)
	return core.ExitOK
}

func runConfigValidate(args []string, asJSON bool, d Deps) int {
	var path string
	var err error
	if len(args) == 1 {
		path = args[0]
	} else {
		path, err = core.DefaultDeclarativeConfigPath()
		if err != nil {
			fmt.Fprintf(d.Err, "config validate: %v\n", err)
			return core.ExitFail
		}
	}

	// Parse without core.Validate first: it rejects version 0 / != 1, which
	// would hide the semantic schema-version hint/error from the CLI.
	data, err := os.ReadFile(path)
	var cfg core.DeclarativeConfig
	if err == nil {
		cfg, err = core.ParseDeclarativeTOML(data)
	}
	var warnings []string
	var issues []ValidationIssue
	if err == nil {
		issues = ValidateDeclarativeConfigSemantic(cfg, d.getenv)
		for _, issue := range issues {
			if issue.Severity == SeverityError && err == nil {
				err = fmt.Errorf("%s: %s", issue.Path, issue.Message)
			}
			if issue.Severity != SeverityError {
				warnings = append(warnings, fmt.Sprintf("%s [%s]: %s", issue.Path, issue.Code, issue.Message))
			}
		}
	}
	if err == nil {
		err = cfg.Validate()
	}
	if err == nil {
		err = validateDeclarativeProbes(cfg)
	}
	if err == nil {
		warnings = append(warnings, collectDeclarativeConfigWarnings(cfg, d.getenv)...)
	}

	if asJSON {
		out := struct {
			Path     string                  `json:"path"`
			Valid    bool                    `json:"valid"`
			Error    string                  `json:"error,omitempty"`
			Warnings []string                `json:"warnings,omitempty"`
			Issues   []ValidationIssue       `json:"issues,omitempty"`
			Config   *core.DeclarativeConfig `json:"config,omitempty"`
		}{
			Path:     path,
			Valid:    err == nil,
			Warnings: warnings,
			Issues:   issues,
		}
		if err != nil {
			out.Error = err.Error()
		} else {
			out.Config = &cfg
		}
		jsonOut(d.Out, out)
		if err != nil {
			return core.ExitFail
		}
		return core.ExitOK
	}

	for _, w := range warnings {
		fmt.Fprintf(d.Err, "config validate: warning: %s\n", core.Sanitize(w))
	}
	if err != nil {
		fmt.Fprintf(d.Err, "config validate: %s: %v\n", core.Sanitize(path), err)
		return core.ExitFail
	}
	fmt.Fprintf(d.Out, "valid: %s (%d localtasks, %d github, %d beads, %d hosts, %d probes)\n",
		core.Sanitize(path),
		len(cfg.Tasks.LocalTasks),
		len(cfg.Tasks.GitHub),
		len(cfg.Tasks.Beads),
		len(cfg.Hub.Hosts),
		len(cfg.Probes),
	)
	return core.ExitOK
}

// validateDeclarativeProbes verifies built-in preset resolution and compiles inline gojq
// map expressions so syntax errors are caught before `abacus up` runs.
func validateDeclarativeProbes(cfg core.DeclarativeConfig) error {
	for i, p := range cfg.Probes {
		resolved, err := probes.ResolveProbePreset(p)
		if err != nil {
			return fmt.Errorf("probes[%d] (%s): %w", i, p.Name, err)
		}
		if mapExpr := strings.TrimSpace(resolved.Map); mapExpr != "" {
			query, err := gojq.Parse(mapExpr)
			if err != nil {
				return fmt.Errorf("probes[%d] (%s): invalid gojq map: %w", i, p.Name, err)
			}
			if _, err := gojq.Compile(query, gojq.WithVariables([]string{"$now", "$host"})); err != nil {
				return fmt.Errorf("probes[%d] (%s): compile gojq map: %w", i, p.Name, err)
			}
		}
	}
	return nil
}

// isLoopbackListenAddress reports whether a host:port listen address is bound only to loopback.
// Empty and unspecified hosts bind all interfaces; non-localhost names are treated as exposed
// because resolving them could point anywhere.
func isLoopbackListenAddress(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	host = strings.TrimSpace(host)
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	return name == "localhost" || strings.HasSuffix(name, ".localhost")
}

// collectDeclarativeConfigWarnings reports non-fatal operational issues (unset secret env vars
// or an unauthenticated non-loopback hub listener) without rejecting an otherwise valid schema.
func collectDeclarativeConfigWarnings(cfg core.DeclarativeConfig, getenv func(string) string) []string {
	var warnings []string
	seenEnv := make(map[string]bool)
	checkEnv := func(where, envName string) {
		envName = strings.TrimSpace(envName)
		if envName == "" || getenv == nil || strings.TrimSpace(getenv(envName)) != "" {
			return
		}
		key := where + ":" + envName
		if seenEnv[key] {
			return
		}
		seenEnv[key] = true
		warnings = append(warnings, fmt.Sprintf("%s references unset env %s (set with: export %s=...)", where, envName, envName))
	}

	checkEnv("hub.token_env", cfg.Hub.TokenEnv)
	tokenEnv := strings.TrimSpace(cfg.Hub.TokenEnv)
	hasToken := tokenEnv != "" && getenv != nil && strings.TrimSpace(getenv(tokenEnv)) != ""
	if listen := strings.TrimSpace(cfg.Hub.Listen); listen != "" && !hasToken && !isLoopbackListenAddress(listen) {
		warnings = append(warnings, fmt.Sprintf("hub.listen %q is non-loopback without an active bearer token; set token_env = \"ABACUS_HOST_TOKEN\" before exposing", listen))
	}
	for _, h := range cfg.Hub.Hosts {
		checkEnv(fmt.Sprintf("hub.hosts (%s)", h.Name), h.BearerTokenEnv)
	}
	for _, p := range cfg.Probes {
		checkEnv(fmt.Sprintf("probes (%s)", p.Name), p.BearerTokenEnv)
	}
	for _, g := range cfg.Tasks.GitHub {
		label := g.Name
		if label == "" {
			label = g.Repo
		}
		checkEnv(fmt.Sprintf("tasks.github (%s)", label), g.TokenEnv)
	}
	return warnings
}
