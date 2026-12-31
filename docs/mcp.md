# `abacus mcp`

`abacus mcp` is a stdio JSON-RPC 2.0 Model Context Protocol server. It
handles only `initialize`, `notifications/initialized`, `tools/list` and
`tools/call` — no other methods, no network port, no state of its own.

## One registry

Every tool is generated 1:1 from the operation registry in
`internal/serve/registry.go` (`serve.Server.Operations()`), the same list
`abacus serve --stdio` dispatches. A tool's name is the serve method, its
`inputSchema` is the method's params, and `tools/call` invokes the serve
engine directly (`Server.Invoke`). There is no second dispatch and no logic
in the MCP layer: preview/apply, idempotency, expect-state and the audit gate
are the engine's, so an MCP client cannot bypass the confirmation safety
`serve` enforces.

## Writes are preview by default

- `plan.*` tools only build a plan (a digest, argv and lines) and hold it
  under a plan id. Nothing is written.
- `apply` takes a `plan_id` (and optionally `expected_digest`) and runs the
  held plan exactly once. A second `apply` of the same id is refused.
- `plan.cancel` drops a held plan.
- Queue writes (`plan.queue.add|retry|stop`) take an `idempotency_key` and
  `expect_state` exactly as `serve` does; resending the same key replays the
  same receipt.

## Parity

`internal/serve/registry_test.go` checks that the registry matches the
engine's methods, that `tools/list` covers every operation, and that a
`tools/call` returns the same report as the serve method. Each operation
declares its CLI, TUI and Mac coverage; a missing operation is declared
`unsupported: <reason>` rather than silently absent. Gaps found (not fixed
here):

- TUI: in-process core, no serve method calls. Only `doctor`, `board`,
  `queues`, `search`, `tasks.list`, `tasks.graph` and `workspace` have a
  section implementing the operation; `tasks.tree`, `tasks.since`,
  `subscribe`/`unsubscribe`, all `plan.*`, `apply` and `plan.cancel` are
  unsupported (the TUI plans and applies through core directly).
- Mac: `tasks.since`, `unsubscribe` and `plan.queue.*` are unsupported
  (queues go through the factory adapter).
- CLI: `subscribe`/`unsubscribe`, `apply`, `plan.cancel` and `tasks.since`
  are unsupported (one-shot commands apply inline with `--yes`/`--dry-run`).

## Usage

```sh
abacus mcp [--demo] [--tracker DIR] [--all] [--lambe-config FILE]
```

Run it from an MCP client over stdin/stdout. Like `serve`, it refuses a
terminal or a regular file on stdin.
