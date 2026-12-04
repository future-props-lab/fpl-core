package protocol

type IntegrationRead struct {
	Kind   string `json:"kind"`
	Offset int    `json:"offset"`
}
type ValidationAttempt struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	ConnectionID string `json:"connection_id"`
	Status       string `json:"status"`
	Released     bool   `json:"released"`
	CreatedAt    string `json:"created_at"`
}
type ValidationAttempts struct {
	Items   []ValidationAttempt `json:"items"`
	HasMore bool                `json:"has_more"`
}
