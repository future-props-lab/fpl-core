//go:build darwin || linux

// Package lifecycle preserves the original fpl-kit import path.
package lifecycle

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
)

type Lock = toolkit.Lock

func Acquire(root string) (*Lock, error) {
	return toolkit.Acquire(root)
}

func AcquireNamed(root, name string) (*Lock, error) {
	return toolkit.AcquireNamed(root, name)
}

func Locked(root string) (bool, error) {
	return toolkit.Locked(root)
}
