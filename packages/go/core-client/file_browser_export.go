package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) FileLibraryExportPlan(ctx context.Context, session string, q protocol.LibraryExportQuery) (protocol.LibraryExportPlan, error) {
	var out protocol.LibraryExportPlan
	err := c.call(ctx, session, "file-library.export-plan", q, &out)
	return out, err
}
