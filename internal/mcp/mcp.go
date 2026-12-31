// Package mcp is `abacus mcp`: a stdio JSON-RPC 2.0 Model Context Protocol
// server with no logic of its own. Its tools are generated 1:1 from the serve
// operation registry (internal/serve.Operations) and tools/call dispatches
// straight to the serve engine, so preview/apply, idempotency and the audit
// gate are exactly the ones `serve --stdio` enforces. Only initialize,
// notifications/initialized, tools/list and tools/call are handled.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/serve"
)

const protocolVersion = "2024-11-05"

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Serve runs the MCP server over in/out until in is closed or ctx ends.
func Serve(ctx context.Context, cfg serve.Config, in io.Reader, out io.Writer) error {
	s := serve.New(cfg)
	ops := s.Operations()
	byName := make(map[string]serve.Operation, len(ops))
	for _, op := range ops {
		byName[op.Name] = op
	}
	br := bufio.NewReaderSize(in, 1<<20)
	var mu sync.Mutex
	write := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		_, err = fmt.Fprintln(out, string(b))
		return err
	}
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if werr := handle(ctx, s, byName, ops, line, write); werr != nil {
				return werr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func handle(ctx context.Context, s *serve.Server, byName map[string]serve.Operation, ops []serve.Operation, line []byte, write func(any) error) error {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return write(response{JSONRPC: "2.0", ID: nil, Error: &rpcError{Code: -32700, Message: "parse error"}})
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return write(response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32600, Message: "invalid request"}})
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		ver := p.ProtocolVersion
		if ver == "" {
			ver = protocolVersion
		}
		return write(response{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
			"protocolVersion": ver,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": brand.Name, "version": "1"},
		}})
	case "notifications/initialized":
		return nil // notification: no reply
	case "tools/list":
		tools := make([]tool, 0, len(ops))
		for _, op := range ops {
			tools = append(tools, tool{Name: op.Name, Description: op.Result, InputSchema: op.Params})
		}
		return write(response{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": tools}})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return write(response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "tools/call needs name and arguments"}})
		}
		if _, ok := byName[p.Name]; !ok {
			return write(response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "unknown tool " + p.Name}})
		}
		res, err := s.Invoke(ctx, p.Name, p.Arguments)
		if err != nil {
			return write(response{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
				"isError": true,
			}})
		}
		b, _ := json.Marshal(res)
		return write(response{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(b)}},
			"isError": false,
		}})
	default:
		return write(response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found: " + req.Method}})
	}
}
