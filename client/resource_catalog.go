package client

import (
	"context"
	"encoding/json"
)

// ResourceCatalog uses the application's authenticated account and declared
// public resource sources. Repository content is data, never a local command.
func (c *Client) ResourceCatalog(ctx context.Context, session, method string, params any) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, "resource-library."+method, params, &out)
	return out, err
}
