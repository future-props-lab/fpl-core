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
	if canAbort(cause) {
		s.AbortUnused(prepared...)
	}
}

func canAbort(cause error) bool {
	var unknown *sqlite.CommitError
	return cause != nil && !errors.As(cause, &unknown)
}

// AbortBatchOnError uses a single caller-supplied cleanup budget for the batch.
// The caller supplies a bounded context independent of the cancelled request.
func (s *Source) AbortBatchOnError(cleanup context.Context, cause error, prepared []Prepared) {
	if !canAbort(cause) {
		return
	}
	for _, p := range prepared {
		if cleanup.Err() != nil {
			return
		}
		s.abortUnused(cleanup, p)
	}
}

// AbortUnused releases preparations that are known not to have joined a
// committed business transaction, including when an existing result wins.
// Use AbortOnError for a transaction error that may wrap a CommitError.
func (s *Source) AbortUnused(prepared ...Prepared) {
	for _, p := range prepared {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		s.abortUnused(ctx, p)
		cancel()
	}
}

func (s *Source) abortUnused(ctx context.Context, p Prepared) {
	if p.Owner == "" || p.RequestID == "" || p.Digest == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if deliver, err := s.abortLocked(ctx, p); err == nil && deliver {
		_ = s.deliverLocked(ctx, p.Owner, p.RequestID)
	}
}
