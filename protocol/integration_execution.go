package protocol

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
