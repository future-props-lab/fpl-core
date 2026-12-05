// Package mediafile preserves the original fpl-kit import path.
package mediafile

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/mediafile"
)

type SVG = toolkit.SVG

func NormalizeSVG(source string) (SVG, error) {
	return toolkit.NormalizeSVG(source)
}
