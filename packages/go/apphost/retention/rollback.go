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
	s.AbortUnused(prepared...)
}

// AbortUnused releases preparations that are known not to have joined a
// committed business transaction, including when an existing result wins.
// Use AbortOnError for a transaction error that may wrap a CommitError.
func (s *Source) AbortUnused(prepared ...Prepared) {
	for _, p := range prepared {
		if p.Owner == "" || p.RequestID == "" || p.Digest == "" {
			continue
		}
		s.abortUnused(p)
	}
}

func (s *Source) abortUnused(p Prepared) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if deliver, err := s.abortLocked(ctx, p); err == nil && deliver {
		_ = s.deliverLocked(ctx, p.Owner, p.RequestID)
	}
}
