package core

import (
	"path/filepath"
	"regexp"
	"strings"
)

// productTitles are the words a person sees for a part of Abacus, by module id. The tools behind them are an
// implementation detail: a name appears only where the person can configure it or a fix needs it.
var productTitles = map[string]string{
	"bd": "Tasks", "graph": "Task graph", "beads-lease": "Leases", "lambe": "Queues",
	"board": "Board", "agents": "Agents", "abtop": "Agents", "rex": "Terminal sessions",
	"config": "Settings", "installs": "Installs",
}

// ProductTitle is the front-end heading of a module in Diagnostics; an unknown id keeps the module's own name.
func ProductTitle(id, name string) string {
	if t, ok := productTitles[id]; ok {
		return t
	}
	return name
}

// ProductCheckName is a check's label in Diagnostics: a tool's own "<tool> doctor" self-check reads "Self-check".
func ProductCheckName(name string) string {
	if strings.HasSuffix(name, " doctor") {
		return "Self-check"
	}
	return name
}

// checkLabels rename a built-in tool's own check names to product words, by tool.
var checkLabels = map[string]map[string]string{
	"lambe": {"config": "configuration", "workflow": "workflow file", "tracker": "task source", "gates": "completion gates",
		"bd": "task tracker", "daemon": "supervisor", "service": "background service", "harness": "agent runner", "stateapi": "live state", "rex": "terminal sessions"},
	"beads-lease": {"config": "configuration", "coord": "hub wrapper"},
}

// ProductLabel is the Diagnostics label for a check a built-in tool reported; an unknown name stays as it is.
func ProductLabel(tool, name string) string {
	if l, ok := checkLabels[tool][name]; ok {
		return l
	}
	return name
}

var (
	tempToolsPath = regexp.MustCompile(`[^\s:]*abacus-tools-\w+(/[^\s:]*)?`)
	toolVersion   = regexp.MustCompile(`^\w[\w-]* version (\S+) \([0-9a-f]+\) at built in$`)
)

// HideBuiltInPaths replaces where a built-in tool was unpacked (the private run folder, or the tools
// folder) with "built in": that place is not something a person can use or should see.
func HideBuiltInPaths(s string) string {
	s = tempToolsPath.ReplaceAllString(s, "built in")
	if root, err := ToolsDir(); err == nil {
		s = regexp.MustCompile(regexp.QuoteMeta(filepath.Clean(root))+`(/[^\s:]*)?`).ReplaceAllString(s, "built in")
	}
	if m := toolVersion.FindStringSubmatch(s); m != nil {
		return "built in, version " + m[1]
	}
	return s
}

// builtInCommand makes a built-in tool's own advice runnable: its commands are not on the person's PATH.
func builtInCommand(fix string) string {
	return strings.ReplaceAll(fix, "`lambe ", "`abacus tool lambe ")
}
