package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// GenerationModel reads planning facts for the authenticated account. It does
// not submit a task, reserve a canvas, or authorize reference bytes.
func (c *Client) GenerationModel(ctx context.Context, session string, q protocol.GenerationModelRequest) (protocol.GenerationModel, error) {
	var result protocol.GenerationModel
	err := c.call(ctx, session, "model.generation-selection", q, &result)
	return result, err
}
