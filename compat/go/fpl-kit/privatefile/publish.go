// Package privatefile preserves the original fpl-kit import path.
package privatefile

import (
	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func PublishDirectory(source, target string) error {
	return toolkit.PublishDirectory(source, target)
}
