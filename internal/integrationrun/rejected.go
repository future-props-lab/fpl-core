package integrationrun

import (
	"context"
	"encoding/json"
)

// A rejected call can produce only a known, unissued failure receipt. It has no
// transport. Credentials could not be prepared reliably, so public input is
// omitted; the original-input hash still binds its exact retry identity.
type rejectedInvocation struct{ code string }

func (r rejectedInvocation) Run(context.Context, func(context.Context) error) (Observation, error) {
	return Observation{ErrorCode: r.code}, nil
}

func (rejectedInvocation) RedactInput(json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
