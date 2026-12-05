package protocol

import "encoding/json"

const AssistantOperationsPurpose = "assistant.operation.read"
const AssistantOperationsPath = "/_internal/v1/amadeus/operations"
const AssistantOperationReadPath = AssistantOperationsPath + "/read"

type AssistantOperationParameter struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
}
type AssistantOperationDescriptor struct {
	ID            string                        `json:"id"`
	Resource      string                        `json:"resource"`
	Method        string                        `json:"method"`
	Path          string                        `json:"path"`
	Summary       string                        `json:"summary"`
	Parameters    []AssistantOperationParameter `json:"parameters"`
	RequestSchema map[string]any                `json:"request_schema"`
}
type AssistantOperationCall struct {
	Operation string          `json:"operation"`
	Arguments json.RawMessage `json:"arguments"`
}
type AssistantOperationResult struct {
	Status int             `json:"status_code"`
	Result json.RawMessage `json:"result"`
}
