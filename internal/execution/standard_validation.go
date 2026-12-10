package execution

import (
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// This runs before dispatch. A changed model declaration or resource must not
// erase its public field reason, nor become an uncertain paid submission.
func standardValidationError(err error) error {
	var outcome *OutcomeError
	if errors.As(err, &outcome) {
		return outcome
	}
	var public *fault.Error
	if errors.As(err, &public) {
		return &OutcomeError{Code: "model_input_rejected", Message: protocol.PublicModelReason(public.Detail)}
	}
	return standardError("invalid_input", false)
}
