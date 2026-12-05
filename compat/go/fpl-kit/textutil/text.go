// Package textutil preserves the original fpl-kit import path.
package textutil

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

func Fold(value string) string {
	return toolkit.Fold(value)
}

func Lower(value string) string {
	return toolkit.Lower(value)
}

func Trim(value string) string {
	return toolkit.Trim(value)
}
