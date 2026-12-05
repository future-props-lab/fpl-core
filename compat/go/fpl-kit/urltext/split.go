// Package urltext preserves the original fpl-kit import path.
package urltext

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/urltext"
)

type Parts = toolkit.Parts

func Split(value string) (Parts, error) {
	return toolkit.Split(value)
}
