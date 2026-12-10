package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) CoordinateApplication(ctx context.Context, action, operation string) (protocol.LifecycleReceipt, error) {
	var out protocol.LifecycleReceipt
	err := c.invoke(ctx, "/v1/applications/"+c.application+"/lifecycle", map[string]string{"action": action, "operation": operation}, &out)
	return out, err
}
