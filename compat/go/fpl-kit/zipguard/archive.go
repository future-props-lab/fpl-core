// Package zipguard preserves the original fpl-kit import path.
package zipguard

import (
	"archive/zip"
	"context"
	"io"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/zipguard"
)

type Limits = toolkit.Limits

func Open(input io.ReaderAt, size int64, limits Limits) (map[string]*zip.File, error) {
	return toolkit.Open(input, size, limits)
}

func Copy(ctx context.Context, file *zip.File, target io.Writer, maximum int64) error {
	return toolkit.Copy(ctx, file, target, maximum)
}
