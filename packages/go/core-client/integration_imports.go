package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) ResourceImports(ctx context.Context, session string) ([]protocol.ResourceImportReceipt, error) {
	var out struct {
		Items []protocol.ResourceImportReceipt `json:"items"`
	}
	err := c.call(ctx, session, "resource-library.imports", struct{}{}, &out)
	return out.Items, err
}
