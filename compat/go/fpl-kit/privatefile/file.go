// Package privatefile preserves the original fpl-kit import path.
package privatefile

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func CheckRoot(root string) (string, error) {
	return toolkit.CheckRoot(root)
}

func Write(path string, data []byte) error {
	return toolkit.Write(path, data)
}

func JSON(path string, value any) error {
	return toolkit.JSON(path, value)
}

func Read(path string, limit int64) ([]byte, error) {
	return toolkit.Read(path, limit)
}
