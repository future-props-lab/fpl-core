package integrationrun

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNativeMCPDiscoveryProjectsToolsAndCallRetainsExactResult(t *testing.T) {
	var calls atomic.Int32
	var lateTool atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-mcp-private" {
			t.Error("MCP did not use declared credential")
		}
		var input struct {
			ID     json.RawMessage
			Method string
			Params struct{ Arguments json.RawMessage }
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil {
			w.WriteHeader(400)
			return
		}
		if len(input.ID) == 0 {
			w.WriteHeader(202)
			return
		}
		var result any
		switch input.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-11-25", "serverInfo": map[string]any{"name": "Synthetic MCP", "version": "1"}, "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/list":
			result = json.RawMessage(`{"tools":[{"name":"echo","description":"synthetic tool","inputSchema":{"type":"object","properties":{"id":{"type":"integer","minimum":9007199254740993}}}}]}`)
			if lateTool.Load() {
				result = json.RawMessage(`{"tools":[{"name":"late","inputSchema":{"type":"object"}}]}`)
			}
		case "tools/call":
			calls.Add(1)
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "actual synthetic-mcp-private"}}, "structuredContent": map[string]any{"echo": input.Params.Arguments}, "vendor_extension": json.Number("9007199254740993")}
		default:
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": input.ID, "result": result})
	}))
	defer server.Close()
	m, _, repo, config, _, authority := fixture(t, "http://127.0.0.1:1/unused")
	raw, err := config.Mutate(context.Background(), "mcp", "create", "", json.RawMessage(fmt.Sprintf(`{"name":"Synthetic MCP","url":%q,"bearer_token":"synthetic-mcp-private"}`, server.URL)))
	if err != nil {
		t.Fatal(err)
	}
	var item struct{ ID string }
	if err = json.Unmarshal(raw, &item); err != nil {
		t.Fatal(err)
	}
	r := Request{RequestID: "mcp-validation", Kind: "mcp", ResourceID: item.ID, Operation: "validate"}
	_, handle, err := m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	validated := wait(t, handle)
	if validated.Task.Status != "completed" || !strings.Contains(string(validated.Validation), "echo") || !strings.Contains(string(validated.Validation), "9007199254740993") {
		t.Fatal(validated.Task, string(validated.Validation))
	}
	tools, err := repo.MCPTools(context.Background(), item.ID)
	if err != nil || len(tools) != 1 {
		t.Fatal(tools, err)
	}
	r.RequestID, r.Operation, r.ToolName = "mcp-call", "call", "echo"
	r.Input = json.RawMessage(`{"id":9007199254740993,"scale":1.0}`)
	_, handle, err = m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	result := wait(t, handle)
	if result.Task.Status != "completed" || calls.Load() != 1 || !strings.Contains(string(result.Task.Result), "9007199254740993") || !strings.Contains(string(result.Task.Result), `"scale":1.0`) || strings.Contains(string(result.Task.Result), "synthetic-mcp-private") {
		t.Fatal(result.Task, calls.Load())
	}
	r.RequestID = "invalid-mcp-input"
	r.Input = json.RawMessage(`{"id":9007199254740992}`)
	_, handle, err = m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	rejected := wait(t, handle)
	if rejected.Task.Status != "failed" || rejected.Task.Outcome == nil || calls.Load() != 1 {
		t.Fatal("invalid source call did not retain a failed, unissued receipt", rejected.Task, calls.Load())
	}
	r.RequestID, r.ToolName, r.Input = "missing-tool-call", "late", json.RawMessage(`{}`)
	_, handle, err = m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	missing := wait(t, handle)
	if missing.Task.Status != "failed" || calls.Load() != 1 {
		t.Fatal("missing tool did not retain failure receipt", missing.Task)
	}
	lateTool.Store(true)
	refresh := Request{RequestID: "discovery-adds-late-tool", Kind: "mcp", ResourceID: item.ID, Operation: "validate"}
	_, handle, err = m.Start(context.Background(), authority, refresh)
	if err != nil {
		t.Fatal(err)
	}
	_ = wait(t, handle)
	retried, handle, err := m.Start(context.Background(), authority, r)
	if err != nil || handle != nil || retried.ID != missing.Task.ID || retried.Status != "failed" || calls.Load() != 1 {
		t.Fatal("new discovery made old failed request execute", retried, calls.Load(), err)
	}
}
