package protocol

import "encoding/json"

type IntegrationMutation struct {
	Kind   string          `json:"kind"`
	Action string          `json:"action"`
	ID     string          `json:"id"`
	Input  json.RawMessage `json:"input"`
}
