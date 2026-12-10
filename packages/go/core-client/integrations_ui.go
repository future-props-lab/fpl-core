package client

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) IntegrationCatalog(ctx context.Context, session, kind string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, "integrations.catalog", protocol.IntegrationRead{Kind: kind}, &out)
	return out, err
}
func (c *Client) IntegrationValidationAttempts(ctx context.Context, session string, offset int) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, "integrations.validation-attempts", protocol.IntegrationRead{Offset: offset}, &out)
	return out, err
}
