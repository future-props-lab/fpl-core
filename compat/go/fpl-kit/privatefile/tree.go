// Package privatefile preserves the original fpl-kit import path.
package privatefile

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func DirectoryExists(root, relative string) (bool, error) {
	return toolkit.DirectoryExists(root, relative)
}

func RemoveDirectory(root, relative string) error {
	return toolkit.RemoveDirectory(root, relative)
}
