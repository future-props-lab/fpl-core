package identity

import "context"

// sessionRepository returns the active account projection for a token digest.
// Issuance and account changes retain their existing multi-table transactions.
type sessionRepository interface {
	Active(ctx context.Context, digest, audience string, now int64) (Session, bool, error)
	Delete(ctx context.Context, digest string) error
}
