package client

import (
	"context"
	"github.com/future-props-lab/fpl-core/protocol"
)

// CancelQueuedTask refuses an issued task even if it starts between the
// caller's last observation and this request. It never cancels active work.
func (c *Client) CancelQueuedTask(ctx context.Context, session, id string) (protocol.Task, error) {
	var result protocol.Task
	err := c.call(ctx, session, "task.cancel", map[string]any{"id": id, "queued_only": true}, &result)
	return result, err
}
