package client

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// Assistant uses the original application audience session. Credentials never
// become assistant ownership parameters and are not returned in record DTOs.
func (c *Client) Assistant(ctx context.Context, session, method string, q protocol.AssistantRequest) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, method, q, &out)
	return out, err
}
