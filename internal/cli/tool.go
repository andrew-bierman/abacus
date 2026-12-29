package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

const toolUsage = `usage: abacus tool list [--json]
       abacus tool NAME [--project NAME | --tracker DIR] [--] ARGS...

list shows the tools abacus can run for you. NAME is one of those; abacus runs it with ARGS exactly as
given, with its input, output and exit code passed straight through, and with the settings abacus already
works out for it (the project's tracker, the actor name, the Queues config), so you never need their paths.
--project and --tracker must come before ARGS; after them they belong to the tool. Ask the tool for its own
help, for example: abacus tool bd --help

This is the escape hatch for what abacus does not wrap itself. It does not ask for confirmation and has no
--dry-run: whatever the tool allows, it does. Prefer abacus's own commands (tasks, leases, queues, board)
where they exist.`

// runTool is `abacus tool`: list, or run one tool.
func runTool(rest []string, d Deps) int {
	if len(rest) == 0 {
		fmt.Fprintln(d.Err, toolUsage)
		return core.ExitUsage
	}
	if rest[0] == "list" {
		return runToolList(rest[1:], d)
	}
	return runToolRun(rest[0], rest[1:], d)
}

func runToolList(rest []string, d Deps) int {
	fs := newFlagSet("tool list")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "tool list: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	ctx, cancel := d.withTimeout(cliTimeout + core.DetectRetryDeadline + core.PreparingWait)
	defer cancel()
	entries := d.detect(ctx, Options{})
	out := core.ToolList{SchemaVersion: core.SchemaVersion, Tools: []core.ToolListEntry{}}
	for _, t := range core.BridgeTools {
		e := core.ToolListEntry{Name: t.Name, Kind: "external", State: string(core.Absent), For: t.For}
		if core.IsBundledTool(t.Name) {
			e.Kind = "built-in"
		}
		if en, ok := entryOf(entries, t.Name); ok {
			e.State, e.Version = string(en.Detection.State), en.Detection.Version
			if en.Detection.State == core.Ready {
				e.Using = core.ToolSource(en.Detection)
				e.Note = core.UntestedNote(e.Version, core.PinnedVersions()[t.Name])
			}
			if en.Detection.State != core.Ready {
				e.Detail = core.AbsentSentence(t.Name, en.Detection.Detail)
			}
		}
		if e.State == string(core.Absent) && e.Detail == "" {
			e.Detail = core.AbsentSentence(t.Name, "")
		}
		out.Tools = append(out.Tools, e)
	}
	if *asJSON {
		jsonOut(d.Out, out)
		return core.ExitOK
	}
	for _, e := range out.Tools {
		fmt.Fprintf(d.Out, "%-12s %-9s %-8s %s\n", e.Name, e.Kind, e.State, strings.TrimSpace(e.Version))
		fmt.Fprintf(d.Out, "    %s\n", e.For)
		if e.Using != "" && e.Using != "built-in" {
			fmt.Fprintf(d.Out, "    using: %s\n", core.Sanitize(e.Using))
		}
		if e.Note != "" {
			fmt.Fprintf(d.Out, "    %s\n", e.Note)
		}
		if e.Detail != "" {
			fmt.Fprintf(d.Out, "    %s\n", core.Sanitize(e.Detail))
		}
	}
	fmt.Fprintf(d.Out, "\nrun one: %s tool NAME [--project NAME] ARGS...   its own help: %s tool NAME --help\n", brand.Name, brand.Name)
	return core.ExitOK
}

func entryOf(entries []core.Entry, id string) (core.Entry, bool) {
	for _, e := range entries {
		if e.Module.ID() == id {
			return e, true
		}
	}
	return core.Entry{}, false
}

// helpRequest reports whether args only ask the tool to describe itself, which needs no tracker.
func helpRequest(args []string) bool {
	if len(args) == 0 || slices.Contains([]string{"help", "version", "--version", "-v"}, args[0]) {
		return true
	}
	return slices.Contains(args, "--help") || slices.Contains(args, "-h")
}

func runToolRun(name string, rest []string, d Deps) int {
	if !slices.ContainsFunc(core.BridgeTools, func(t core.BridgeTool) bool { return t.Name == name }) {
		fmt.Fprintf(d.Err, "tool: unknown tool %q (%s tool list shows them)\n", core.Sanitize(name), brand.Name)
		return core.ExitUsage
	}
	var o Options
	var project string
	// abacus's own flags come first; the first word that is not one starts the tool's arguments. "--" ends them.
	for len(rest) > 0 {
		flagName, val, hasVal := strings.Cut(strings.TrimLeft(rest[0], "-"), "=")
		if rest[0] == "--" {
			rest = rest[1:]
			break
		}
		if !strings.HasPrefix(rest[0], "--") || (flagName != "project" && flagName != "tracker") {
			break
		}
		rest = rest[1:]
		if !hasVal {
			if len(rest) == 0 {
				fmt.Fprintf(d.Err, "tool %s: --%s needs a value\n", name, flagName)
				return core.ExitUsage
			}
			val, rest = rest[0], rest[1:]
		}
		if val == "" {
			fmt.Fprintf(d.Err, "tool %s: --%s needs a value\n", name, flagName)
			return core.ExitUsage
		}
		if flagName == "project" {
			project = val
		} else {
			o.Tracker, o.trackerSet = val, true
		}
	}
	if project != "" && o.Tracker != "" {
		fmt.Fprintf(d.Err, "tool %s: --project and --tracker both name where the call goes: use one\n", name)
		return core.ExitUsage
	}
	if code, ok := o.resolve(d); !ok {
		return code
	}
	scope := core.BridgeScope{Unscoped: helpRequest(rest)}
	if project != "" {
		ps, code, ok := taskProjects(d, o)
		if !ok {
			return code
		}
		i := slices.IndexFunc(ps, func(p core.Project) bool { return p.Name == project })
		if i < 0 {
			var names []string
			for i, p := range ps {
				if i == 12 {
					names = append(names, fmt.Sprintf("and %d more", len(ps)-12))
					break
				}
				names = append(names, core.Sanitize(p.Name))
			}
			fmt.Fprintf(d.Err, "tool %s: no project %q (found: %s; `%s workspaces` lists them)\n", name, core.Sanitize(project), strings.Join(names, ", "), brand.Name)
			return core.ExitUsage
		}
		scope.Dir, scope.LambeConfig = ps[i].Dir, ps[i].LambeConfig
	} else if o.Tracker != "" {
		scope.Dir = o.Tracker
	}
	if d.getenv("BEADS_ACTOR") == "" {
		cwd, _ := os.Getwd()
		scope.Actor = core.ActorFor(d.configStoreOrDefault(), cwd)
	}
	ctx, cancel := d.withTimeout(cliTimeout + core.DetectRetryDeadline + core.PreparingWait)
	entries := d.detect(ctx, o)
	en, ok := entryOf(entries, name)
	if !ok || en.Detection.State == core.Absent || en.Detection.State == core.Broken || en.Detection.State == core.Preparing {
		cancel()
		detail := "is not available"
		if ok {
			detail = core.AbsentSentence(name, en.Detection.Detail)
		}
		return failf(d, core.CodeNotConnected, "tool %s: %s\n", name, strings.TrimSpace(detail))
	}
	br, ok := en.Module.(core.Bridger)
	if !ok {
		cancel()
		return failf(d, core.CodeFailed, "tool %s: cannot be run through abacus\n", name)
	}
	spec, err := br.Bridge(ctx, scope)
	cancel()
	if err != nil {
		return failf(d, core.CodeFor(err), "tool %s: %s\n", name, core.Sanitize(err.Error()))
	}
	if spec.Bin == "" {
		return failf(d, core.CodeNotConnected, "tool %s: is not available\n", name)
	}
	return execTool(d, spec, rest)
}

// execTool runs the tool with the caller's terminal, and returns its exit code (128+n when a signal ended it).
func execTool(d Deps, spec core.BridgeSpec, args []string) int {
	if err := core.CheckBuiltIn(spec.Bin); err != nil {
		return failf(d, core.CodeFailed, "tool: %v\n", err)
	}
	cmd := exec.Command(spec.Bin, append(append([]string{}, spec.Pre...), args...)...)
	cmd.Env = core.ToolEnv(spec.Scrub, spec.Env)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = d.In, rawWriter(d.Out), rawWriter(d.Err)
	if err := cmd.Start(); err != nil {
		return failf(d, core.CodeFailed, "tool: %s\n", core.Sanitize(err.Error()))
	}
	if c, ok := d.Out.(*counter); ok {
		c.n++ // the tool's own output (or silence) is the answer: no second error document after it
	}
	// Ctrl-C reaches the tool through the terminal; abacus waits for it. A termination request is passed on.
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sig)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sig:
				if s != os.Interrupt {
					_ = cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(done)
	var ee *exec.ExitError
	switch {
	case err == nil:
		return core.ExitOK
	case errors.As(err, &ee):
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return failf(d, core.CodeFailed, "tool: %s\n", core.Sanitize(err.Error()))
}

// rawWriter is the writer underneath abacus's counting wrappers: the real terminal or pipe, so the tool
// sees a terminal when there is one (colors, prompts, full-screen tools) and nothing re-buffers its output.
func rawWriter(w io.Writer) io.Writer {
	switch v := w.(type) {
	case *counter:
		return rawWriter(v.w)
	case *sink:
		return rawWriter(v.w)
	case *bufOut: // a child writes straight to the pipe: what we buffered goes first
		_ = v.Flush()
		return v.w
	case flushFirst:
		_ = v.b.Flush()
		return v.w
	}
	return w
}
