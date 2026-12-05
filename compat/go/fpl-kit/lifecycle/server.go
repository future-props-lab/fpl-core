// Package lifecycle preserves the original fpl-kit import path.
package lifecycle

import (
	"context"
	"net"
	"net/http"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
)

func Serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	return toolkit.Serve(ctx, listener, handler)
}
