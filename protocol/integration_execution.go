package protocol

import "encoding/json"

type IntegrationCallInput struct {
	RequestID        string          `json:"request_id"`
	ExpectedRevision int64           `json:"expected_revision"`
	Input            json.RawMessage `json:"input"`
	ToolName         string          `json:"tool_name,omitempty"`
}

type ValidationReconcile struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Released bool   `json:"released"`
}

type IntegrationCheck struct {
	ID           string `json:"id"`
	ResourceKind string `json:"resource_kind"`
	ResourceID   string `json:"resource_id"`
	ResourceName string `json:"resource_name"`
	OK           bool   `json:"ok"`
	StatusCode   *int   `json:"status_code"`
	LatencyMS    int64  `json:"latency_ms"`
	Summary      string `json:"summary"`
	CreatedAt    string `json:"created_at"`
}
