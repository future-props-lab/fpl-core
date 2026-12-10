package integrations

import (
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type CallInput = protocol.IntegrationCallInput

// ParseCall uses source-generated Pydantic rules. The free-form input object
// retains its original order for Python-compatible nested query rendering.
func ParseCall(kind string, raw json.RawMessage) (out CallInput, err error) {
	model := "IntegrationCallIn"
	if kind == "mcp" {
		model = "McpCallIn"
	} else if kind != "tool_api" {
		return out, fault.New(422, "invalid_integration", "集成类型无效")
	}
	normalized, err := normalizeCallRevision(raw)
	if err != nil {
		return out, err
	}
	if err = normalizeBody(model, normalized, &out); err != nil {
		return out, err
	}
	var original map[string]json.RawMessage
	if err = json.Unmarshal(raw, &original); err != nil {
		return out, err
	}
	if value, ok := original["input"]; ok {
		out.Input = append(json.RawMessage(nil), value...)
	}
	return out, nil
}

func ParseValidationInput(kind string, raw json.RawMessage) (json.RawMessage, error) {
	if kind == "mcp" {
		// The original MCP validation endpoint has no input body.
		return json.RawMessage(`{}`), nil
	}
	var value struct {
		Input json.RawMessage `json:"input"`
	}
	if kind != "tool_api" {
		return nil, fault.New(422, "invalid_integration", "集成类型无效")
	}
	if err := normalizeBody("ToolApiValidateIn", raw, &value); err != nil {
		return nil, err
	}
	var original map[string]json.RawMessage
	if err := json.Unmarshal(raw, &original); err != nil {
		return nil, err
	}
	if input, ok := original["input"]; ok {
		return append(json.RawMessage(nil), input...), nil
	}
	return value.Input, nil
}

func ProjectValidation(kind string, raw json.RawMessage) (json.RawMessage, error) {
	model := "ToolApiValidationOut"
	if kind == "mcp" {
		model = "McpValidationOut"
	} else if kind != "tool_api" {
		return nil, fault.New(422, "invalid_integration", "集成类型无效")
	}
	bundle, err := mutationContracts()
	if err != nil {
		return nil, err
	}
	return bundle.Project(model, raw)
}
