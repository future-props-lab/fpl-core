package retention

import (
	"context"
	"errors"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// AbortOnError best-effort settles unused preparations after a failed preflight
// or a rolled-back source transaction. Pass the original failure, including
// any wrapped CommitError. A successful or uncertain commit is never undone.
//
// Each preparation gets its own five-second cleanup context independent of
// caller cancellation. The business error remains authoritative. Failed
// cleanup is left to source recovery, never retried as a business operation.
func (s *Source) AbortOnError(cause error, prepared ...Prepared) {
	var unknown *sqlite.CommitError
	if cause == nil || errors.As(cause, &unknown) {
		return
	}
	for _, p := range prepared {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if s.AbortAfterRollback(ctx, p) == nil {
			_ = s.Deliver(ctx, p.Owner, p.RequestID)
		}
		cancel()
	}
}
