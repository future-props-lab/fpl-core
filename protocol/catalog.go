package protocol

import "encoding/json"

// CatalogMutation is a bounded application RPC envelope. The Core provider
// validates Input against its own mutation declaration; no owner/config key can
// be selected by a workshop's browser request.
type CatalogMutation struct {
	Entity string          `json:"entity"`
	Action string          `json:"action"`
	ID     string          `json:"id"`
	Parent string          `json:"parent"`
	Input  json.RawMessage `json:"input"`
}
type CatalogDefaults struct {
	Defaults map[string]string `json:"default_model_ids"`
	Expected *int64            `json:"expected_revision"`
}
