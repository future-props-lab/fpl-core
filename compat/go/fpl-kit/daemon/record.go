// Package daemon preserves the original fpl-kit import path.
package daemon

import (
	"context"

	toolkit "github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
)

type Identity = toolkit.Identity
type State = toolkit.State
type Control = toolkit.Control
type Hooks = toolkit.Hooks

func Publish(root, origin string, id Identity, version string, ready func(context.Context) error) (*Control, error) {
	return toolkit.Publish(root, origin, id, version, ready)
}
