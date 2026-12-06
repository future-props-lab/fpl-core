package taskstore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// TaskOwner routes persisted work; it never grants permission to execute it.
// A controller must additionally hold its own live attempt and authorization.
type TaskOwner uint8

const (
	UnknownOwner TaskOwner = iota
	ModelOwner
	IntegrationOwner
)

const integrationOwnerKey = "native_integration_owner"

// IntegrationBinding contains public, immutable routing facts, never secrets.
// Version is reserved so a newer controller's work cannot fall back to a model.
type IntegrationBinding struct {
	Version    int    `json:"version"`
	Kind       string `json:"kind"`
	Operation  string `json:"operation"`
	ResourceID string `json:"resource_id"`
	Revision   int64  `json:"revision"`
	ToolName   string `json:"tool_name,omitempty"`
}

func (b IntegrationBinding) valid() bool {
	return b.Version == 1 && b.ResourceID != "" && b.Revision >= 0 &&
		(b.Kind == "tool_api" || b.Kind == "mcp") &&
		(b.Operation == "validate" || b.Operation == "call") &&
		((b.Kind == "mcp" && b.Operation == "call" && b.ToolName != "") ||
			((b.Kind != "mcp" || b.Operation != "call") && b.ToolName == ""))
}

func NewIntegrationConnection(b IntegrationBinding) (json.RawMessage, error) {
	if !b.valid() {
		return nil, fmt.Errorf("invalid native integration task binding")
	}
	return json.Marshal(map[string]IntegrationBinding{integrationOwnerKey: b})
}

// ExecutionOwner is deliberately conservative. Reserved markers of unknown
// shape/version, malformed snapshots and imported integration jobs stay held
// for reconciliation; they must never be dispatched through a model driver.
func ExecutionOwner(t Task) TaskOwner {
	if hasWorkspaceObservation(t) || t.ExecutionProtocol != 2 {
		return UnknownOwner
	}
	var connection map[string]json.RawMessage
	if err := json.Unmarshal(t.Connection, &connection); err != nil || connection == nil {
		return UnknownOwner
	}
	raw, marked := connection[integrationOwnerKey]
	if !marked {
		switch t.Request.Kind {
		case "model", "agent", "local":
			return ModelOwner
		default:
			return UnknownOwner
		}
	}
	var b IntegrationBinding
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&b); err != nil || !b.valid() {
		return UnknownOwner
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return UnknownOwner
	}
	model := b.Kind
	if b.Operation == "call" {
		model += ".call"
	}
	if t.Request.Kind != "integration" || t.Request.ConnectionID != b.ResourceID || t.Request.Model != model {
		return UnknownOwner
	}
	return IntegrationOwner
}
