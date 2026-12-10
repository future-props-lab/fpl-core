package filebrowser

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// WriteRepository applies one validated command with its revision checks inside
// the storage transaction. It exposes no SQLite handle or filesystem path.
type WriteRepository interface {
	ApplyFileLibrary(context.Context, Change) (any, error)
}
type WriteService struct{ Repository WriteRepository }

func (s WriteService) Mutate(ctx context.Context, input protocol.LibraryMutation) (any, error) {
	change, err := ParseChange(input)
	if err != nil {
		return nil, err
	}
	return s.Repository.ApplyFileLibrary(ctx, change)
}
