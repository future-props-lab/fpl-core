package protocol

import "encoding/json"

// LibraryMutation selects a public operation; Input retains the original wire
// distinction between an absent parent and an explicit move to the root.
type LibraryMutation struct {
	Entity string          `json:"entity"`
	Action string          `json:"action"`
	ID     string          `json:"id,omitempty"`
	Input  json.RawMessage `json:"input"`
}
