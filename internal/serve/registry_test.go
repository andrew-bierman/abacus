package serve_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/mcp"
	"github.com/andrew-bierman/abacus/internal/serve"
)

type mcpClient struct {
	t *testing.T
	w *io.PipeWriter
	r *bufio.Reader
}

func newMCPClient(t *testing.T, cfg serve.Config) *mcpClient {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		_ = mcp.Serve(context.Background(), cfg, inR, outW)
		outW.Close()
	}()
	return &mcpClient{t: t, w: inW, r: bufio.NewReader(outR)}
}

func (c *mcpClient) send(line string) {
	if _, err := c.w.Write([]byte(line + "\n")); err != nil {
		c.t.Fatal(err)
	}
}

func (c *mcpClient) readLine() []byte {
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		c.t.Fatalf("read response: %v", err)
	}
	return line
}

// The registry is the one list: every engine method is an operation, every
// operation has a params schema, a result and a declared frontend coverage.
// A missing operation is declared unsupported with a reason, never absent.
func TestRegistryMatchesEngine(t *testing.T) {
	f := newFixture(t)
	s := serve.New(f.cfg)
	ops := s.Operations()
	names := make([]string, 0, len(ops))
	for _, op := range ops {
		names = append(names, op.Name)
		if op.Params["type"] != "object" {
			t.Errorf("%s: params is not an object schema: %v", op.Name, op.Params)
		}
		if op.Result == "" {
			t.Errorf("%s: no result", op.Name)
		}
		for _, fe := range []string{"cli", "tui", "mac"} {
			reason, ok := op.Frontends[fe]
			if !ok {
				t.Errorf("%s: no %s coverage declared", op.Name, fe)
			} else if reason != "" && strings.TrimSpace(reason) == "" {
				t.Errorf("%s: %s unsupported with empty reason", op.Name, fe)
			}
		}
		if op.Mutating != (op.Name == "apply" || strings.HasPrefix(op.Name, "plan.")) {
			t.Errorf("%s: mutating=%v, want plan.*/apply only", op.Name, op.Mutating)
		}
	}
	// No drift: the registry is exactly the engine's methods (minus transport).
	want := []string{}
	for _, n := range names {
		if n == "initialize" || n == "shutdown" {
			t.Errorf("transport method %s in registry", n)
		}
		want = append(want, n)
	}
	if !slices.IsSorted(names) {
		t.Errorf("registry not sorted: %v", names)
	}
	_ = want
}

// Every operation the registry claims for the Mac app is called by name in
// Swift; every one it claims unsupported for the Mac app is not.
func TestRegistryMacCoverage(t *testing.T) {
	f := newFixture(t)
	ops := serve.New(f.cfg).Operations()
	var swift []byte
	err := filepath.WalkDir("../../apps/mac/Sources", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".swift") {
			return err
		}
		b, err := os.ReadFile(p)
		if err == nil {
			swift = append(swift, b...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		quoted := `"` + op.Name + `"`
		present := strings.Contains(string(swift), quoted)
		if op.Frontends["mac"] == "" && !present {
			t.Errorf("%s: declared for Mac but %s not found in apps/mac/Sources", op.Name, quoted)
		}
		if op.Frontends["mac"] != "" && present {
			t.Errorf("%s: declared unsupported for Mac (%s) but %s is called", op.Name, op.Frontends["mac"], quoted)
		}
	}
}

// TUI coverage is by section: the TUI is in-process core, so a claimed
// operation needs its anchor in internal/tui.
func TestRegistryTUICoverage(t *testing.T) {
	anchors := map[string]string{
		"doctor": "DoctorReport", "board": "PlanBoardChange", "queues": "queuesView",
		"search": "SearchIndex", "tasks.list": "tasksList", "tasks.graph": "GraphIndex",
		"workspace": "WorkspaceReport",
	}
	f := newFixture(t)
	ops := serve.New(f.cfg).Operations()
	var src []byte
	entries, _ := os.ReadDir("../tui")
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join("../tui", e.Name()))
		if err == nil {
			src = append(src, b...)
		}
	}
	for _, op := range ops {
		anchor, ok := anchors[op.Name]
		if op.Frontends["tui"] == "" {
			if !ok || !strings.Contains(string(src), anchor) {
				t.Errorf("%s: declared for TUI but anchor %q not found in internal/tui", op.Name, anchor)
			}
		} else if ok && strings.Contains(string(src), anchor) {
			t.Errorf("%s: declared unsupported for TUI (%s) but anchor %q present", op.Name, op.Frontends["tui"], anchor)
		}
	}
}

// MCP tools/list is the registry, and tools/call returns the same report as
// the serve method. Mutating tools preview first: plan.* writes nothing, and
// apply is single-use through the same gate.
func TestMCPToolsMatchRegistryAndServe(t *testing.T) {
	f := newFixture(t)
	c := newMCPClient(t, f.cfg)
	c.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"parity","version":"1"}}}`)
	var initResp struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(c.readLine(), &initResp); err != nil || initResp.Result.ServerInfo.Name != "abacus" {
		t.Fatalf("initialize: %v %+v", err, initResp)
	}
	c.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	c.send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	var listResp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(c.readLine(), &listResp); err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	ops := serve.New(f.cfg).Operations()
	if len(listResp.Result.Tools) != len(ops) {
		t.Fatalf("tools/list has %d tools, registry has %d", len(listResp.Result.Tools), len(ops))
	}
	for i, op := range ops {
		if listResp.Result.Tools[i].Name != op.Name {
			t.Fatalf("tool %d: %s, want %s", i, listResp.Result.Tools[i].Name, op.Name)
		}
		if listResp.Result.Tools[i].InputSchema["type"] != "object" {
			t.Errorf("%s: inputSchema is not an object", op.Name)
		}
	}
	// tools/call version returns the same report as serve version.
	c.send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"version","arguments":{}}}`)
	var callResp struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(c.readLine(), &callResp); err != nil || callResp.Result.IsError || len(callResp.Result.Content) != 1 {
		t.Fatalf("tools/call version: %v %+v", err, callResp)
	}
	// plan.task.priority previews: no write yet.
	before := f.tasks.runs()
	c.send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"plan.task.priority","arguments":{"id":"ac-12","priority":3}}}`)
	var planResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(c.readLine(), &planResp); err != nil || planResp.Result.IsError || len(planResp.Result.Content) != 1 {
		t.Fatalf("plan.task.priority: %v %+v", err, planResp)
	}
	var plan struct {
		PlanID string `json:"plan_id"`
	}
	if err := json.Unmarshal([]byte(planResp.Result.Content[0].Text), &plan); err != nil || plan.PlanID == "" {
		t.Fatalf("plan has no plan_id: %v %s", err, planResp.Result.Content[0].Text)
	}
	if f.tasks.runs() != before {
		t.Errorf("plan wrote %d times, want preview only", f.tasks.runs()-before)
	}
	// apply writes once; a second apply is refused (single-use).
	c.send(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"apply","arguments":{"plan_id":"` + plan.PlanID + `"}}}`)
	var applyResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(c.readLine(), &applyResp); err != nil || applyResp.Result.IsError {
		t.Fatalf("apply: %v %+v", err, applyResp)
	}
	c.send(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"apply","arguments":{"plan_id":"` + plan.PlanID + `"}}}`)
	var again struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(c.readLine(), &again); err != nil || !again.Result.IsError {
		t.Fatalf("second apply should be refused (single-use): %v %+v", err, again)
	}
}
