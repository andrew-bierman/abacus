package serve

import (
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// paramSchema is the JSON Schema of one operation's params, mirroring the
// handler's decodeParams struct exactly: a field the handler does not take is
// refused, so the schema lists only what it takes. Empty params are an
// empty object schema.
func paramSchema(name string) map[string]any {
	props := map[string]any{}
	add := func(k string, v any) { props[k] = v }
	str := func() map[string]any { return map[string]any{"type": "string"} }
	num := func() map[string]any { return map[string]any{"type": "integer"} }
	bools := func() map[string]any { return map[string]any{"type": "boolean"} }
	arrStr := func() map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	}
	switch {
	case name == "version" || name == "doctor" || name == "status" || name == "board" ||
		name == "leases" || name == "queues" || name == "tasks.summary" || name == "workspace" ||
		name == "setup.state" || name == "config.show":
		// no params
	case name == "agents":
		add("harness", str())
		add("state", str())
		add("repo", str())
		add("query", str())
	case name == "search":
		add("query", str())
		add("domains", arrStr())
		add("limit", num())
	case name == "tasks.list" || name == "tasks.tree":
		add("cached", bools())
		add("scope", str())
		add("query", str())
		add("sort", str())
		add("reverse", bools())
		add("preset", str())
		add("max_age_ms", num())
		add("limit", num())
		add("offset", num())
	case name == "tasks.board":
		add("scope", str())
		add("query", str())
		add("group", str())
		add("closed", bools())
		add("max_age_ms", num())
		add("cached", bools())
	case name == "tasks.show":
		add("id", str())
	case name == "tasks.graph":
		add("id", str())
		add("whole", bools())
		add("depth", num())
	case name == "tasks.history":
		add("id", str())
		add("limit", num())
	case name == "tasks.since":
		add("fingerprint", str())
	case name == "workspaces":
		add("suggest", bools())
	case name == "subscribe" || name == "unsubscribe":
		add("topics", arrStr())
	case name == "plan.tasks.bulk":
		add("ids", arrStr())
		add("op", str())
		add("value", str())
		add("clear", bools())
	case name == "plan.board.post":
		add("channel", str())
		add("text", str())
		add("again", bools())
	case name == "plan.board.reply":
		add("id", str())
		add("text", str())
		add("again", bools())
	case name == "plan.queue.add" || name == "plan.queue.retry" || name == "plan.queue.stop":
		add("id", str())
		add("workflow", str())
		add("reason", str())
		add("host", str())
		add("instance", str())
		add("idempotency_key", str())
		add("expect_state", str())
	case name == "plan.setup":
		add("step", str())
	case name == "plan.config.set":
		add("key", str())
		add("value", map[string]any{"type": []string{"string", "array"}})
	case name == "plan.cancel":
		add("plan_id", str())
	case name == "apply":
		add("plan_id", str())
		add("expected_digest", str())
	case strings.HasPrefix(name, "plan.task."):
		for _, k := range taskFields[core.TaskOp(strings.TrimPrefix(name, "plan.task."))] {
			switch k {
			case "priority":
				add(k, num())
			case "clear":
				add(k, bools())
			case "description":
				add(k, map[string]any{"type": []any{"string", "null"}})
			default:
				add(k, str())
			}
		}
	default:
		// unknown operation: empty schema; the parity test fails on this
	}
	return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
}

// resultName names the typed report an operation returns.
func resultName(name string) string {
	switch {
	case strings.HasPrefix(name, "plan."):
		return "core.ServePlan (preview only: nothing written until apply)"
	case name == "apply":
		return "core.ServeApplied (single-use plan, audited)"
	case name == "subscribe" || name == "unsubscribe":
		return "core.ServeSubscribed"
	case name == "tasks.since":
		return "core.TasksSince"
	case name == "tasks.show":
		return "task detail report"
	case name == "tasks.graph":
		return "task graph report"
	case name == "tasks.history":
		return "task history report"
	case name == "tasks.board":
		return "task board report"
	case name == "tasks.tree":
		return "task tree report"
	case name == "tasks.list":
		return "task list report"
	case name == "workspaces":
		return "workspaces report"
	case name == "setup.state":
		return "core.SetupReport"
	case name == "config.show":
		return "core.ConfigShow"
	case name == "version":
		return "core.VersionReport"
	case name == "doctor":
		return "core.DoctorReport"
	case name == "status":
		return "core.FleetStatusReport"
	case name == "agents":
		return "core.AgentsReport"
	case name == "search":
		return "search report"
	case name == "workspace":
		return "core.WorkspaceReport"
	default:
		return "domain report"
	}
}

// frontendCoverage declares, per frontend, whether the operation is offered.
// "" means present; any other value is the reason it is unsupported. Serve and
// MCP are present by construction and are not listed.
func frontendCoverage(name string) map[string]string {
	// Default: CLI and Mac offer every operation; the TUI is in-process core
	// and calls no serve method, so it is present only where a section
	// implements the operation directly (see TestRegistryTUICoverage).
	f := map[string]string{"cli": "", "tui": "TUI is in-process core: no serve method call", "mac": ""}
	switch name {
	case "doctor", "board", "queues", "search", "tasks.list", "tasks.graph", "workspace":
		f["tui"] = ""
	case "subscribe", "unsubscribe":
		f["cli"] = "CLI is one-shot: no subscription transport"
		f["tui"] = "TUI is in-process: no subscription transport"
		if name == "unsubscribe" {
			f["mac"] = "Mac app subscribes only; no unsubscribe call"
		}
	case "apply":
		f["cli"] = "CLI applies inline with --yes/--dry-run; no held plan ids"
		f["tui"] = "TUI applies via core.Applier directly, not serve apply"
	case "plan.cancel":
		f["cli"] = "CLI has no held plans to cancel"
		f["tui"] = "TUI has no held plans to cancel"
	case "tasks.since":
		f["cli"] = "CLI has no fingerprint delta; use tasks list"
		f["tui"] = "TUI polls whole reads; no fingerprint delta"
		f["mac"] = "Mac app polls whole reads; no tasks.since call"
	case "tasks.tree":
		f["tui"] = "TUI shows flat list and kanban, no tree view"
	case "plan.queue.add", "plan.queue.retry", "plan.queue.stop":
		f["tui"] = "TUI plans queue actions via core.PlanAction directly"
		f["mac"] = "Mac queues go through the factory adapter, not plan.queue.*"
	case "plan.task.create", "plan.task.update", "plan.task.close", "plan.task.reopen",
		"plan.task.label-add", "plan.task.label-remove", "plan.task.priority", "plan.task.assign",
		"plan.task.dep-add", "plan.task.dep-remove", "plan.task.comment", "plan.tasks.bulk",
		"plan.board.post", "plan.board.reply", "plan.setup", "plan.config.set":
		f["tui"] = "TUI plans via core directly (PlanTaskChange/PlanBoardChange/PlanAction), not serve plan.*"
	}
	return f
}
