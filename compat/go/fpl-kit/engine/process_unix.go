//go:build darwin || linux

// Package engine preserves the original fpl-kit import path.
package engine

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/engine"
)

type Options = toolkit.Options
type Process = toolkit.Process

func New(options Options) (*Process, error) {
	return toolkit.New(options)
}
