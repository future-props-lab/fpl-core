package protocol

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"unicode/utf8"
)

// ModelReference is a portable hint, without provider URL or credentials.
type ModelReference struct {
	Kind  string `json:"provider_kind"`
	Model string `json:"model_slug"`
}

func (r ModelReference) Validate() error {
	if !utf8.ValidString(r.Kind) || !utf8.ValidString(r.Model) || utf8.RuneCountInString(r.Kind) < 1 || utf8.RuneCountInString(r.Kind) > 120 || utf8.RuneCountInString(r.Model) < 1 || utf8.RuneCountInString(r.Model) > 160 {
		return fault.New(422, "invalid_model_reference", "模型引用无效")
	}
	return nil
}
