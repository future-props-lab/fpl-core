package taskstore

import (
	"encoding/json"
	"testing"
)

func TestExecutionOwnerHoldsUnrecognizedAndImportedWork(t *testing.T) {
	for _, tc := range []struct {
		name, kind, model, connection string
		protocol                      int
		want                          TaskOwner
	}{
		{"model", "model", "chat", `{"kind":"openai"}`, 2, ModelOwner},
		{"empty connection", "model", "chat", `{}`, 2, ModelOwner},
		{"unknown request kind", "future", "chat", `{}`, 2, UnknownOwner},
		{"missing request kind", "", "chat", `{}`, 2, UnknownOwner},
		{"legacy model", "model", "chat", `{}`, 0, UnknownOwner},
		{"imported integration", "integration", "mcp", `{}`, 2, UnknownOwner},
		{"broken JSON", "model", "chat", `{`, 2, UnknownOwner},
		{"null connection", "model", "chat", `null`, 2, UnknownOwner},
		{"null marker", "model", "chat", `{"native_integration_owner":null}`, 2, UnknownOwner},
		{"unknown marker type", "model", "chat", `{"native_integration_owner":"future"}`, 2, UnknownOwner},
		{"unknown version", "integration", "mcp", `{"native_integration_owner":{"version":2,"kind":"mcp","operation":"validate","resource_id":"resource","revision":0}}`, 2, UnknownOwner},
		{"unknown kind", "integration", "mcp", `{"native_integration_owner":{"version":1,"kind":"future","operation":"validate","resource_id":"resource","revision":0}}`, 2, UnknownOwner},
		{"unknown field", "integration", "mcp", `{"native_integration_owner":{"version":1,"kind":"mcp","operation":"validate","resource_id":"resource","revision":0,"future":true}}`, 2, UnknownOwner},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := Task{ExecutionProtocol: tc.protocol, Request: Request{Kind: tc.kind, Model: tc.model, ConnectionID: "resource"}, Connection: json.RawMessage(tc.connection)}
			if got := ExecutionOwner(task); got != tc.want {
				t.Fatalf("owner=%v want=%v", got, tc.want)
			}
		})
	}
}

func TestIntegrationRoutingIsBoundToItsRequest(t *testing.T) {
	for _, kind := range []string{"tool_api", "mcp"} {
		for _, operation := range []string{"validate", "call"} {
			binding := IntegrationBinding{Version: 1, Kind: kind, Operation: operation, ResourceID: "resource", Revision: 3}
			if kind == "mcp" && operation == "call" {
				binding.ToolName = "tool"
			}
			connection, err := NewIntegrationConnection(binding)
			if err != nil {
				t.Fatal(err)
			}
			model := kind
			if operation == "call" {
				model += ".call"
			}
			task := Task{ExecutionProtocol: 2, Request: Request{Kind: "integration", Model: model, ConnectionID: "resource"}, Connection: connection}
			if ExecutionOwner(task) != IntegrationOwner {
				t.Fatal("valid binding held", kind, operation)
			}
			task.Request.ConnectionID = "other"
			if ExecutionOwner(task) != UnknownOwner {
				t.Fatal("changed target accepted")
			}
			task.Request.ConnectionID = "resource"
			task.Request.Kind = "model"
			if ExecutionOwner(task) != UnknownOwner {
				t.Fatal("marker fell back to model")
			}
		}
	}
	if _, err := NewIntegrationConnection(IntegrationBinding{Version: 1, Kind: "mcp", Operation: "call", ResourceID: "resource"}); err == nil {
		t.Fatal("missing MCP tool accepted")
	}
}
