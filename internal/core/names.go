package core

import "strings"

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
