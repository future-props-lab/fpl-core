// Package privatefile preserves the original fpl-kit import path.
package privatefile

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

var ErrNotRegular = toolkit.ErrNotRegular
var ErrFileTooLarge = toolkit.ErrFileTooLarge

type Directory = toolkit.Directory

func OpenDirectory(root, relative string, create bool) (*Directory, error) {
	return toolkit.OpenDirectory(root, relative, create)
}
