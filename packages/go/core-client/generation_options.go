package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) GenerationOptions(ctx context.Context, session string) (protocol.GenerationOptions, error) {
	var result protocol.GenerationOptions
	err := c.call(ctx, session, "model.generation-options", struct{}{}, &result)
	return result, err
}
