package serve

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Operation is one entry of the operation registry: the single list every frontend
// (CLI, serve, TUI, Mac, MCP) is built from. Name is the serve method, Params is
// the JSON Schema of its params, Result names the typed report it returns, and
// Mutating says whether it may write (plan.* and apply only). Frontends maps
// "cli", "tui" and "mac" to "" when the frontend offers the operation, or to a
// reason when it does not: a missing operation is declared unsupported, never
// silently absent. Serve and MCP are present by construction: MCP tools are
// generated 1:1 from this registry and serve dispatches these methods.
type Operation struct {
	Name      string            `json:"name"`
	Mutating  bool              `json:"mutating"`
	Params    map[string]any    `json:"params"`
	Result    string            `json:"result"`
	Frontends map[string]string `json:"frontends"`
}

// Operations returns the registry, sorted by name, for the methods this server
// dispatches. initialize and shutdown are transport, not operations.
func (s *Server) Operations() []Operation {
	names := make([]string, 0, len(s.ms))
	for n := range s.ms {
		if n == "initialize" || n == "shutdown" {
			continue
		}
		names = append(names, n)
	}
	slices.Sort(names)
	ops := make([]Operation, 0, len(names))
	for _, n := range names {
		ops = append(ops, Operation{
			Name:      n,
			Mutating:  n == "apply" || strings.HasPrefix(n, "plan."),
			Params:    paramSchema(n),
			Result:    resultName(n),
			Frontends: frontendCoverage(n),
		})
	}
	return ops
}

// Invoke runs one operation directly, bypassing the transport framing. It is the
// one dispatch MCP uses: tools/call is a serve method call, nothing more.
func (s *Server) Invoke(ctx context.Context, name string, params json.RawMessage) (any, error) {
	m, ok := s.ms[name]
	if !ok {
		return nil, &apiError{rpc: rpcMethodNotFound, code: core.CodeUsage, msg: "unknown operation " + name}
	}
	return m.fn(ctx, params)
}
