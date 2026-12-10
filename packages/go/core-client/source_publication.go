package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// SourcePublication verifies a Core-owned completed scope using the existing
// installation bridge. It does not issue a session or ask a user to authorize.
func (c *Client) SourcePublication(ctx context.Context, bridge, providerSHA string) (protocol.SourcePublication, error) {
	var out protocol.SourcePublication
	err := c.invoke(ctx, "/v1/applications/"+c.application+"/source-publication", map[string]string{"bridge_token": bridge, "provider_sha256": providerSHA}, &out)
	return out, err
}
