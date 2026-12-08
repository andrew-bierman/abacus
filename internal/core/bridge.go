package core

import (
	"context"
	"os"
	"strings"
)

// The tool bridge: `abacus tool NAME ARGS...` runs one of the tools abacus carries (or Rex) with its
// arguments untouched and the environment abacus already works out for it. Each module that owns a tool
// says how (Bridger); the command itself lives in internal/cli. See docs/design/2026-12-09-tool-bridge.md.

// BridgeTool is a tool the bridge can run.
type BridgeTool struct {
	Name string
	For  string // what it is for, in product terms
}

// BridgeTools lists them in the order `abacus tool list` prints them.
var BridgeTools = []BridgeTool{
	{"bd", "Tasks: the tracker behind every project's tasks (create, update, query, dependencies)"},
	{"beads-lease", "Leases: claim and release resources so agents do not collide"},
	{"lambe", "Queues: the run daemon and the queue of agent runs"},
	{"board", "Board: the message board (channels, threads, tasks)"},
	{"abtop", "Agents: a live full-screen monitor of running coding agents"},
	{"rex", "Terminal workspaces: sessions, tabs and panes (optional; abacus does not carry it)"},
}

// BridgeScope is what `abacus tool` knows about where the call is aimed.
type BridgeScope struct {
	Dir         string // the project folder chosen with --project or --tracker ("" when none was)
	LambeConfig string // that project's Queues config, when it has one
	Actor       string // the default BEADS_ACTOR ("" when the caller's environment already sets one)
	// Unscoped says the call needs no tracker (a help or version request), so none is required.
	Unscoped bool
}

// BridgeSpec is how to run a tool: the program, arguments abacus puts before the caller's, the
// environment filter and the variables added after it. The caller's arguments follow Pre unchanged.
type BridgeSpec struct {
	Bin   string
	Pre   []string
	Scrub func([]string) []string
	Env   []string
}

// Bridger is implemented by a module whose tool `abacus tool` can run. An error means the call must not
// run (no project chosen, scope that does not apply, tool missing); its text is shown as is.
type Bridger interface {
	Bridge(ctx context.Context, s BridgeScope) (BridgeSpec, error)
}

// ToolEnv is the environment a tool runs in: the process environment through scrub, then extra, with
// the bundled tools first on PATH and telemetry off. ExecRunner and the bridge share it.
func ToolEnv(scrub func([]string) []string, extra []string) []string {
	env := os.Environ()
	if scrub != nil {
		env = scrub(env)
	}
	return SidecarEnv(NoTelemetryEnv(append(env, extra...)))
}

// ActorFor is the actor name tools run under: the actor setting, else a name from the user and machine.
func ActorFor(store ConfigStore, cwd string) string {
	if c, _ := LoadEffective(store, cwd); c.Actor != "" {
		return c.Actor
	}
	return SuggestActor()
}

// ToolList is `abacus tool list --json`.
type ToolList struct {
	SchemaVersion int             `json:"schema_version"`
	Tools         []ToolListEntry `json:"tools"`
}

// ToolListEntry is one tool in the list. Kind is built-in (inside the abacus binary) or external.
type ToolListEntry struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Version string `json:"version,omitempty"`
	// Using is "built-in" or the path of the copy in use (your own, from a setting or the PATH).
	Using string `json:"using,omitempty"`
	// Note is the untested-version line, when it applies.
	Note   string `json:"note,omitempty"`
	State  string `json:"state"` // ready, or the reason it cannot run: absent, broken, incompatible, preparing
	Detail string `json:"detail,omitempty"`
	For    string `json:"for"`
}

// UntestedNote is the one calm line for a copy of a tool you chose whose version is not the one abacus is
// tested with. Tested means the same major.minor as the built-in version; a newer or older patch is fine.
// It is information, never an error: "" when the version is in range, unknown, or there is nothing to compare.
func UntestedNote(version, pinned string) string {
	mm := func(v string) string {
		p := strings.SplitN(trimV(v), ".", 3)
		if len(p) < 2 {
			return ""
		}
		return p[0] + "." + p[1]
	}
	if a, b := mm(version), mm(pinned); a == "" || b == "" || a == b {
		return ""
	}
	return "untested version: abacus may misread task data"
}

// ToolSource says which binary runs a tool, for words: "built-in", or the chosen path.
func ToolSource(d Detection) string {
	if d.Source == SourceEmbedded || d.Source == "" {
		return "built-in"
	}
	return d.Path
}
