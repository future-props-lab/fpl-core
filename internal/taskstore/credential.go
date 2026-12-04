package taskstore

import "context"

type credentialContextKey struct{}

// WithCredential binds server-authenticated authority to newly admitted work.
// The credential identifier is never accepted from an execution request body.
func WithCredential(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, credentialContextKey{}, id)
}

func Credential(ctx context.Context) string {
	id, _ := ctx.Value(credentialContextKey{}).(string)
	return id
}
