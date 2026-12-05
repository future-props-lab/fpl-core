//go:build darwin || linux

// Package daemon preserves the original fpl-kit import path.
package daemon

import (
	"context"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
)

type StartOptions = toolkit.StartOptions

func Start(ctx context.Context, o StartOptions) (State, error) {
	return toolkit.Start(ctx, o)
}
