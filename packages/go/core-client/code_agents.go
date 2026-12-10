package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) CodeAgents(ctx context.Context, session, harness string, detect bool) (protocol.CodeAgentCatalog, error) {
	method := "code-agents.catalog"
	if detect {
		method = "code-agents.detect"
	}
	var out protocol.CodeAgentCatalog
	err := c.call(ctx, session, method, protocol.CodeAgentQuery{HarnessModel: harness}, &out)
	return out, err
}
func (c *Client) EnableCodeAgent(ctx context.Context, session, id string) error {
	return c.call(ctx, session, "code-agents.enable", protocol.CodeAgentEnable{ID: id}, nil)
}
