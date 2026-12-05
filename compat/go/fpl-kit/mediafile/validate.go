// Package mediafile preserves the original fpl-kit import path.
package mediafile

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
)

type Info = toolkit.Info

func Validate(filename, declared string, data []byte, maxBytes int64) (Info, []byte, error) {
	return toolkit.Validate(filename, declared, data, maxBytes)
}
