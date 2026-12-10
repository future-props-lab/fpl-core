package client

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) MutateFileLibrary(ctx context.Context, session string, m protocol.LibraryMutation) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.call(ctx, session, "file-library.mutate", m, &out)
	return out, err
}
