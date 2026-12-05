// Package contract preserves the original fpl-kit import path.
package contract

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
)

type Bundle = toolkit.Bundle

func New(raw []byte) (*Bundle, error) {
	return toolkit.New(raw)
}
