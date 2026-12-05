//go:build darwin || linux

// Package process preserves the original fpl-kit import path.
package process

import (
	"context"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

var ErrDuplexCleanup = toolkit.ErrDuplexCleanup

type DuplexOptions = toolkit.DuplexOptions
type DuplexSession = toolkit.DuplexSession

func StartDuplex(ctx context.Context, options DuplexOptions) (*DuplexSession, error) {
	return toolkit.StartDuplex(ctx, options)
}
