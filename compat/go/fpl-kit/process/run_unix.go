//go:build darwin || linux

// Package process preserves the original fpl-kit import path.
package process

import (
	"context"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

var ErrOutputLimit = toolkit.ErrOutputLimit

type Options = toolkit.Options
type Result = toolkit.Result

func Run(ctx context.Context, o Options) (Result, error) {
	return toolkit.Run(ctx, o)
}
