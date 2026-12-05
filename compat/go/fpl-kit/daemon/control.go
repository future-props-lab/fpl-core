// Package daemon preserves the original fpl-kit import path.
package daemon

import (
	"context"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
)

func Status(ctx context.Context, root string, id Identity) (State, error) {
	return toolkit.Status(ctx, root, id)
}

func Stop(ctx context.Context, root string, id Identity) (State, error) {
	return toolkit.Stop(ctx, root, id)
}

func Resume(ctx context.Context, root string, id Identity) (State, error) {
	return toolkit.Resume(ctx, root, id)
}
