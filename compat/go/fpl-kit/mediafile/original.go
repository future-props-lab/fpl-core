// Package mediafile preserves the original fpl-kit import path.
package mediafile

import (
	"context"
	"io"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
)

func ValidateOriginalReader(ctx context.Context, filename, declared string, source io.ReaderAt, size, maxBytes int64) (Info, error) {
	return toolkit.ValidateOriginalReader(ctx, filename, declared, source, size, maxBytes)
}
